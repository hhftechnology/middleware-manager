package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/hhftechnology/middleware-manager/internal/logging"
	"github.com/hhftechnology/middleware-manager/models"
)

// layer4Failures remembers whether Traefik's TCP and UDP service lists could
// be read. It lives beyond one fetcher because the watcher makes a new fetcher
// on every pass, and a failure that repeats each pass is written once.
var layer4Failures logging.Failures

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
	// Try the configured URL first
	services, err := f.fetchServicesFromURL(ctx, f.config.URL)
	if err == nil {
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
	logOutcome(ctx, &layer4Failures, "tcp", err,
		"TCP services could not be read from the Traefik API; HTTP services are still read",
		"TCP services are read from the Traefik API again", slog.String("url", baseURL))
	udpServices, err := f.fetchLayer4Services(ctx, baseURL, "udp")
	logOutcome(ctx, &layer4Failures, "udp", err,
		"UDP services could not be read from the Traefik API; HTTP services are still read",
		"UDP services are read from the Traefik API again", slog.String("url", baseURL))

	services := &models.ServiceCollection{
		Services: make([]models.Service, 0, len(httpServices)+len(tcpServices)+len(udpServices)),
	}
	services.Services = append(services.Services, httpServices...)
	services.Services = append(services.Services, tcpServices...)
	services.Services = append(services.Services, udpServices...)

	slog.Debug("services read from traefik", slog.Int("http", len(httpServices)),
		slog.Int("tcp", len(tcpServices)), slog.Int("udp", len(udpServices)))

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
			slog.Warn("a service from Traefik was skipped because its configuration could not be encoded", slog.String("service", name), slog.String("error", err.Error()))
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

// processTraefikService extracts service information from a Traefik API response.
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
		slog.Warn("a service from Traefik is stored with an empty configuration because its configuration could not be encoded", slog.String("error", err.Error()))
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
