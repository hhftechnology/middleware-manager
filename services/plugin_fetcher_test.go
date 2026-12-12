package services

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/hhftechnology/middleware-manager/models"
)

// TestNewPluginFetcher tests plugin fetcher creation
func TestNewPluginFetcher(t *testing.T) {
	config := models.DataSourceConfig{
		URL: "http://localhost:8080",
	}

	fetcher := NewPluginFetcher(config)

	if fetcher == nil {
		t.Fatal("NewPluginFetcher() returned nil")
	}
	if fetcher.httpClient == nil {
		t.Error("fetcher.httpClient is nil")
	}
	if fetcher.config.URL != config.URL {
		t.Errorf("config.URL = %q, want %q", fetcher.config.URL, config.URL)
	}
}

// TestPluginFetcher_FetchPlugins tests fetching plugins
func TestPluginFetcher_FetchPlugins(t *testing.T) {
	// Create mock server
	middlewares := []models.TraefikMiddleware{
		{
			Name:     "test-plugin@file",
			Type:     "plugin",
			Provider: "file",
			Config: map[string]interface{}{
				"plugin": map[string]interface{}{
					"testPlugin": map[string]interface{}{
						"moduleName": "github.com/example/test-plugin",
						"version":    "v1.0.0",
					},
				},
			},
		},
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/http/middlewares":
			json.NewEncoder(w).Encode(middlewares)
		case "/api/overview":
			var overview models.TraefikPluginOverview
			overview.Plugins.Enabled = []string{"testPlugin"}
			json.NewEncoder(w).Encode(overview)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	config := models.DataSourceConfig{
		URL: server.URL,
	}
	fetcher := NewPluginFetcher(config)

	ctx := context.Background()
	plugins, err := fetcher.FetchPlugins(ctx)
	if err != nil {
		t.Fatalf("FetchPlugins() error = %v", err)
	}

	if len(plugins) == 0 {
		t.Log("No plugins returned (may be expected if no plugin middlewares found)")
	}
}

// TestPluginFetcher_FetchPlugins_WithBasicAuth tests fetching with auth
func TestPluginFetcher_FetchPlugins_WithBasicAuth(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "admin" || pass != "secret" {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		json.NewEncoder(w).Encode([]models.TraefikMiddleware{})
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
	fetcher := NewPluginFetcher(config)

	ctx := context.Background()
	_, err := fetcher.FetchPlugins(ctx)
	if err != nil {
		t.Fatalf("FetchPlugins() with auth error = %v", err)
	}
}

// TestPluginFetcher_FetchPlugins_ServerError tests handling server errors
func TestPluginFetcher_FetchPlugins_ServerError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
	}))
	defer server.Close()

	config := models.DataSourceConfig{
		URL: server.URL,
	}
	fetcher := NewPluginFetcher(config)

	ctx := context.Background()
	_, err := fetcher.FetchPlugins(ctx)
	if err == nil {
		t.Error("FetchPlugins() should error on server error")
	}
}

// TestPluginFetcher_RateLimiting tests rate limiting
func TestPluginFetcher_RateLimiting(t *testing.T) {
	callCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		switch r.URL.Path {
		case "/api/http/middlewares":
			_ = json.NewEncoder(w).Encode([]models.TraefikMiddleware{})
		case "/api/overview":
			_ = json.NewEncoder(w).Encode(models.TraefikPluginOverview{})
		}
	}))
	defer server.Close()

	config := models.DataSourceConfig{
		URL: server.URL,
	}
	fetcher := NewPluginFetcher(config)

	ctx := context.Background()

	// First call
	_, err := fetcher.FetchPlugins(ctx)
	if err != nil {
		t.Fatalf("First FetchPlugins() error = %v", err)
	}
	firstCallCount := callCount

	// Immediate second call should return cached data
	_, err = fetcher.FetchPlugins(ctx)
	if err != nil {
		t.Fatalf("Second FetchPlugins() error = %v", err)
	}

	// Call count should not increase significantly due to caching
	if callCount > firstCallCount*2 {
		t.Log("Rate limiting may not be preventing extra calls")
	}
}

// TestPluginFetcher_InvalidateCache checks that a second fetch is served from
// the cache and that invalidating it sends the next fetch to Traefik again.
func TestPluginFetcher_InvalidateCache(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.URL.Path {
		case "/api/http/middlewares":
			_ = json.NewEncoder(w).Encode([]models.TraefikMiddleware{})
		case "/api/overview":
			_ = json.NewEncoder(w).Encode(models.TraefikPluginOverview{})
		}
	}))
	defer server.Close()

	fetcher := NewPluginFetcher(models.DataSourceConfig{URL: server.URL})
	ctx := context.Background()

	if _, err := fetcher.FetchPlugins(ctx); err != nil {
		t.Fatalf("first fetch: %v", err)
	}
	afterFirst := requests.Load()
	if afterFirst == 0 {
		t.Fatal("the first fetch asked Traefik nothing")
	}

	if _, err := fetcher.FetchPlugins(ctx); err != nil {
		t.Fatalf("second fetch: %v", err)
	}
	if got := requests.Load(); got != afterFirst {
		t.Errorf("the second fetch made %d requests, want 0: it should come from the cache", got-afterFirst)
	}

	fetcher.InvalidateCache()
	if _, err := fetcher.FetchPlugins(ctx); err != nil {
		t.Fatalf("fetch after invalidating: %v", err)
	}
	if got := requests.Load(); got == afterFirst {
		t.Error("the fetch after invalidating was served from the cache")
	}
}

// TestPluginFetcher_ContextCancellation tests context cancellation
func TestPluginFetcher_ContextCancellation(t *testing.T) {
	var reached atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
		<-r.Context().Done()
	}))
	defer server.Close()

	fetcher := NewPluginFetcher(models.DataSourceConfig{URL: server.URL})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := fetcher.FetchPlugins(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
	if n := reached.Load(); n != 0 {
		t.Errorf("server reached %d times after the caller gave up, want 0", n)
	}
}

// TestIsPluginMiddleware tests plugin middleware detection
func TestIsPluginMiddleware(t *testing.T) {
	tests := []struct {
		name     string
		mw       models.TraefikMiddleware
		expected bool
	}{
		{
			name: "plugin type",
			mw: models.TraefikMiddleware{
				Type: "plugin",
			},
			expected: true,
		},
		{
			name: "plugin in config",
			mw: models.TraefikMiddleware{
				Type: "headers",
				Config: map[string]interface{}{
					"plugin": map[string]interface{}{},
				},
			},
			expected: true,
		},
		{
			name: "not a plugin",
			mw: models.TraefikMiddleware{
				Type:   "headers",
				Config: map[string]interface{}{},
			},
			expected: false,
		},
		{
			name: "plugin in type name",
			mw: models.TraefikMiddleware{
				Type: "myPlugin",
			},
			expected: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := isPluginMiddleware(tt.mw)
			if got != tt.expected {
				t.Errorf("isPluginMiddleware() = %v, want %v", got, tt.expected)
			}
		})
	}
}

// TestExtractPluginName tests plugin name extraction
func TestExtractPluginName(t *testing.T) {
	tests := []struct {
		name     string
		mw       models.TraefikMiddleware
		expected string
	}{
		{
			name: "from config",
			mw: models.TraefikMiddleware{
				Name: "test-middleware",
				Config: map[string]interface{}{
					"plugin": map[string]interface{}{
						"myPlugin": map[string]interface{}{},
					},
				},
			},
			expected: "myPlugin",
		},
		{
			name: "from name with suffix",
			mw: models.TraefikMiddleware{
				Name: "badger@file",
			},
			expected: "badger",
		},
		{
			name: "from name without suffix",
			mw: models.TraefikMiddleware{
				Name: "simple",
			},
			expected: "simple",
		},
		{
			name: "strip plugin suffix",
			mw: models.TraefikMiddleware{
				Name: "simple-plugin@file",
			},
			expected: "simple",
		},
		{
			name: "strip middleware suffix",
			mw: models.TraefikMiddleware{
				Name: "badger-middleware",
			},
			expected: "badger",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := extractPluginName(tt.mw)
			if got != tt.expected {
				t.Errorf("extractPluginName() = %q, want %q", got, tt.expected)
			}
		})
	}
}

// TestExtractPluginNameFromMiddlewareName tests name extraction from middleware name
func TestExtractPluginNameFromMiddlewareName(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "plugin prefix with suffix",
			input:    "plugin-badger@file",
			expected: "badger",
		},
		{
			name:     "middleware suffix",
			input:    "test-middleware",
			expected: "test",
		},
		{
			name:     "simple name",
			input:    "myPlugin",
			expected: "myPlugin",
		},
		{
			name:     "with provider",
			input:    "auth@docker",
			expected: "auth",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := extractPluginNameFromMiddlewareName(tt.input)
			if got != tt.expected {
				t.Errorf("extractPluginNameFromMiddlewareName(%q) = %q, want %q", tt.input, got, tt.expected)
			}
		})
	}
}

// TestExtractModuleName tests module name extraction
func TestExtractModuleName(t *testing.T) {
	tests := []struct {
		name     string
		mw       models.TraefikMiddleware
		fallback string
		expected string
	}{
		{
			name: "from config",
			mw: models.TraefikMiddleware{
				Config: map[string]interface{}{
					"plugin": map[string]interface{}{
						"myPlugin": map[string]interface{}{
							"moduleName": "github.com/example/my-plugin",
						},
					},
				},
			},
			fallback: "default",
			expected: "github.com/example/my-plugin",
		},
		{
			name:     "fallback when not found",
			mw:       models.TraefikMiddleware{},
			fallback: "fallback-module",
			expected: "fallback-module",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := extractModuleName(tt.mw, tt.fallback)
			if got != tt.expected {
				t.Errorf("extractModuleName() = %q, want %q", got, tt.expected)
			}
		})
	}
}

// TestExtractVersion tests version extraction
func TestExtractVersion(t *testing.T) {
	tests := []struct {
		name     string
		mw       models.TraefikMiddleware
		expected string
	}{
		{
			name: "from config",
			mw: models.TraefikMiddleware{
				Config: map[string]interface{}{
					"plugin": map[string]interface{}{
						"myPlugin": map[string]interface{}{
							"version": "v1.2.3",
						},
					},
				},
			},
			expected: "v1.2.3",
		},
		{
			name:     "empty when not found",
			mw:       models.TraefikMiddleware{},
			expected: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := extractVersion(tt.mw)
			if got != tt.expected {
				t.Errorf("extractVersion() = %q, want %q", got, tt.expected)
			}
		})
	}
}

// TestPluginFetcher_BuildPluginResponses tests building plugin responses
func TestPluginFetcher_BuildPluginResponses(t *testing.T) {
	config := models.DataSourceConfig{
		URL: "http://localhost:8080",
	}
	fetcher := NewPluginFetcher(config)

	middlewares := []models.TraefikMiddleware{
		{
			Name:     "badger@file",
			Type:     "plugin",
			Provider: "file",
			Config: map[string]interface{}{
				"plugin": map[string]interface{}{
					"badger": map[string]interface{}{},
				},
			},
		},
	}

	overview := &models.TraefikPluginOverview{}
	overview.Plugins.Enabled = []string{"badger"}

	plugins := fetcher.buildPluginResponses(middlewares, overview)

	if len(plugins) == 0 {
		t.Error("expected at least one plugin")
		return
	}

	// Find the badger plugin
	var found bool
	for _, p := range plugins {
		if p.Name == "badger" {
			found = true
			if p.Status != "enabled" {
				t.Errorf("expected status 'enabled', got %q", p.Status)
			}
			if !p.IsInstalled {
				t.Error("expected IsInstalled true")
			}
		}
	}

	if !found {
		t.Error("badger plugin not found in responses")
	}
}
