package services

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/hhftechnology/middleware-manager/models"
	"golang.org/x/sync/singleflight"
)

// TraefikFetcher fetches resources from Traefik API
// Implements best practices from Mantrae:
// - Concurrent multi-endpoint fetching
// - Singleflight pattern to prevent duplicate requests
// - Rate limiting between updates
// - Configurable TLS verification
// - Proper error categorization (critical vs non-critical)
type TraefikFetcher struct {
	config       models.DataSourceConfig
	httpClient   *http.Client
	singleflight singleflight.Group
	lastFetch    time.Time
	lastFetchMu  sync.RWMutex
	minInterval  time.Duration

	// Cached data from last fetch
	cachedData   *models.FullTraefikData
	cachedDataMu sync.RWMutex
}

// fetchResult holds result from concurrent fetch operation
type fetchResult struct {
	name string
	data []byte
	err  error
}

// NewTraefikFetcher creates a new Traefik API fetcher with connection pooling
func NewTraefikFetcher(config models.DataSourceConfig) *TraefikFetcher {
	// Use the shared HTTP client pool but allow TLS configuration
	httpClient := ClientFor(config)

	return &TraefikFetcher{
		config:      config,
		httpClient:  httpClient,
		minInterval: 5 * time.Second, // Rate limit: minimum 5 seconds between fetches
	}
}

// FetchResources fetches resources from the configured Traefik API
// Uses singleflight to prevent duplicate concurrent requests
func (f *TraefikFetcher) FetchResources(ctx context.Context) (*models.ResourceCollection, error) {
	// Use singleflight to deduplicate concurrent requests
	result, err, _ := f.singleflight.Do("fetch-resources", func() (interface{}, error) {
		return f.fetchResourcesInternal(ctx)
	})

	if err != nil {
		return nil, err
	}

	return result.(*models.ResourceCollection), nil
}

// FetchFullData fetches all data from Traefik API including TCP/UDP
// Uses singleflight to prevent duplicate concurrent requests
func (f *TraefikFetcher) FetchFullData(ctx context.Context) (*models.FullTraefikData, error) {
	// Use singleflight to deduplicate concurrent requests
	result, err, _ := f.singleflight.Do("fetch-full-data", func() (interface{}, error) {
		return f.fetchFullDataInternal(ctx)
	})

	if err != nil {
		return nil, err
	}

	return result.(*models.FullTraefikData), nil
}

// fetchResourcesInternal performs the actual fetch with rate limiting
func (f *TraefikFetcher) fetchResourcesInternal(ctx context.Context) (*models.ResourceCollection, error) {
	// Check rate limiting
	f.lastFetchMu.RLock()
	timeSinceLastFetch := time.Since(f.lastFetch)
	f.lastFetchMu.RUnlock()

	if timeSinceLastFetch < f.minInterval {
		return nil, fmt.Errorf("rate limited: please wait %v before next fetch", f.minInterval-timeSinceLastFetch)
	}

	// Try the configured URL first
	resources, err := f.fetchResourcesFromURL(ctx, f.config.URL)
	if err == nil {
		f.updateLastFetch()
		return resources, nil
	}

	return nil, fmt.Errorf("failed to fetch resources from the Traefik API at %s: %w", f.config.URL, err)
}

// fetchFullDataInternal fetches all Traefik data with caching
func (f *TraefikFetcher) fetchFullDataInternal(ctx context.Context) (*models.FullTraefikData, error) {
	// Check rate limiting and return cached data if available
	f.lastFetchMu.RLock()
	timeSinceLastFetch := time.Since(f.lastFetch)
	f.lastFetchMu.RUnlock()

	f.cachedDataMu.RLock()
	cachedData := f.cachedData
	f.cachedDataMu.RUnlock()

	if timeSinceLastFetch < f.minInterval && cachedData != nil {
		slog.Debug("traefik data served from cache", slog.Duration("age", timeSinceLastFetch))
		return cachedData, nil
	}

	// Fetch all endpoints concurrently
	data, err := f.fetchAllEndpointsConcurrently(ctx, f.config.URL)
	if err != nil {
		return nil, err
	}

	// Update cache
	f.cachedDataMu.Lock()
	f.cachedData = data
	f.cachedDataMu.Unlock()

	// Update last fetch time
	f.updateLastFetch()

	slog.Debug("traefik data read", slog.Int("http_routers", data.GetHTTPRouterCount()),
		slog.Int("tcp_routers", data.GetTCPRouterCount()), slog.Int("udp_routers", data.GetUDPRouterCount()),
		slog.Int("services", data.GetTotalServiceCount()), slog.Int("middlewares", data.GetTotalMiddlewareCount()))

	return data, nil
}

// updateLastFetch updates the last fetch timestamp
func (f *TraefikFetcher) updateLastFetch() {
	f.lastFetchMu.Lock()
	f.lastFetch = time.Now()
	f.lastFetchMu.Unlock()
}

// fetchResourcesFromURL fetches resources from a specific URL using concurrent fetching
func (f *TraefikFetcher) fetchResourcesFromURL(ctx context.Context, baseURL string) (*models.ResourceCollection, error) {
	// Fetch all endpoints concurrently (like Mantrae pattern)
	fullData, err := f.fetchAllEndpointsConcurrently(ctx, baseURL)
	if err != nil {
		return nil, err
	}

	// Convert Traefik routers to our internal model
	resources := &models.ResourceCollection{
		Resources: make([]models.Resource, 0, len(fullData.HTTPRouters)),
	}

	ownRouters := standaloneRouterNames(fullData.HTTPRouters)
	for _, router := range fullData.HTTPRouters {
		// Skip internal routers
		if router.Provider == "internal" {
			continue
		}

		// Skip the routers this service defines itself in standalone mode.
		// Each copies a router listed here and names its host, so taking it
		// in as a resource would match the original by host and swap the
		// resource between the two on every pass.
		if _, own := ownRouters[router.Name]; own {
			continue
		}

		// Skip system routers (dashboard, api, etc.)
		if isTraefikSystemRouter(router.Name) {
			continue
		}

		// Extract host from rule
		host := extractHostFromRule(router.Rule)
		if host == "" {
			slog.Debug("router skipped: its rule names no host", slog.String("router", router.Name), slog.String("rule", router.Rule))
			continue
		}

		// Create resource
		resource := models.Resource{
			ID:             router.Name,
			Host:           host,
			ServiceID:      router.Service,
			Status:         "active",
			SourceType:     string(models.TraefikAPI),
			Entrypoints:    joinEntrypoints(router.EntryPoints),
			RouterPriority: router.Priority,
		}

		if len(router.TLS.Domains) > 0 {
			resource.TLSDomains = models.JoinTLSDomains(router.TLS.Domains)
		}

		resources.Resources = append(resources.Resources, resource)
	}

	return resources, nil
}

// fetch performs an HTTP GET request and returns the response body
func (f *TraefikFetcher) fetch(ctx context.Context, url string) ([]byte, error) {
	body, _, err := f.fetchPage(ctx, url)
	return body, err
}

// fetchPage performs an HTTP GET request and returns the response body and
// Traefik's X-Next-Page header.
func (f *TraefikFetcher) fetchPage(ctx context.Context, url string) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, "", fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")

	applyDataSourceCredentials(req, f.config)

	resp, err := f.httpClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("HTTP request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("unexpected status code: %d", resp.StatusCode)
	}

	// Use limited reader to prevent memory issues (10MB limit)
	body, err := readUpstreamBody(resp.Body)
	if err != nil {
		return nil, "", fmt.Errorf("failed to read response: %w", err)
	}

	return body, resp.Header.Get("X-Next-Page"), nil
}

// fetchAllPages reads every page of one of Traefik's lists and returns them
// as one JSON array; an answer that is not a list is returned as it came. Traefik gives 100 entries a page unless asked for more,
// and names the next page in X-Next-Page (page 1 again on the last).
func (f *TraefikFetcher) fetchAllPages(ctx context.Context, url string) ([]byte, error) {
	var all []json.RawMessage
	for page := 1; ; page++ {
		if page > maxRevocationPages {
			return nil, fmt.Errorf("traefik's API named more than %d pages", maxRevocationPages)
		}
		body, next, err := f.fetchPage(ctx, fmt.Sprintf("%s?per_page=%d&page=%d", url, revocationPageSize, page))
		if err != nil {
			return nil, err
		}
		var items []json.RawMessage
		if err := json.Unmarshal(body, &items); err != nil {
			// An answer keyed by name is not paged; the decoders read it.
			if page == 1 {
				return body, nil
			}
			return nil, fmt.Errorf("page %d is not a list: %w", page, err)
		}
		all = append(all, items...)
		if !laterPage(next, page) {
			break
		}
	}
	if all == nil {
		all = []json.RawMessage{}
	}
	return json.Marshal(all)
}

// isTraefikSystemRouter checks if a router is a Traefik system router (to be skipped)
func isTraefikSystemRouter(routerID string) bool {
	systemPrefixes := []string{
		"api@internal",
		"dashboard@internal",
		"acme-http@internal",
	}

	userPatterns := []string{
		"-router",
		"api-router@file",
		"next-router@file",
		"ws-router@file",
	}

	// First check if it matches any user patterns - if so, don't skip it
	for _, pattern := range userPatterns {
		if strings.Contains(routerID, pattern) {
			return false
		}
	}

	// Then check if it matches any system prefixes
	for _, prefix := range systemPrefixes {
		if strings.Contains(routerID, prefix) {
			return true
		}
	}

	return false
}
