package services

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/hhftechnology/middleware-manager/models"
)

// ServiceFetcher defines the interface for fetching services
type ServiceFetcher interface {
	FetchServices(ctx context.Context) (*models.ServiceCollection, error)
}

// ServiceFetcherFactory creates the appropriate service fetcher based on type
func NewServiceFetcher(config models.DataSourceConfig) (ServiceFetcher, error) {
	switch config.Type {
	case models.PangolinAPI:
		return NewPangolinServiceFetcher(config), nil
	case models.TraefikAPI:
		return NewTraefikServiceFetcher(config), nil
	default:
		return nil, fmt.Errorf("unknown data source type: %s", config.Type)
	}
}

// PangolinServiceFetcher fetches services from Pangolin API
type PangolinServiceFetcher struct {
	config     models.DataSourceConfig
	httpClient *http.Client
}

// NewPangolinServiceFetcher creates a new Pangolin API fetcher for services
func NewPangolinServiceFetcher(config models.DataSourceConfig) *PangolinServiceFetcher {
	return &PangolinServiceFetcher{
		config:     config,
		httpClient: GetHTTPClient(),
	}
}

// FetchServices fetches services from Pangolin API
func (f *PangolinServiceFetcher) FetchServices(ctx context.Context) (*models.ServiceCollection, error) {
	// Create HTTP request
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.config.URL+"/traefik-config", nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	// Add basic auth if configured
	if f.config.BasicAuth.Username != "" {
		req.SetBasicAuth(f.config.BasicAuth.Username, f.config.BasicAuth.Password)
	}

	// Execute request
	resp, err := f.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("HTTP request failed: %w", err)
	}
	defer resp.Body.Close()

	// Check status code
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status code: %d", resp.StatusCode)
	}

	// Process response
	body, err := readUpstreamBody(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	// Parse the Pangolin config (which includes services)
	var config models.PangolinTraefikConfig
	if err := json.Unmarshal(body, &config); err != nil {
		return nil, fmt.Errorf("failed to parse JSON: %w", err)
	}

	// Convert Pangolin services to our internal model
	services := &models.ServiceCollection{
		Services: make([]models.Service, 0),
	}

	// Services are taken in name order so the same configuration always
	// yields the same list.
	ids := make([]string, 0, len(config.HTTP.Services))
	for id := range config.HTTP.Services {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	for _, id := range ids {
		service := config.HTTP.Services[id]
		// Skip system services
		if isPangolinSystemService(id) {
			continue
		}

		// Extract service configuration
		serviceConfig := make(map[string]interface{})

		// Determine service type based on structure
		serviceType := determineServiceType(service)

		// Extract the appropriate configuration based on type
		switch serviceType {
		case string(models.LoadBalancerType):
			if lb, ok := service.LoadBalancer.(map[string]interface{}); ok {
				serviceConfig = lb
			}
		case string(models.WeightedType):
			if w, ok := service.Weighted.(map[string]interface{}); ok {
				serviceConfig = w
			}
		case string(models.MirroringType):
			if m, ok := service.Mirroring.(map[string]interface{}); ok {
				serviceConfig = m
			}
		case string(models.FailoverType):
			if f, ok := service.Failover.(map[string]interface{}); ok {
				serviceConfig = f
			}
		}

		// Create new service
		configJSON, err := json.Marshal(serviceConfig)
		if err != nil {
			slog.Warn("a service from Pangolin was skipped because its configuration could not be encoded", slog.String("service", id), slog.String("error", err.Error()))
			continue
		}

		newService := models.Service{
			ID:        id,
			Name:      id, // Use ID as name by default
			Type:      serviceType,
			Config:    string(configJSON),
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
		}

		services.Services = append(services.Services, newService)
	}

	// The Pangolin configuration carries HTTP services only, so there are no
	// TCP or UDP services to read from it.

	slog.Debug("services read from pangolin", slog.Int("services", len(services.Services)))
	return services, nil
}

// determineServiceType determines the service type from the service structure
func determineServiceType(service models.PangolinService) string {
	// Check for various service types
	if service.LoadBalancer != nil {
		return string(models.LoadBalancerType)
	}
	if service.Weighted != nil {
		return string(models.WeightedType)
	}
	if service.Mirroring != nil {
		return string(models.MirroringType)
	}
	if service.Failover != nil {
		return string(models.FailoverType)
	}

	// Default to LoadBalancer if can't determine
	return string(models.LoadBalancerType)
}

// isPangolinSystemService checks if a service is a Pangolin system service (to be skipped)
func isPangolinSystemService(serviceID string) bool {
	systemPrefixes := []string{
		"api-service",
		"next-service",
		"noop",
	}

	for _, prefix := range systemPrefixes {
		if strings.Contains(serviceID, prefix) {
			return true
		}
	}

	return false
}
