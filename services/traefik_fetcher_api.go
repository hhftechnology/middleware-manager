package services

import (
	"context"
	"fmt"
	"strings"

	"github.com/hhftechnology/middleware-manager/models"
)

// GetTraefikServices returns the last fetched Traefik services
// This allows the UI to display services fetched from Traefik API
func (f *TraefikFetcher) GetTraefikServices(ctx context.Context) ([]models.TraefikService, error) {
	data, err := f.FetchFullData(ctx)
	if err != nil {
		return nil, err
	}
	return data.HTTPServices, nil
}

// GetTraefikMiddlewares returns the last fetched Traefik middlewares
// This allows the UI to display middlewares fetched from Traefik API
func (f *TraefikFetcher) GetTraefikMiddlewares(ctx context.Context) ([]models.TraefikMiddleware, error) {
	data, err := f.FetchFullData(ctx)
	if err != nil {
		return nil, err
	}
	return data.HTTPMiddlewares, nil
}

// RunningHTTPRouters returns the HTTP routers Traefik is running, each exactly
// as the API reports it. The config proxy copies a router from this list in
// standalone mode, and a typed decode would drop every field the model does not
// name, such as ruleSyntax or observability, from the copy.
//
// It reads Traefik directly rather than through the cache FetchFullData keeps,
// because the copy has to be of the router as it is now: a rule or a
// middleware changed since the last fetch would otherwise be served stale.
// Every page is read, as resource discovery reads them, so a resource found
// past Traefik's first 100 routers has a router to copy.
func (f *TraefikFetcher) RunningHTTPRouters(ctx context.Context) ([]map[string]interface{}, error) {
	body, err := f.fetchAllPages(ctx, strings.TrimSuffix(f.config.URL, "/")+"/api/http/routers")
	if err != nil {
		return nil, fmt.Errorf("failed to read the running routers from the Traefik API: %w", err)
	}
	routers, err := DecodeArrayOrMap(body, func(router *map[string]interface{}, name string) {
		if *router == nil {
			*router = map[string]interface{}{}
		}
		if _, ok := (*router)["name"]; !ok {
			(*router)["name"] = name
		}
	})
	if err != nil {
		return nil, fmt.Errorf("failed to decode the running routers from the Traefik API: %w", err)
	}
	return routers, nil
}

// GetTraefikRouters returns all routers (HTTP, TCP, UDP can be filtered)
func (f *TraefikFetcher) GetTraefikRouters(ctx context.Context) ([]models.TraefikRouter, error) {
	data, err := f.FetchFullData(ctx)
	if err != nil {
		return nil, err
	}
	return data.HTTPRouters, nil
}

// GetTCPRouters returns TCP routers
func (f *TraefikFetcher) GetTCPRouters(ctx context.Context) ([]models.TCPRouter, error) {
	data, err := f.FetchFullData(ctx)
	if err != nil {
		return nil, err
	}
	return data.TCPRouters, nil
}

// GetUDPRouters returns UDP routers
func (f *TraefikFetcher) GetUDPRouters(ctx context.Context) ([]models.UDPRouter, error) {
	data, err := f.FetchFullData(ctx)
	if err != nil {
		return nil, err
	}
	return data.UDPRouters, nil
}

// GetTCPServices returns TCP services
func (f *TraefikFetcher) GetTCPServices(ctx context.Context) ([]models.TCPService, error) {
	data, err := f.FetchFullData(ctx)
	if err != nil {
		return nil, err
	}
	return data.TCPServices, nil
}

// GetUDPServices returns UDP services
func (f *TraefikFetcher) GetUDPServices(ctx context.Context) ([]models.UDPService, error) {
	data, err := f.FetchFullData(ctx)
	if err != nil {
		return nil, err
	}
	return data.UDPServices, nil
}

// GetTCPMiddlewares returns TCP middlewares
func (f *TraefikFetcher) GetTCPMiddlewares(ctx context.Context) ([]models.TCPMiddleware, error) {
	data, err := f.FetchFullData(ctx)
	if err != nil {
		return nil, err
	}
	return data.TCPMiddlewares, nil
}

// GetOverview returns the Traefik overview
func (f *TraefikFetcher) GetOverview(ctx context.Context) (*models.TraefikOverview, error) {
	data, err := f.FetchFullData(ctx)
	if err != nil {
		return nil, err
	}
	return data.Overview, nil
}

// GetVersion returns the Traefik version
func (f *TraefikFetcher) GetVersion(ctx context.Context) (*models.TraefikVersion, error) {
	data, err := f.FetchFullData(ctx)
	if err != nil {
		return nil, err
	}
	return data.Version, nil
}

// GetEntrypoints returns the Traefik entrypoints
func (f *TraefikFetcher) GetEntrypoints(ctx context.Context) ([]models.TraefikEntrypoint, error) {
	data, err := f.FetchFullData(ctx)
	if err != nil {
		return nil, err
	}
	return data.Entrypoints, nil
}
