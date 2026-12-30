package services

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/hhftechnology/middleware-manager/internal/logging"
	"github.com/hhftechnology/middleware-manager/models"
)

// traefikVersions and traefikEndpointFailures keep the Traefik reads to what
// changed. Every page that shows Traefik's data reads it again, so the version
// is written when it is first seen or changes, and an endpoint that cannot be
// read is written once rather than on every read.
var (
	traefikVersions         logging.Changes
	traefikEndpointFailures logging.Failures
)

// fetchAllEndpointsConcurrently fetches multiple Traefik API endpoints in parallel
// This pattern is inspired by Mantrae's concurrent fetching approach
func (f *TraefikFetcher) fetchAllEndpointsConcurrently(ctx context.Context, baseURL string) (*models.FullTraefikData, error) {
	// Full list of endpoints following Mantrae pattern
	endpoints := map[string]string{
		// HTTP Protocol
		"http_routers":     "/api/http/routers",
		"http_services":    "/api/http/services",
		"http_middlewares": "/api/http/middlewares",
		// TCP Protocol
		"tcp_routers":     "/api/tcp/routers",
		"tcp_services":    "/api/tcp/services",
		"tcp_middlewares": "/api/tcp/middlewares",
		// UDP Protocol
		"udp_routers":  "/api/udp/routers",
		"udp_services": "/api/udp/services",
		// Metadata
		"overview":    "/api/overview",
		"version":     "/api/version",
		"entrypoints": "/api/entrypoints",
	}

	// Buffered channel to collect results
	results := make(chan fetchResult, len(endpoints))

	// Launch concurrent fetches
	var wg sync.WaitGroup
	for name, path := range endpoints {
		wg.Add(1)
		go func(name, path string) {
			defer wg.Done()
			fetch := f.fetchAllPages
			if name == "overview" || name == "version" {
				fetch = f.fetch
			}
			data, err := fetch(ctx, baseURL+path)
			results <- fetchResult{name: name, data: data, err: err}
		}(name, path)
	}

	// Wait for all fetches and close channel
	go func() {
		wg.Wait()
		close(results)
	}()

	// Collect results
	response := &models.FullTraefikData{}
	var criticalErrors []string
	// failed holds the endpoints that could be done without but were not read.
	failed := map[string]error{}

	for result := range results {
		if result.err != nil {
			// Categorize errors: HTTP routers and overview are critical
			if result.name == "http_routers" || result.name == "version" {
				criticalErrors = append(criticalErrors, fmt.Sprintf("%s: %v", result.name, result.err))
			} else {
				failed[result.name] = result.err
			}
			continue
		}

		// Decode based on endpoint type
		switch result.name {
		// HTTP Protocol
		case "http_routers":
			routers, err := f.decodeHTTPRouters(result.data)
			if err != nil {
				criticalErrors = append(criticalErrors, fmt.Sprintf("http_routers decode: %v", err))
			} else {
				response.HTTPRouters = routers
			}

		case "http_services":
			services, err := f.decodeHTTPServices(result.data)
			if err != nil {
				failed["http_services"] = err
			} else {
				response.HTTPServices = services
			}

		case "http_middlewares":
			middlewares, err := f.decodeHTTPMiddlewares(result.data)
			if err != nil {
				failed["http_middlewares"] = err
			} else {
				response.HTTPMiddlewares = middlewares
			}

		// TCP Protocol
		case "tcp_routers":
			routers, err := f.decodeTCPRouters(result.data)
			if err != nil {
				failed["tcp_routers"] = err
			} else {
				response.TCPRouters = routers
			}

		case "tcp_services":
			services, err := f.decodeTCPServices(result.data)
			if err != nil {
				failed["tcp_services"] = err
			} else {
				response.TCPServices = services
			}

		case "tcp_middlewares":
			middlewares, err := f.decodeTCPMiddlewares(result.data)
			if err != nil {
				failed["tcp_middlewares"] = err
			} else {
				response.TCPMiddlewares = middlewares
			}

		// UDP Protocol
		case "udp_routers":
			routers, err := f.decodeUDPRouters(result.data)
			if err != nil {
				failed["udp_routers"] = err
			} else {
				response.UDPRouters = routers
			}

		case "udp_services":
			services, err := f.decodeUDPServices(result.data)
			if err != nil {
				failed["udp_services"] = err
			} else {
				response.UDPServices = services
			}

		// Metadata
		case "overview":
			var overview models.TraefikOverview
			if err := json.Unmarshal(result.data, &overview); err != nil {
				failed["overview"] = err
			} else {
				response.Overview = &overview
			}

		case "version":
			var version models.TraefikVersion
			if err := json.Unmarshal(result.data, &version); err != nil {
				failed["version"] = err
			} else {
				response.Version = &version
				slog.Log(ctx, traefikVersions.Level(baseURL, version.Version, slog.LevelInfo), "connected to traefik",
					slog.String("url", baseURL), slog.String("version", version.Version), slog.String("codename", version.Codename))
			}

		case "entrypoints":
			entrypoints, err := f.decodeEntrypoints(result.data)
			if err != nil {
				failed["entrypoints"] = err
			} else {
				response.Entrypoints = entrypoints
			}
		}
	}

	// If critical endpoints failed, return error
	if len(criticalErrors) > 0 {
		return nil, joinCriticalErrors(criticalErrors)
	}

	for _, name := range slices.Sorted(maps.Keys(endpoints)) {
		if name == "http_routers" {
			continue
		}
		if failed[name] != nil {
			response.Unread = append(response.Unread, name)
		}
		logOutcome(ctx, &traefikEndpointFailures, baseURL+" "+name, failed[name],
			"part of the Traefik API could not be read; the rest is still used",
			"that part of the Traefik API is read again",
			slog.String("url", baseURL), slog.String("endpoint", endpoints[name]))
	}

	return response, nil
}

// joinCriticalErrors reports failed critical endpoints in a fixed order, so the
// same failure always reads the same way whatever order the fetches finished in.
func joinCriticalErrors(errs []string) error {
	slices.Sort(errs)
	return fmt.Errorf("critical endpoints failed: %s", strings.Join(errs, "; "))
}
