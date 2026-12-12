package services

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/hhftechnology/middleware-manager/models"
)

func newLoadBalancer(url string) *struct {
	Servers []struct {
		URL     string `json:"url,omitempty"`
		Address string `json:"address,omitempty"`
		Weight  *int   `json:"weight,omitempty"`
	} `json:"servers,omitempty"`
	PassHostHeader *bool       `json:"passHostHeader,omitempty"`
	Sticky         interface{} `json:"sticky,omitempty"`
	HealthCheck    interface{} `json:"healthCheck,omitempty"`
} {
	return &struct {
		Servers []struct {
			URL     string `json:"url,omitempty"`
			Address string `json:"address,omitempty"`
			Weight  *int   `json:"weight,omitempty"`
		} `json:"servers,omitempty"`
		PassHostHeader *bool       `json:"passHostHeader,omitempty"`
		Sticky         interface{} `json:"sticky,omitempty"`
		HealthCheck    interface{} `json:"healthCheck,omitempty"`
	}{
		Servers: []struct {
			URL     string `json:"url,omitempty"`
			Address string `json:"address,omitempty"`
			Weight  *int   `json:"weight,omitempty"`
		}{
			{URL: url},
		},
	}
}

func newWeighted(name string, weight int) *struct {
	Services []struct {
		Name   string `json:"name"`
		Weight int    `json:"weight"`
	} `json:"services,omitempty"`
	Sticky      interface{} `json:"sticky,omitempty"`
	HealthCheck interface{} `json:"healthCheck,omitempty"`
} {
	return &struct {
		Services []struct {
			Name   string `json:"name"`
			Weight int    `json:"weight"`
		} `json:"services,omitempty"`
		Sticky      interface{} `json:"sticky,omitempty"`
		HealthCheck interface{} `json:"healthCheck,omitempty"`
	}{
		Services: []struct {
			Name   string `json:"name"`
			Weight int    `json:"weight"`
		}{
			{Name: name, Weight: weight},
		},
	}
}

func newMirroring(name string, percent int, service string) *struct {
	Service string `json:"service"`
	Mirrors []struct {
		Name    string `json:"name"`
		Percent int    `json:"percent"`
	} `json:"mirrors,omitempty"`
	MaxBodySize *int        `json:"maxBodySize,omitempty"`
	MirrorBody  *bool       `json:"mirrorBody,omitempty"`
	HealthCheck interface{} `json:"healthCheck,omitempty"`
} {
	return &struct {
		Service string `json:"service"`
		Mirrors []struct {
			Name    string `json:"name"`
			Percent int    `json:"percent"`
		} `json:"mirrors,omitempty"`
		MaxBodySize *int        `json:"maxBodySize,omitempty"`
		MirrorBody  *bool       `json:"mirrorBody,omitempty"`
		HealthCheck interface{} `json:"healthCheck,omitempty"`
	}{
		Service: service,
		Mirrors: []struct {
			Name    string `json:"name"`
			Percent int    `json:"percent"`
		}{
			{Name: name, Percent: percent},
		},
	}
}

func newFailover(service, fallback string) *struct {
	Service     string      `json:"service"`
	Fallback    string      `json:"fallback"`
	HealthCheck interface{} `json:"healthCheck,omitempty"`
} {
	return &struct {
		Service     string      `json:"service"`
		Fallback    string      `json:"fallback"`
		HealthCheck interface{} `json:"healthCheck,omitempty"`
	}{
		Service:  service,
		Fallback: fallback,
	}
}

// TestNewServiceFetcher_Pangolin tests creating Pangolin service fetcher
func TestNewServiceFetcher_Pangolin(t *testing.T) {
	config := models.DataSourceConfig{
		Type: models.PangolinAPI,
		URL:  "http://localhost:3001",
	}

	fetcher, err := NewServiceFetcher(config)
	if err != nil {
		t.Fatalf("NewServiceFetcher() error = %v", err)
	}

	if fetcher == nil {
		t.Fatal("NewServiceFetcher() returned nil")
	}

	_, ok := fetcher.(*PangolinServiceFetcher)
	if !ok {
		t.Error("expected PangolinServiceFetcher type")
	}
}

// TestNewServiceFetcher_Traefik tests creating Traefik service fetcher
func TestNewServiceFetcher_Traefik(t *testing.T) {
	config := models.DataSourceConfig{
		Type: models.TraefikAPI,
		URL:  "http://localhost:8080",
	}

	fetcher, err := NewServiceFetcher(config)
	if err != nil {
		t.Fatalf("NewServiceFetcher() error = %v", err)
	}

	if fetcher == nil {
		t.Fatal("NewServiceFetcher() returned nil")
	}

	_, ok := fetcher.(*TraefikServiceFetcher)
	if !ok {
		t.Error("expected TraefikServiceFetcher type")
	}
}

// TestNewServiceFetcher_UnknownType tests error for unknown type
func TestNewServiceFetcher_UnknownType(t *testing.T) {
	config := models.DataSourceConfig{
		Type: "unknown",
		URL:  "http://localhost:8080",
	}

	_, err := NewServiceFetcher(config)
	if err == nil {
		t.Error("NewServiceFetcher() should error for unknown type")
	}
}

// TestNewPangolinServiceFetcher tests Pangolin fetcher creation
func TestNewPangolinServiceFetcher(t *testing.T) {
	config := models.DataSourceConfig{
		URL: "http://localhost:3001",
	}

	fetcher := NewPangolinServiceFetcher(config)

	if fetcher == nil {
		t.Fatal("NewPangolinServiceFetcher() returned nil")
	}
	if fetcher.httpClient == nil {
		t.Error("httpClient is nil")
	}
	if fetcher.config.URL != config.URL {
		t.Errorf("URL = %q, want %q", fetcher.config.URL, config.URL)
	}
}

// TestNewTraefikServiceFetcher tests Traefik fetcher creation
func TestNewTraefikServiceFetcher(t *testing.T) {
	config := models.DataSourceConfig{
		URL: "http://localhost:8080",
	}

	fetcher := NewTraefikServiceFetcher(config)

	if fetcher == nil {
		t.Fatal("NewTraefikServiceFetcher() returned nil")
	}
	if fetcher.httpClient == nil {
		t.Error("httpClient is nil")
	}
}

// TestPangolinServiceFetcher_FetchServices tests Pangolin service fetching
func TestPangolinServiceFetcher_FetchServices(t *testing.T) {
	// Create mock Pangolin server
	var pangolinConfig models.PangolinTraefikConfig
	pangolinConfig.HTTP.Services = map[string]models.PangolinService{
		"web-service": {
			LoadBalancer: map[string]interface{}{
				"servers": []map[string]interface{}{
					{"url": "http://backend:8080"},
				},
			},
		},
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/traefik-config" {
			json.NewEncoder(w).Encode(pangolinConfig)
		} else {
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	config := models.DataSourceConfig{
		URL: server.URL,
	}
	fetcher := NewPangolinServiceFetcher(config)

	ctx := context.Background()
	services, err := fetcher.FetchServices(ctx)
	if err != nil {
		t.Fatalf("FetchServices() error = %v", err)
	}

	if services == nil {
		t.Fatal("FetchServices() returned nil")
	}

	if len(services.Services) != 1 {
		t.Errorf("expected 1 service, got %d", len(services.Services))
	}
}

// TestPangolinServiceFetcher_FetchServices_WithAuth tests auth
func TestPangolinServiceFetcher_FetchServices_WithAuth(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "admin" || pass != "secret" {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		json.NewEncoder(w).Encode(models.PangolinTraefikConfig{})
	}))
	defer server.Close()

	config := models.DataSourceConfig{
		URL: server.URL,
		BasicAuth: struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}{
			Username: "admin",
			Password: "secret",
		},
	}
	fetcher := NewPangolinServiceFetcher(config)

	ctx := context.Background()
	_, err := fetcher.FetchServices(ctx)
	if err != nil {
		t.Fatalf("FetchServices() with auth error = %v", err)
	}
}

// TestPangolinServiceFetcher_FetchServices_ServerError tests error handling
func TestPangolinServiceFetcher_FetchServices_ServerError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
	}))
	defer server.Close()

	config := models.DataSourceConfig{
		URL: server.URL,
	}
	fetcher := NewPangolinServiceFetcher(config)

	ctx := context.Background()
	_, err := fetcher.FetchServices(ctx)
	if err == nil {
		t.Error("FetchServices() should error on server error")
	}
}

// TestTraefikServiceFetcher_FetchServices tests Traefik service fetching
func TestTraefikServiceFetcher_FetchServices(t *testing.T) {
	// Create mock Traefik server
	httpServices := []models.TraefikService{
		{
			Name:         "web-service@docker",
			Provider:     "docker",
			LoadBalancer: newLoadBalancer("http://backend:8080"),
		},
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/http/services":
			json.NewEncoder(w).Encode(httpServices)
		case "/api/tcp/services":
			json.NewEncoder(w).Encode([]interface{}{})
		case "/api/udp/services":
			json.NewEncoder(w).Encode([]interface{}{})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	config := models.DataSourceConfig{
		URL: server.URL,
	}
	fetcher := NewTraefikServiceFetcher(config)

	ctx := context.Background()
	services, err := fetcher.FetchServices(ctx)
	if err != nil {
		t.Fatalf("FetchServices() error = %v", err)
	}

	if services == nil {
		t.Fatal("FetchServices() returned nil")
	}

	if len(services.Services) != 1 {
		t.Errorf("expected 1 service, got %d", len(services.Services))
	}
}

// TestTraefikServiceFetcher_FetchServices_MapResponse tests map response format
func TestTraefikServiceFetcher_FetchServices_MapResponse(t *testing.T) {
	// Some Traefik versions return services as a map
	httpServices := map[string]models.TraefikService{
		"web-service@docker": {
			Provider:     "docker",
			LoadBalancer: newLoadBalancer("http://backend:8080"),
		},
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/http/services":
			json.NewEncoder(w).Encode(httpServices)
		case "/api/tcp/services":
			json.NewEncoder(w).Encode(map[string]interface{}{})
		case "/api/udp/services":
			json.NewEncoder(w).Encode(map[string]interface{}{})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	config := models.DataSourceConfig{
		URL: server.URL,
	}
	fetcher := NewTraefikServiceFetcher(config)

	ctx := context.Background()
	services, err := fetcher.FetchServices(ctx)
	if err != nil {
		t.Fatalf("FetchServices() error = %v", err)
	}

	if len(services.Services) != 1 {
		t.Errorf("expected 1 service, got %d", len(services.Services))
	}
}

// TestTraefikServiceFetcher_FetchServices_SkipsInternal tests skipping internal services
func TestTraefikServiceFetcher_FetchServices_SkipsInternal(t *testing.T) {
	httpServices := []models.TraefikService{
		{
			Name:     "api@internal",
			Provider: "internal",
		},
		{
			Name:         "user-service@docker",
			Provider:     "docker",
			LoadBalancer: newLoadBalancer("http://backend:8080"),
		},
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/http/services":
			json.NewEncoder(w).Encode(httpServices)
		case "/api/tcp/services":
			json.NewEncoder(w).Encode([]interface{}{})
		case "/api/udp/services":
			json.NewEncoder(w).Encode([]interface{}{})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	config := models.DataSourceConfig{
		URL: server.URL,
	}
	fetcher := NewTraefikServiceFetcher(config)

	ctx := context.Background()
	services, err := fetcher.FetchServices(ctx)
	if err != nil {
		t.Fatalf("FetchServices() error = %v", err)
	}

	// Should only have 1 service (internal skipped)
	if len(services.Services) != 1 {
		t.Errorf("expected 1 service (internal skipped), got %d", len(services.Services))
	}
}

// TestTraefikServiceFetcher_ContextCancellation tests context handling
func TestTraefikServiceFetcher_ContextCancellation(t *testing.T) {
	var reached atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
		<-r.Context().Done()
	}))
	defer server.Close()

	fetcher := NewTraefikServiceFetcher(models.DataSourceConfig{URL: server.URL})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := fetcher.FetchServices(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
	if n := reached.Load(); n != 0 {
		t.Errorf("server reached %d times after the caller gave up, want 0", n)
	}
}

// TestDetermineServiceType tests service type determination
func TestDetermineServiceType(t *testing.T) {
	tests := []struct {
		name     string
		service  models.PangolinService
		expected string
	}{
		{
			name: "load balancer",
			service: models.PangolinService{
				LoadBalancer: map[string]interface{}{
					"servers": []interface{}{},
				},
			},
			expected: string(models.LoadBalancerType),
		},
		{
			name: "weighted",
			service: models.PangolinService{
				Weighted: map[string]interface{}{
					"services": []interface{}{},
				},
			},
			expected: string(models.WeightedType),
		},
		{
			name: "mirroring",
			service: models.PangolinService{
				Mirroring: map[string]interface{}{
					"service": "main",
				},
			},
			expected: string(models.MirroringType),
		},
		{
			name: "failover",
			service: models.PangolinService{
				Failover: map[string]interface{}{
					"service":  "main",
					"fallback": "backup",
				},
			},
			expected: string(models.FailoverType),
		},
		{
			name:     "default to load balancer",
			service:  models.PangolinService{},
			expected: string(models.LoadBalancerType),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := determineServiceType(tt.service)
			if got != tt.expected {
				t.Errorf("determineServiceType() = %q, want %q", got, tt.expected)
			}
		})
	}
}

// TestIsPangolinSystemService tests system service detection
func TestIsPangolinSystemService(t *testing.T) {
	tests := []struct {
		serviceID string
		expected  bool
	}{
		{"api-service@file", true},
		{"next-service@file", true},
		{"noop@internal", true},
		{"user-service@file", false},
		{"my-api@docker", false},
	}

	for _, tt := range tests {
		t.Run(tt.serviceID, func(t *testing.T) {
			got := isPangolinSystemService(tt.serviceID)
			if got != tt.expected {
				t.Errorf("isPangolinSystemService(%q) = %v, want %v", tt.serviceID, got, tt.expected)
			}
		})
	}
}

// TestIsTraefikSystemService tests Traefik system service detection
func TestIsTraefikSystemService(t *testing.T) {
	tests := []struct {
		serviceID string
		expected  bool
	}{
		{"api@internal", true},
		{"dashboard@internal", true},
		{"noop@internal", true},
		{"acme-http@internal", true},
		{"user-service@docker", false},
		{"my-service@file", false},
	}

	for _, tt := range tests {
		t.Run(tt.serviceID, func(t *testing.T) {
			got := isTraefikSystemService(tt.serviceID)
			if got != tt.expected {
				t.Errorf("isTraefikSystemService(%q) = %v, want %v", tt.serviceID, got, tt.expected)
			}
		})
	}
}

// TestProcessTraefikService tests Traefik service processing
func TestProcessTraefikService(t *testing.T) {
	tests := []struct {
		name     string
		service  models.TraefikService
		wantNil  bool
		wantType string
	}{
		{
			name: "load balancer service",
			service: models.TraefikService{
				Name:         "web@docker",
				Provider:     "docker",
				LoadBalancer: newLoadBalancer("http://localhost:8080"),
			},
			wantNil:  false,
			wantType: string(models.LoadBalancerType),
		},
		{
			name: "weighted service",
			service: models.TraefikService{
				Name:     "weighted@file",
				Provider: "file",
				Weighted: newWeighted("svc1", 50),
			},
			wantNil:  false,
			wantType: string(models.WeightedType),
		},
		{
			name: "mirroring service",
			service: models.TraefikService{
				Name:      "mirror@file",
				Provider:  "file",
				Mirroring: newMirroring("mirror1", 10, "main-service"),
			},
			wantNil:  false,
			wantType: string(models.MirroringType),
		},
		{
			name: "failover service",
			service: models.TraefikService{
				Name:     "failover@file",
				Provider: "file",
				Failover: newFailover("main-service", "backup-service"),
			},
			wantNil:  false,
			wantType: string(models.FailoverType),
		},
		{
			name: "system service skipped",
			service: models.TraefikService{
				Name:     "api@internal",
				Provider: "internal",
			},
			wantNil: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := processTraefikService(tt.service)

			if tt.wantNil {
				if result != nil {
					t.Error("expected nil result for system service")
				}
				return
			}

			if result == nil {
				t.Fatal("processTraefikService() returned nil")
			}

			if result.Type != tt.wantType {
				t.Errorf("Type = %q, want %q", result.Type, tt.wantType)
			}

			if result.ID != tt.service.Name {
				t.Errorf("ID = %q, want %q", result.ID, tt.service.Name)
			}
		})
	}
}

// hostRecorder answers every request with 503 and records the hosts asked.
type hostRecorder struct {
	mu    sync.Mutex
	hosts map[string]bool
}

func (h *hostRecorder) RoundTrip(r *http.Request) (*http.Response, error) {
	h.mu.Lock()
	h.hosts[r.URL.Host] = true
	h.mu.Unlock()
	return &http.Response{
		StatusCode: http.StatusServiceUnavailable,
		Body:       io.NopCloser(strings.NewReader("")),
		Request:    r,
	}, nil
}

// TestTraefikFetchers_StayOnTheConfiguredSource checks that a failing Traefik
// source is reported as failing, and that no other address is tried in its place.
func TestTraefikFetchers_StayOnTheConfiguredSource(t *testing.T) {
	config := models.DataSourceConfig{Type: models.TraefikAPI, URL: "http://edge.test:8080"}
	tests := []struct {
		name    string
		wantErr string
		fetch   func(*http.Client) error
	}{
		{"services", "unexpected status code: 503", func(c *http.Client) error {
			f := NewTraefikServiceFetcher(config)
			f.httpClient = c
			_, err := f.FetchServices(context.Background())
			return err
		}},
		// Both critical endpoints fail; they are named in a fixed order.
		{"resources", "critical endpoints failed: http_routers: unexpected status code: 503; version: unexpected status code: 503", func(c *http.Client) error {
			f := NewTraefikFetcher(config)
			f.httpClient = c
			_, err := f.FetchResources(context.Background())
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := &hostRecorder{hosts: map[string]bool{}}
			err := tt.fetch(&http.Client{Transport: rec})
			if err == nil || !strings.Contains(err.Error(), config.URL) || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want one naming %s and saying %q", err, config.URL, tt.wantErr)
			}
			if len(rec.hosts) != 1 || !rec.hosts["edge.test:8080"] {
				t.Errorf("hosts asked = %v, want only edge.test:8080", rec.hosts)
			}
		})
	}
}

// TestTraefikServiceFetcher_TCPServices tests TCP service fetching
func TestTraefikServiceFetcher_TCPServices(t *testing.T) {
	tcpServices := []map[string]interface{}{
		{
			"name":     "tcp-service@docker",
			"provider": "docker",
			"loadBalancer": map[string]interface{}{
				"servers": []interface{}{
					map[string]interface{}{"address": "backend:3306"},
				},
			},
		},
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/http/services":
			json.NewEncoder(w).Encode([]models.TraefikService{})
		case "/api/tcp/services":
			json.NewEncoder(w).Encode(tcpServices)
		case "/api/udp/services":
			json.NewEncoder(w).Encode([]interface{}{})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	config := models.DataSourceConfig{
		URL: server.URL,
	}
	fetcher := NewTraefikServiceFetcher(config)

	ctx := context.Background()
	services, err := fetcher.FetchServices(ctx)
	if err != nil {
		t.Fatalf("FetchServices() error = %v", err)
	}

	// Should have the TCP service
	if len(services.Services) != 1 {
		t.Errorf("expected 1 TCP service, got %d", len(services.Services))
	}
}

// TestTraefikServiceFetcher_UDPServices tests UDP service fetching
func TestTraefikServiceFetcher_UDPServices(t *testing.T) {
	udpServices := []map[string]interface{}{
		{
			"name":     "dns-service@docker",
			"provider": "docker",
			"loadBalancer": map[string]interface{}{
				"servers": []interface{}{
					map[string]interface{}{"address": "dns-server:53"},
				},
			},
		},
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/http/services":
			json.NewEncoder(w).Encode([]models.TraefikService{})
		case "/api/tcp/services":
			json.NewEncoder(w).Encode([]interface{}{})
		case "/api/udp/services":
			json.NewEncoder(w).Encode(udpServices)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	config := models.DataSourceConfig{
		URL: server.URL,
	}
	fetcher := NewTraefikServiceFetcher(config)

	ctx := context.Background()
	services, err := fetcher.FetchServices(ctx)
	if err != nil {
		t.Fatalf("FetchServices() error = %v", err)
	}

	// Should have the UDP service
	if len(services.Services) != 1 {
		t.Errorf("expected 1 UDP service, got %d", len(services.Services))
	}
}

// TestTraefikServiceFetcher_UDPNotSupported tests handling UDP not supported
func TestTraefikServiceFetcher_UDPNotSupported(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/http/services":
			json.NewEncoder(w).Encode([]models.TraefikService{})
		case "/api/tcp/services":
			json.NewEncoder(w).Encode([]interface{}{})
		case "/api/udp/services":
			http.NotFound(w, r) // UDP not supported
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	config := models.DataSourceConfig{
		URL: server.URL,
	}
	fetcher := NewTraefikServiceFetcher(config)

	ctx := context.Background()
	services, err := fetcher.FetchServices(ctx)
	if err != nil {
		t.Fatalf("FetchServices() error = %v (should handle UDP not found gracefully)", err)
	}

	if services == nil {
		t.Fatal("expected non-nil services")
	}
}

// manyNames are enough names that a list built from map order would come out
// of order on almost every run.
var manyNames = []string{"golf", "alpha", "kilo", "echo", "charlie", "india", "bravo", "juliet", "delta", "hotel", "foxtrot"}

func serviceIDs(collection *models.ServiceCollection) []string {
	ids := make([]string, 0, len(collection.Services))
	for _, s := range collection.Services {
		ids = append(ids, s.ID)
	}
	return ids
}

// TestServiceFetchersListServicesInNameOrder checks that a services answer
// sent as a map, where Go gives no order, always comes back sorted by name.
func TestServiceFetchersListServicesInNameOrder(t *testing.T) {
	sorted := append([]string(nil), manyNames...)
	slices.Sort(sorted)

	asMap := func(entry func(name string) interface{}) map[string]interface{} {
		out := make(map[string]interface{}, len(manyNames))
		for _, name := range manyNames {
			out[name] = entry(name)
		}
		return out
	}
	loadBalancer := func(string) interface{} {
		return map[string]interface{}{"loadBalancer": map[string]interface{}{"servers": []interface{}{map[string]interface{}{"url": "http://10.0.0.1"}}}}
	}

	tests := []struct {
		name   string
		source models.DataSourceType
		paths  map[string]interface{}
		want   []string
	}{
		{
			name:   "Pangolin",
			source: models.PangolinAPI,
			paths: map[string]interface{}{
				"/traefik-config": map[string]interface{}{"http": map[string]interface{}{"services": asMap(loadBalancer)}},
			},
			want: sorted,
		},
		{
			name:   "Traefik HTTP services",
			source: models.TraefikAPI,
			paths:  map[string]interface{}{"/api/http/services": asMap(loadBalancer)},
			want:   sorted,
		},
		{
			name:   "Traefik TCP services",
			source: models.TraefikAPI,
			paths: map[string]interface{}{
				"/api/http/services": []interface{}{},
				"/api/tcp/services":  asMap(loadBalancer),
			},
			want: sorted,
		},
		{
			name:   "Traefik UDP services",
			source: models.TraefikAPI,
			paths: map[string]interface{}{
				"/api/http/services": []interface{}{},
				"/api/udp/services":  asMap(loadBalancer),
			},
			want: sorted,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, ok := tt.paths[r.URL.Path]
				if !ok {
					http.NotFound(w, r)
					return
				}
				_ = json.NewEncoder(w).Encode(body)
			}))
			defer server.Close()

			fetcher, err := NewServiceFetcher(models.DataSourceConfig{Type: tt.source, URL: server.URL})
			if err != nil {
				t.Fatalf("NewServiceFetcher: %v", err)
			}
			// Several reads, because one read of a map can happen to come
			// out in order.
			for range 5 {
				got, err := fetcher.FetchServices(context.Background())
				if err != nil {
					t.Fatalf("FetchServices: %v", err)
				}
				if ids := serviceIDs(got); strings.Join(ids, ",") != strings.Join(tt.want, ",") {
					t.Fatalf("services = %v, want %v", ids, tt.want)
				}
			}
		})
	}
}

// TestTraefikServiceFetcher_Layer4Services covers how a TCP or UDP services
// answer becomes services, and what a missing or failing endpoint does.
func TestTraefikServiceFetcher_Layer4Services(t *testing.T) {
	httpService := []interface{}{map[string]interface{}{
		"name": "web@docker", "provider": "docker",
		"loadBalancer": map[string]interface{}{"servers": []interface{}{map[string]interface{}{"url": "http://10.0.0.1"}}},
	}}

	tests := []struct {
		name       string
		tcp        func(w http.ResponseWriter)
		wantIDs    []string
		wantConfig map[string]string
	}{
		{
			name:    "a Traefik without the endpoint has none",
			tcp:     func(w http.ResponseWriter) { w.WriteHeader(http.StatusNotFound) },
			wantIDs: []string{"web@docker"},
		},
		{
			name:    "a failing endpoint leaves the HTTP services",
			tcp:     func(w http.ResponseWriter) { w.WriteHeader(http.StatusBadGateway) },
			wantIDs: []string{"web@docker"},
		},
		{
			name:    "an answer that is not JSON leaves the HTTP services",
			tcp:     func(w http.ResponseWriter) { _, _ = io.WriteString(w, "not json") },
			wantIDs: []string{"web@docker"},
		},
		{
			name: "entries without a name are numbered, internal ones are left out",
			tcp: func(w http.ResponseWriter) {
				_ = json.NewEncoder(w).Encode([]interface{}{
					map[string]interface{}{"provider": "internal", "name": "api@internal"},
					map[string]interface{}{"provider": "file", "weighted": map[string]interface{}{"services": []interface{}{}}},
				})
			},
			wantIDs: []string{"web@docker", "tcp-service-1"},
			wantConfig: map[string]string{
				"tcp-service-1": `{"provider":"file","weighted":{"services":[]}}`,
			},
		},
		{
			name: "a load balancer entry keeps only its load balancer settings",
			tcp: func(w http.ResponseWriter) {
				_ = json.NewEncoder(w).Encode(map[string]interface{}{
					"db@file": map[string]interface{}{"provider": "file", "loadBalancer": map[string]interface{}{"servers": []interface{}{map[string]interface{}{"address": "db:5432"}}}},
				})
			},
			wantIDs: []string{"web@docker", "db@file"},
			wantConfig: map[string]string{
				"db@file": `{"servers":[{"address":"db:5432"}]}`,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/http/services":
					_ = json.NewEncoder(w).Encode(httpService)
				case "/api/tcp/services":
					tt.tcp(w)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()

			got, err := NewTraefikServiceFetcher(models.DataSourceConfig{URL: server.URL}).FetchServices(context.Background())
			if err != nil {
				t.Fatalf("FetchServices: %v", err)
			}
			if ids := serviceIDs(got); strings.Join(ids, ",") != strings.Join(tt.wantIDs, ",") {
				t.Fatalf("services = %v, want %v", ids, tt.wantIDs)
			}
			for _, s := range got.Services {
				want, ok := tt.wantConfig[s.ID]
				if !ok {
					continue
				}
				if s.Config != want {
					t.Errorf("%s config = %s, want %s", s.ID, s.Config, want)
				}
				if s.Type != string(models.LoadBalancerType) {
					t.Errorf("%s type = %s, want loadBalancer", s.ID, s.Type)
				}
			}
		})
	}
}

// TestProcessTraefikServiceKeepsEachSetting checks that every setting a
// Traefik service carries is kept in the stored configuration, for each
// service type.
func TestProcessTraefikServiceKeepsEachSetting(t *testing.T) {
	tests := []struct {
		name     string
		service  string
		wantType string
		wantKeys []string
	}{
		{
			name:     "load balancer",
			service:  `{"name":"lb","loadBalancer":{"servers":[{"url":"http://a"}],"passHostHeader":true,"sticky":{"cookie":{}},"healthCheck":{"path":"/health"}}}`,
			wantType: "loadBalancer",
			wantKeys: []string{"healthCheck", "passHostHeader", "servers", "sticky"},
		},
		{
			name:     "weighted",
			service:  `{"name":"w","weighted":{"services":[{"name":"a","weight":1}],"sticky":{"cookie":{}},"healthCheck":{}}}`,
			wantType: "weighted",
			wantKeys: []string{"healthCheck", "services", "sticky"},
		},
		{
			name:     "mirroring",
			service:  `{"name":"m","mirroring":{"service":"a","mirrors":[{"name":"b","percent":10}],"maxBodySize":1024,"mirrorBody":true,"healthCheck":{}}}`,
			wantType: "mirroring",
			wantKeys: []string{"healthCheck", "maxBodySize", "mirrorBody", "mirrors", "service"},
		},
		{
			name:     "failover",
			service:  `{"name":"f","failover":{"service":"a","fallback":"b","healthCheck":{}}}`,
			wantType: "failover",
			wantKeys: []string{"fallback", "healthCheck", "service"},
		},
		{
			name:     "no settings",
			service:  `{"name":"bare"}`,
			wantType: "loadBalancer",
			wantKeys: []string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var in models.TraefikService
			if err := json.Unmarshal([]byte(tt.service), &in); err != nil {
				t.Fatalf("decoding the service: %v", err)
			}
			got := processTraefikService(in)
			if got == nil {
				t.Fatal("processTraefikService() = nil")
			}
			if got.Type != tt.wantType {
				t.Errorf("type = %q, want %q", got.Type, tt.wantType)
			}
			var config map[string]interface{}
			if err := json.Unmarshal([]byte(got.Config), &config); err != nil {
				t.Fatalf("config %q: %v", got.Config, err)
			}
			keys := make([]string, 0, len(config))
			for key := range config {
				keys = append(keys, key)
			}
			slices.Sort(keys)
			if !slices.Equal(keys, tt.wantKeys) {
				t.Errorf("config keys = %v, want %v", keys, tt.wantKeys)
			}
		})
	}
}

// TestPangolinServiceFetcherReadsEachType checks that Pangolin services of
// each type are stored with that type's settings.
func TestPangolinServiceFetcherReadsEachType(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"http":{"services":{
			"f-svc":{"failover":{"service":"a","fallback":"b"}},
			"m-svc":{"mirroring":{"service":"a","mirrors":[]}},
			"w-svc":{"weighted":{"services":[{"name":"a","weight":1}]}}
		}}}`))
	}))
	defer server.Close()

	got, err := NewPangolinServiceFetcher(models.DataSourceConfig{URL: server.URL}).FetchServices(context.Background())
	if err != nil {
		t.Fatalf("FetchServices() error = %v", err)
	}
	want := map[string]struct{ typ, key string }{
		"f-svc": {"failover", "fallback"},
		"m-svc": {"mirroring", "mirrors"},
		"w-svc": {"weighted", "services"},
	}
	if len(got.Services) != len(want) {
		t.Fatalf("services = %+v, want %d", got.Services, len(want))
	}
	for _, service := range got.Services {
		w := want[service.ID]
		if service.Type != w.typ || !strings.Contains(service.Config, `"`+w.key+`"`) {
			t.Errorf("service %s = %s %s, want %s with %s", service.ID, service.Type, service.Config, w.typ, w.key)
		}
	}
}

// TestServiceFetcherReadFailures checks how each way of failing to read the
// services is reported, from Pangolin and from Traefik.
func TestServiceFetcherReadFailures(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		url     func(t *testing.T, served string) string
		wantErr string
	}{
		{name: "a body past the limit", status: http.StatusOK, body: strings.Repeat(" ", maxUpstreamResponse+1), wantErr: "failed to read response"},
		{name: "a body that is not JSON", status: http.StatusOK, body: `not json`, wantErr: "failed to parse"},
		{name: "an address that is not one", url: func(*testing.T, string) string { return "http://bad host" }, wantErr: "failed to create request"},
		{name: "a source that cannot be reached", url: func(t *testing.T, _ string) string { return unreachableURL(t) }, wantErr: "HTTP request failed"},
	}
	fetchers := []struct {
		name  string
		fetch func(url string) error
	}{
		{"pangolin", func(url string) error {
			_, err := NewPangolinServiceFetcher(models.DataSourceConfig{URL: url}).FetchServices(context.Background())
			return err
		}},
		{"traefik", func(url string) error {
			config := models.DataSourceConfig{URL: url}
			config.BasicAuth.Username = "admin"
			_, err := NewTraefikServiceFetcher(config).FetchServices(context.Background())
			return err
		}},
	}
	for _, fetcher := range fetchers {
		for _, tt := range tests {
			t.Run(fetcher.name+"/"+tt.name, func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(tt.status)
					_, _ = w.Write([]byte(tt.body))
				}))
				defer server.Close()
				url := server.URL
				if tt.url != nil {
					url = tt.url(t, server.URL)
				}
				if err := fetcher.fetch(url); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("FetchServices() error = %v, want one naming %q", err, tt.wantErr)
				}
			})
		}
	}
}
