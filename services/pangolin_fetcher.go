package services

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/hhftechnology/middleware-manager/models"
	"golang.org/x/sync/singleflight"
)

// PangolinFetcher fetches resources from Pangolin API
// Implements the same patterns as TraefikFetcher:
// - Singleflight pattern to prevent duplicate requests
// - Rate limiting between updates
// - Connection pooling via shared HTTP client
type PangolinFetcher struct {
	config       models.DataSourceConfig
	httpClient   *http.Client
	singleflight singleflight.Group
	lastFetch    time.Time
	lastFetchMu  sync.RWMutex
	minInterval  time.Duration

	// Cached data from last fetch
	cachedConfig   *models.PangolinTraefikConfig
	cachedConfigMu sync.RWMutex
}

// NewPangolinFetcher creates a new Pangolin API fetcher with connection pooling
func NewPangolinFetcher(config models.DataSourceConfig) *PangolinFetcher {
	// Use the shared HTTP client pool for better connection reuse
	httpClient := GetHTTPClient()

	return &PangolinFetcher{
		config:      config,
		httpClient:  httpClient,
		minInterval: 5 * time.Second, // Rate limit: minimum 5 seconds between fetches
	}
}

// FetchResources fetches resources from Pangolin API with singleflight deduplication
func (f *PangolinFetcher) FetchResources(ctx context.Context) (*models.ResourceCollection, error) {
	// Use singleflight to deduplicate concurrent requests
	result, err, _ := f.singleflight.Do("fetch-resources", func() (interface{}, error) {
		return f.fetchResourcesInternal(ctx)
	})

	if err != nil {
		return nil, err
	}

	return result.(*models.ResourceCollection), nil
}

// fetchResourcesInternal performs the actual fetch with rate limiting
func (f *PangolinFetcher) fetchResourcesInternal(ctx context.Context) (*models.ResourceCollection, error) {
	// Check rate limiting
	f.lastFetchMu.RLock()
	timeSinceLastFetch := time.Since(f.lastFetch)
	f.lastFetchMu.RUnlock()

	if cached := f.cached(); cached != nil && timeSinceLastFetch < f.minInterval {
		slog.Debug("pangolin resources served from cache", slog.Duration("age", timeSinceLastFetch))
		return f.convertConfigToResources(cached), nil
	}

	// Fetch the traefik-config endpoint
	config, err := f.fetchTraefikConfig(ctx)
	if err != nil {
		return nil, err
	}

	// Update cache
	f.cachedConfigMu.Lock()
	f.cachedConfig = config
	f.cachedConfigMu.Unlock()

	// Update last fetch time
	f.lastFetchMu.Lock()
	f.lastFetch = time.Now()
	f.lastFetchMu.Unlock()

	// Convert to resources
	resources := f.convertConfigToResources(config)

	slog.Debug("pangolin configuration read", slog.Int("resources", len(resources.Resources)),
		slog.Int("services", len(config.HTTP.Services)), slog.Int("middlewares", len(config.HTTP.Middlewares)))

	return resources, nil
}

// fetchTraefikConfig fetches the complete traefik config from Pangolin
func (f *PangolinFetcher) fetchTraefikConfig(ctx context.Context) (*models.PangolinTraefikConfig, error) {
	url := f.config.URL + "/traefik-config"

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")

	applyDataSourceCredentials(req, f.config)

	resp, err := f.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("HTTP request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status code: %d", resp.StatusCode)
	}

	// Read response with size limit
	body, err := readUpstreamBody(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	var config models.PangolinTraefikConfig
	if err := json.Unmarshal(body, &config); err != nil {
		return nil, fmt.Errorf("failed to parse JSON: %w", err)
	}

	// Initialize empty maps if nil
	if config.HTTP.Routers == nil {
		config.HTTP.Routers = make(map[string]models.PangolinRouter)
	}
	if config.HTTP.Services == nil {
		config.HTTP.Services = make(map[string]models.PangolinService)
	}
	if config.HTTP.Middlewares == nil {
		config.HTTP.Middlewares = make(map[string]map[string]interface{})
	}

	return &config, nil
}

// convertConfigToResources converts Pangolin config to ResourceCollection
func (f *PangolinFetcher) convertConfigToResources(config *models.PangolinTraefikConfig) *models.ResourceCollection {
	resources := &models.ResourceCollection{
		Resources: make([]models.Resource, 0, len(config.HTTP.Routers)),
	}

	for _, id := range slices.Sorted(maps.Keys(config.HTTP.Routers)) {
		router := config.HTTP.Routers[id]
		// Extract host from rule
		host := extractHostFromRule(router.Rule)
		if host == "" {
			continue
		}

		// Skip system routers
		if isPangolinSystemRouter(id) {
			continue
		}

		// Skip redirect routers; we track primary websecure routers only
		if strings.HasSuffix(id, "-redirect") {
			continue
		}

		// Use Pangolin's priority if provided, otherwise default to 100
		priority := router.Priority
		if priority == 0 {
			priority = 100
		}

		resource := models.Resource{
			ID:             id,
			Host:           host,
			ServiceID:      router.Service,
			Status:         "active",
			SourceType:     string(models.PangolinAPI),
			Entrypoints:    strings.Join(router.EntryPoints, ","),
			RouterPriority: priority,
		}

		resources.Resources = append(resources.Resources, resource)
	}

	return resources
}

// GetTraefikMiddlewares returns middlewares from the cached Pangolin config
// This allows the UI to display middlewares fetched from Pangolin API
func (f *PangolinFetcher) GetTraefikMiddlewares(ctx context.Context) ([]models.TraefikMiddleware, error) {
	// Ensure we have fresh data
	config, err := f.getOrFetchConfig(ctx)
	if err != nil {
		return nil, err
	}

	middlewares := make([]models.TraefikMiddleware, 0, len(config.HTTP.Middlewares))

	for _, name := range slices.Sorted(maps.Keys(config.HTTP.Middlewares)) {
		middlewareConfig := config.HTTP.Middlewares[name]
		// Determine middleware type from the config structure
		middlewareType := detectMiddlewareType(middlewareConfig)

		middleware := models.TraefikMiddleware{
			Name:     name,
			Type:     middlewareType,
			Provider: "pangolin",
			Status:   "enabled",
			Config:   middlewareConfig,
		}

		middlewares = append(middlewares, middleware)
	}

	return middlewares, nil
}

// GetTraefikServices returns services from the cached Pangolin config
// This allows the UI to display services fetched from Pangolin API
func (f *PangolinFetcher) GetTraefikServices(ctx context.Context) ([]models.TraefikService, error) {
	// Ensure we have fresh data
	config, err := f.getOrFetchConfig(ctx)
	if err != nil {
		return nil, err
	}

	services := make([]models.TraefikService, 0, len(config.HTTP.Services))

	for _, name := range slices.Sorted(maps.Keys(config.HTTP.Services)) {
		service := config.HTTP.Services[name]
		traefikService := models.TraefikService{
			Name:     name,
			Provider: "pangolin",
		}

		// Convert PangolinService to TraefikService format
		// The PangolinService uses interface{} for flexibility
		if service.LoadBalancer != nil {
			traefikService.LoadBalancer = convertToLoadBalancer(service.LoadBalancer)
		}
		if service.Weighted != nil {
			traefikService.Weighted = convertToWeighted(service.Weighted)
		}
		if service.Mirroring != nil {
			traefikService.Mirroring = convertToMirroring(service.Mirroring)
		}
		if service.Failover != nil {
			traefikService.Failover = convertToFailover(service.Failover)
		}

		services = append(services, traefikService)
	}

	return services, nil
}

// GetTraefikRouters returns routers from the cached Pangolin config
func (f *PangolinFetcher) GetTraefikRouters(ctx context.Context) ([]models.TraefikRouter, error) {
	// Ensure we have fresh data
	config, err := f.getOrFetchConfig(ctx)
	if err != nil {
		return nil, err
	}

	routers := make([]models.TraefikRouter, 0, len(config.HTTP.Routers))

	for _, name := range slices.Sorted(maps.Keys(config.HTTP.Routers)) {
		router := config.HTTP.Routers[name]
		traefikRouter := models.TraefikRouter{
			Name:        name,
			Rule:        router.Rule,
			Service:     router.Service,
			EntryPoints: router.EntryPoints,
			Middlewares: router.Middlewares,
			Priority:    100, // Default priority
			Provider:    "pangolin",
			Status:      "enabled",
			TLS: models.TraefikTLSConfig{
				CertResolver: router.TLS.CertResolver,
			},
		}

		routers = append(routers, traefikRouter)
	}

	return routers, nil
}

// getOrFetchConfig returns cached config or fetches fresh data
func (f *PangolinFetcher) getOrFetchConfig(ctx context.Context) (*models.PangolinTraefikConfig, error) {
	if config := f.cached(); config != nil {
		return config, nil
	}
	// A fetch that succeeds always stores the configuration it read.
	if _, err := f.FetchResources(ctx); err != nil {
		return nil, err
	}
	return f.cached(), nil
}

// cached returns the configuration read last, or nil before the first read.
func (f *PangolinFetcher) cached() *models.PangolinTraefikConfig {
	f.cachedConfigMu.RLock()
	defer f.cachedConfigMu.RUnlock()
	return f.cachedConfig
}

// isPangolinSystemRouter checks if a router is a Pangolin system router (to be skipped)
func isPangolinSystemRouter(routerID string) bool {
	systemPrefixes := []string{
		"api-router",
		"next-router",
		"ws-router",
	}

	for _, prefix := range systemPrefixes {
		if strings.Contains(routerID, prefix) {
			return true
		}
	}

	return false
}
