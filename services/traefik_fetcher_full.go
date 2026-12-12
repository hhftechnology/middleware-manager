package services

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"

	"github.com/hhftechnology/middleware-manager/models"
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
			data, err := f.fetch(ctx, baseURL+path)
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
	var nonCriticalErrors []string

	for result := range results {
		if result.err != nil {
			// Categorize errors: HTTP routers and overview are critical
			if result.name == "http_routers" || result.name == "version" {
				criticalErrors = append(criticalErrors, fmt.Sprintf("%s: %v", result.name, result.err))
			} else {
				nonCriticalErrors = append(nonCriticalErrors, fmt.Sprintf("%s: %v", result.name, result.err))
				log.Printf("Warning: non-critical endpoint failed: %s: %v", result.name, result.err)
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
				log.Printf("Warning: failed to decode http_services: %v", err)
			} else {
				response.HTTPServices = services
			}

		case "http_middlewares":
			middlewares, err := f.decodeHTTPMiddlewares(result.data)
			if err != nil {
				log.Printf("Warning: failed to decode http_middlewares: %v", err)
			} else {
				response.HTTPMiddlewares = middlewares
			}

		// TCP Protocol
		case "tcp_routers":
			routers, err := f.decodeTCPRouters(result.data)
			if err != nil {
				log.Printf("Warning: failed to decode tcp_routers: %v", err)
			} else {
				response.TCPRouters = routers
			}

		case "tcp_services":
			services, err := f.decodeTCPServices(result.data)
			if err != nil {
				log.Printf("Warning: failed to decode tcp_services: %v", err)
			} else {
				response.TCPServices = services
			}

		case "tcp_middlewares":
			middlewares, err := f.decodeTCPMiddlewares(result.data)
			if err != nil {
				log.Printf("Warning: failed to decode tcp_middlewares: %v", err)
			} else {
				response.TCPMiddlewares = middlewares
			}

		// UDP Protocol
		case "udp_routers":
			routers, err := f.decodeUDPRouters(result.data)
			if err != nil {
				log.Printf("Warning: failed to decode udp_routers: %v", err)
			} else {
				response.UDPRouters = routers
			}

		case "udp_services":
			services, err := f.decodeUDPServices(result.data)
			if err != nil {
				log.Printf("Warning: failed to decode udp_services: %v", err)
			} else {
				response.UDPServices = services
			}

		// Metadata
		case "overview":
			var overview models.TraefikOverview
			if err := json.Unmarshal(result.data, &overview); err != nil {
				log.Printf("Warning: failed to decode overview: %v", err)
			} else {
				response.Overview = &overview
			}

		case "version":
			var version models.TraefikVersion
			if err := json.Unmarshal(result.data, &version); err != nil {
				log.Printf("Warning: failed to decode version: %v", err)
			} else {
				response.Version = &version
				log.Printf("Connected to Traefik %s (%s)", version.Version, version.Codename)
			}

		case "entrypoints":
			entrypoints, err := f.decodeEntrypoints(result.data)
			if err != nil {
				log.Printf("Warning: failed to decode entrypoints: %v", err)
			} else {
				response.Entrypoints = entrypoints
			}
		}
	}

	// If critical endpoints failed, return error
	if len(criticalErrors) > 0 {
		return nil, joinCriticalErrors(criticalErrors)
	}

	// Log non-critical errors summary
	if len(nonCriticalErrors) > 0 {
		log.Printf("Note: %d non-critical endpoints failed but continuing with available data", len(nonCriticalErrors))
	}

	return response, nil
}

// joinCriticalErrors reports failed critical endpoints in a fixed order, so the
// same failure always reads the same way whatever order the fetches finished in.
func joinCriticalErrors(errs []string) error {
	slices.Sort(errs)
	return fmt.Errorf("critical endpoints failed: %s", strings.Join(errs, "; "))
}
