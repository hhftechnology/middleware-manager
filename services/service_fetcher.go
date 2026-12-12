package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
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
			log.Printf("Failed to marshal service config for %s: %v", id, err)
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

	log.Printf("Fetched %d services from Pangolin API", len(services.Services))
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

// TraefikServiceFetcher fetches services from Traefik API
type TraefikServiceFetcher struct {
	config     models.DataSourceConfig
	httpClient *http.Client
}

// NewTraefikServiceFetcher creates a new Traefik API fetcher for services
func NewTraefikServiceFetcher(config models.DataSourceConfig) *TraefikServiceFetcher {
	return &TraefikServiceFetcher{
		config:     config,
		httpClient: GetHTTPClient(),
	}
}

// FetchServices fetches services from the configured Traefik API
func (f *TraefikServiceFetcher) FetchServices(ctx context.Context) (*models.ServiceCollection, error) {
	log.Println("Fetching services from Traefik API...")

	// Try the configured URL first
	services, err := f.fetchServicesFromURL(ctx, f.config.URL)
	if err == nil {
		log.Printf("Successfully fetched services from %s", f.config.URL)
		return services, nil
	}

	return nil, fmt.Errorf("failed to fetch services from the Traefik API at %s: %w", f.config.URL, err)
}

// fetchServicesFromURL fetches services from a specific URL
func (f *TraefikServiceFetcher) fetchServicesFromURL(ctx context.Context, baseURL string) (*models.ServiceCollection, error) {
	// Fetch HTTP services
	httpServices, err := f.fetchHTTPServices(ctx, baseURL)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch HTTP services: %w", err)
	}

	// TCP and UDP services are optional: a Traefik without them, or one that
	// cannot answer for them, still yields its HTTP services.
	tcpServices, err := f.fetchLayer4Services(ctx, baseURL, "tcp")
	if err != nil {
		log.Printf("Warning: Failed to fetch TCP services: %v", err)
	}
	udpServices, err := f.fetchLayer4Services(ctx, baseURL, "udp")
	if err != nil {
		log.Printf("Warning: Failed to fetch UDP services: %v", err)
	}

	services := &models.ServiceCollection{
		Services: make([]models.Service, 0, len(httpServices)+len(tcpServices)+len(udpServices)),
	}
	services.Services = append(services.Services, httpServices...)
	services.Services = append(services.Services, tcpServices...)
	services.Services = append(services.Services, udpServices...)

	log.Printf("Fetched %d total services from Traefik API (%d HTTP, %d TCP, %d UDP)",
		len(services.Services), len(httpServices), len(tcpServices), len(udpServices))

	return services, nil
}

// errEndpointMissing reports that Traefik has no such endpoint, which older
// versions answer for the UDP and TCP service lists.
var errEndpointMissing = errors.New("the Traefik API has no such endpoint")

// getServicesJSON asks the Traefik API for one services endpoint and returns
// the body of a 200 answer.
func (f *TraefikServiceFetcher) getServicesJSON(ctx context.Context, baseURL, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+path, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	if f.config.BasicAuth.Username != "" {
		req.SetBasicAuth(f.config.BasicAuth.Username, f.config.BasicAuth.Password)
	}

	resp, err := f.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("HTTP request failed: %w", err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, errEndpointMissing
	default:
		return nil, fmt.Errorf("unexpected status code: %d", resp.StatusCode)
	}

	body, err := readUpstreamBody(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}
	return body, nil
}

// fetchHTTPServices reads the HTTP services, in name order whichever form
// Traefik sends them in, leaving out its own internal ones.
func (f *TraefikServiceFetcher) fetchHTTPServices(ctx context.Context, baseURL string) ([]models.Service, error) {
	body, err := f.getServicesJSON(ctx, baseURL, "/api/http/services")
	if err != nil {
		return nil, err
	}

	traefikServices, err := DecodeArrayOrMap[models.TraefikService](body, func(s *models.TraefikService, name string) {
		s.Name = name
	})
	if err != nil {
		return nil, fmt.Errorf("failed to parse services JSON: %w", err)
	}

	services := make([]models.Service, 0, len(traefikServices))
	for _, traefikService := range traefikServices {
		if traefikService.Provider == "internal" {
			continue
		}
		if service := processTraefikService(traefikService); service != nil {
			services = append(services, *service)
		}
	}
	return services, nil
}

// fetchLayer4Services reads the TCP or UDP services, named by protocol. A
// Traefik without that endpoint has none, which is not an error. Each service
// is stored as a load balancer with its load balancer settings, or with the
// whole entry when it has none.
func (f *TraefikServiceFetcher) fetchLayer4Services(ctx context.Context, baseURL, protocol string) ([]models.Service, error) {
	body, err := f.getServicesJSON(ctx, baseURL, "/api/"+protocol+"/services")
	if errors.Is(err, errEndpointMissing) {
		return []models.Service{}, nil
	}
	if err != nil {
		return nil, err
	}

	entries, err := DecodeArrayOrMap[map[string]interface{}](body, func(entry *map[string]interface{}, name string) {
		if *entry == nil {
			*entry = map[string]interface{}{}
		}
		(*entry)["name"] = name
	})
	if err != nil {
		return nil, fmt.Errorf("failed to parse %s services JSON: %w", strings.ToUpper(protocol), err)
	}

	services := make([]models.Service, 0, len(entries))
	for i, entry := range entries {
		if provider, _ := entry["provider"].(string); provider == "internal" {
			continue
		}
		name, _ := entry["name"].(string)
		if name == "" {
			name = fmt.Sprintf("%s-service-%d", protocol, i)
		}

		config := entry
		if lb, ok := entry["loadBalancer"].(map[string]interface{}); ok {
			config = lb
		}
		configJSON, err := json.Marshal(config)
		if err != nil {
			log.Printf("Failed to marshal service config for %s: %v", name, err)
			continue
		}

		now := time.Now()
		services = append(services, models.Service{
			ID:        name,
			Name:      name,
			Type:      string(models.LoadBalancerType),
			Config:    string(configJSON),
			CreatedAt: now,
			UpdatedAt: now,
		})
	}
	return services, nil
}

// processTraefikService extracts service information from Traefik API response
// Update the processTraefikService function signature and implementation:

func processTraefikService(traefikService models.TraefikService) *models.Service {
	// Skip system services
	if isTraefikSystemService(traefikService.Name) {
		return nil
	}

	// Determine service type and extract config
	serviceType := string(models.LoadBalancerType) // Default
	var config map[string]interface{}

	if traefikService.LoadBalancer != nil {
		// Most common case: LoadBalancer
		config = make(map[string]interface{})

		// Extract servers
		if traefikService.LoadBalancer.Servers != nil {
			config["servers"] = traefikService.LoadBalancer.Servers
		}

		// Extract other loadbalancer properties
		if traefikService.LoadBalancer.PassHostHeader != nil {
			config["passHostHeader"] = traefikService.LoadBalancer.PassHostHeader
		}

		if traefikService.LoadBalancer.Sticky != nil {
			config["sticky"] = traefikService.LoadBalancer.Sticky
		}

		if traefikService.LoadBalancer.HealthCheck != nil {
			config["healthCheck"] = traefikService.LoadBalancer.HealthCheck
		}
	} else if traefikService.Weighted != nil {
		// Weighted service
		serviceType = string(models.WeightedType)
		config = make(map[string]interface{})

		// Extract weighted service properties
		if traefikService.Weighted.Services != nil {
			config["services"] = traefikService.Weighted.Services
		}

		if traefikService.Weighted.Sticky != nil {
			config["sticky"] = traefikService.Weighted.Sticky
		}

		if traefikService.Weighted.HealthCheck != nil {
			config["healthCheck"] = traefikService.Weighted.HealthCheck
		}
	} else if traefikService.Mirroring != nil {
		// Mirroring service
		serviceType = string(models.MirroringType)
		config = make(map[string]interface{})

		// Extract mirroring service properties
		if traefikService.Mirroring.Service != "" {
			config["service"] = traefikService.Mirroring.Service
		}

		if traefikService.Mirroring.Mirrors != nil {
			config["mirrors"] = traefikService.Mirroring.Mirrors
		}

		if traefikService.Mirroring.MaxBodySize != nil {
			config["maxBodySize"] = traefikService.Mirroring.MaxBodySize
		}

		if traefikService.Mirroring.MirrorBody != nil {
			config["mirrorBody"] = traefikService.Mirroring.MirrorBody
		}

		if traefikService.Mirroring.HealthCheck != nil {
			config["healthCheck"] = traefikService.Mirroring.HealthCheck
		}
	} else if traefikService.Failover != nil {
		// Failover service
		serviceType = string(models.FailoverType)
		config = make(map[string]interface{})

		// Extract failover service properties
		if traefikService.Failover.Service != "" {
			config["service"] = traefikService.Failover.Service
		}

		if traefikService.Failover.Fallback != "" {
			config["fallback"] = traefikService.Failover.Fallback
		}

		if traefikService.Failover.HealthCheck != nil {
			config["healthCheck"] = traefikService.Failover.HealthCheck
		}
	} else {
		// Unknown service type or empty config
		config = make(map[string]interface{})
	}

	// Convert config to JSON
	configJSON, err := json.Marshal(config)
	if err != nil {
		log.Printf("Error marshaling service config: %v", err)
		configJSON = []byte("{}")
	}

	return &models.Service{
		ID:        traefikService.Name,
		Name:      traefikService.Name,
		Type:      serviceType,
		Config:    string(configJSON),
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
}

// isTraefikSystemService checks if a service is a Traefik system service (to be skipped)
func isTraefikSystemService(serviceID string) bool {
	systemPrefixes := []string{
		"api@internal",
		"dashboard@internal",
		"noop@internal",
		"acme-http@internal",
	}

	for _, prefix := range systemPrefixes {
		if strings.Contains(serviceID, prefix) {
			return true
		}
	}

	return false
}
