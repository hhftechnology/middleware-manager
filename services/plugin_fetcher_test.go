package services

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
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

// unreachableURL is the address of a server that has already stopped, so a
// request to it fails to connect.
func unreachableURL(t *testing.T) string {
	t.Helper()
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	return server.URL
}

// TestFetchPluginCatalogue checks what is taken from the plugin catalogue and
// how each way of failing to read it is reported.
func TestFetchPluginCatalogue(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		url     func(t *testing.T, served string) string
		want    []string
		wantErr string
	}{
		{
			name:   "middleware plugins only",
			status: http.StatusOK,
			body:   `[{"name":"badger","type":"middleware"},{"name":"geo","type":"provider"},{"name":"otter","type":"middleware"}]`,
			want:   []string{"badger", "otter"},
		},
		{name: "an empty catalogue", status: http.StatusOK, body: `[]`, want: nil},
		{name: "a refusal", status: http.StatusBadGateway, body: `{}`, wantErr: "status 502"},
		{name: "a body that is not a list", status: http.StatusOK, body: `{"plugins":[]}`, wantErr: "failed to parse plugin data"},
		{name: "a body past the limit", status: http.StatusOK, body: strings.Repeat(" ", maxUpstreamResponse+1), wantErr: "failed to read response"},
		{
			name:    "an address that is not one",
			url:     func(*testing.T, string) string { return "http://bad host/" },
			wantErr: "failed to create request",
		},
		{
			name:    "a catalogue that cannot be reached",
			url:     func(t *testing.T, _ string) string { return unreachableURL(t) },
			wantErr: "failed to fetch plugin catalogue",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var agent atomic.Value
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				agent.Store(r.Header.Get("User-Agent"))
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()
			url := server.URL
			if tt.url != nil {
				url = tt.url(t, server.URL)
			}

			got, err := FetchPluginCatalogue(context.Background(), url)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("FetchPluginCatalogue() error = %v, want one naming %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("FetchPluginCatalogue() error = %v", err)
			}
			var names []string
			for _, p := range got {
				names = append(names, p.Name)
			}
			if !slices.Equal(names, tt.want) {
				t.Errorf("plugins = %v, want %v", names, tt.want)
			}
			if agent.Load() != "MiddlewareManager/1.0" {
				t.Errorf("User-Agent = %v, want MiddlewareManager/1.0", agent.Load())
			}
		})
	}
}

// TestPluginFetcherReadFailures checks how a failed read of the middlewares
// or the overview is reported.
func TestPluginFetcherReadFailures(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		url     func(t *testing.T, served string) string
		wantErr string
	}{
		{name: "a refusal", status: http.StatusServiceUnavailable, body: `{}`, wantErr: "unexpected status code: 503"},
		{name: "a body past the limit", status: http.StatusOK, body: strings.Repeat(" ", maxUpstreamResponse+1), wantErr: "failed to read response"},
		{
			name:    "an address that is not one",
			url:     func(*testing.T, string) string { return "http://bad host" },
			wantErr: "failed to create request",
		},
		{
			name:    "a Traefik that cannot be reached",
			url:     func(t *testing.T, _ string) string { return unreachableURL(t) },
			wantErr: "HTTP request failed",
		},
	}
	reads := []struct {
		name string
		read func(f *PluginFetcher) error
	}{
		{"middlewares", func(f *PluginFetcher) error { _, err := f.fetchMiddlewares(context.Background()); return err }},
		{"overview", func(f *PluginFetcher) error { _, err := f.fetchOverview(context.Background()); return err }},
	}
	for _, read := range reads {
		for _, tt := range tests {
			t.Run(read.name+"/"+tt.name, func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(tt.status)
					_, _ = w.Write([]byte(tt.body))
				}))
				defer server.Close()
				url := server.URL
				if tt.url != nil {
					url = tt.url(t, server.URL)
				}
				err := read.read(NewPluginFetcher(models.DataSourceConfig{URL: url}))
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want one naming %q", err, tt.wantErr)
				}
			})
		}
	}

	t.Run("overview/a body that is not JSON", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`not json`))
		}))
		defer server.Close()
		_, err := NewPluginFetcher(models.DataSourceConfig{URL: server.URL}).fetchOverview(context.Background())
		if err == nil || !strings.Contains(err.Error(), "failed to parse overview") {
			t.Fatalf("fetchOverview() error = %v, want a parse failure", err)
		}
	})
}

// TestPluginFetcherReadsMiddlewaresKeyedByName checks that middlewares served
// as an object keyed by name take their names from the keys, and that the
// overview's credentials are sent with it.
func TestPluginFetcherReadsMiddlewaresKeyedByName(t *testing.T) {
	var overviewAuth atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/http/middlewares":
			_, _ = w.Write([]byte(`{"badger@file":{"type":"plugin","config":{"plugin":{"badger":{}}}}}`))
		case "/api/overview":
			user, pass, ok := r.BasicAuth()
			overviewAuth.Store(ok && user == "admin" && pass == "secret")
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer server.Close()

	config := models.DataSourceConfig{URL: server.URL}
	config.BasicAuth.Username = "admin"
	config.BasicAuth.Password = "secret"
	plugins, err := NewPluginFetcher(config).FetchPlugins(context.Background())
	if err != nil {
		t.Fatalf("FetchPlugins() error = %v", err)
	}
	if len(plugins) != 1 || plugins[0].Name != "badger" || !slices.Equal(plugins[0].UsedBy, []string{"badger@file"}) {
		t.Errorf("plugins = %+v, want badger used by badger@file", plugins)
	}
	if !overviewAuth.Load() {
		t.Error("the overview was read without the credentials")
	}
}

// TestPluginFetcherStatusFromOverview checks the status each plugin is given
// from the overview, whether or not a middleware uses it, and that a plugin
// found only by a middleware's name is listed.
func TestPluginFetcherStatusFromOverview(t *testing.T) {
	middlewares := []models.TraefikMiddleware{
		{Name: "used-off@file", Type: "plugin", Config: map[string]interface{}{"plugin": map[string]interface{}{"usedoff": map[string]interface{}{}}}},
		{Name: "used-broken@file", Type: "plugin", Config: map[string]interface{}{"plugin": map[string]interface{}{"usedbroken": map[string]interface{}{}}}},
		{Name: "plugin-named@file", Type: "headers", Provider: "file"},
		{Name: "plain@file", Type: "headers"},
	}
	overview := &models.TraefikPluginOverview{}
	overview.Plugins.Disabled = []string{"usedoff", "idleoff"}
	overview.Plugins.WithErrors = []string{"usedbroken", "idlebroken"}

	got := map[string]models.PluginResponse{}
	for _, p := range NewPluginFetcher(models.DataSourceConfig{}).buildPluginResponses(middlewares, overview) {
		got[p.Name] = p
	}
	want := map[string]struct {
		status string
		usage  int
	}{
		"usedoff":    {"disabled", 1},
		"idleoff":    {"disabled", 0},
		"usedbroken": {"error", 1},
		"idlebroken": {"error", 0},
		"named":      {"enabled", 1},
	}
	if len(got) != len(want) {
		t.Fatalf("plugins = %v, want %d of them", got, len(want))
	}
	for name, w := range want {
		p, ok := got[name]
		if !ok {
			t.Errorf("plugin %q missing", name)
			continue
		}
		if p.Status != w.status || p.UsageCount != w.usage || !p.IsInstalled {
			t.Errorf("plugin %q = status %q usage %d installed %v, want %q %d true", name, p.Status, p.UsageCount, p.IsInstalled, w.status, w.usage)
		}
	}
}

// traefikPluginMiddlewares is /api/http/middlewares as Traefik 3 answers it
// for a plugin middleware: the settings sit under "plugin", beside the other
// fields, and the type is the plugin's own name, not "plugin".
const traefikPluginMiddlewares = `[
  {"plugin":{"badger":{"apiBaseUrl":"http://pangolin:3001/api/v1"}},"status":"enabled","usedBy":["1-app-router@http"],"name":"badger@http","provider":"http","type":"badger"},
  {"plugin":{"geoblock":{"allowLocalRequests":true}},"status":"enabled","name":"geo@file","provider":"file","type":"geoblock"},
  {"headers":{"customRequestHeaders":{"X-A":"b"}},"status":"enabled","name":"hdr@file","provider":"file","type":"headers"}
]`

// TestPluginFetcherReadsTraefiksPluginMiddlewares pins the shape Traefik's API
// really uses for plugin middlewares, which the fetcher used not to recognise:
// every plugin a middleware uses is listed as loaded, and plain middlewares are
// not taken for plugins.
func TestPluginFetcherReadsTraefiksPluginMiddlewares(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/http/middlewares":
			_, _ = w.Write([]byte(traefikPluginMiddlewares))
		case "/api/overview":
			// Traefik's overview has no plugin section.
			_, _ = w.Write([]byte(`{"http":{},"features":{},"providers":["file","http"]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	plugins, err := NewPluginFetcher(models.DataSourceConfig{Type: models.TraefikAPI, URL: server.URL}).FetchPlugins(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]models.PluginResponse{}
	for _, p := range plugins {
		got[p.Name] = p
	}
	if len(got) != 2 {
		t.Fatalf("plugins = %+v, want badger and geoblock only", plugins)
	}
	for name, usedBy := range map[string]string{"badger": "badger@http", "geoblock": "geo@file"} {
		p := got[name]
		if p.Status != "enabled" || !p.IsInstalled || !slices.Equal(p.UsedBy, []string{usedBy}) {
			t.Errorf("%s = %+v, want enabled, used by %s", name, p, usedBy)
		}
	}
}

// TestTraefikAPIMiddlewareKeepsAConfigItAlreadyHas checks folding the plugin
// settings in never overwrites a config the answer carried itself.
func TestTraefikAPIMiddlewareKeepsAConfigItAlreadyHas(t *testing.T) {
	own := map[string]interface{}{"badger": map[string]interface{}{}}
	mw := traefikAPIMiddleware{
		TraefikMiddleware: models.TraefikMiddleware{Name: "a", Config: map[string]interface{}{"plugin": own}},
		Plugin:            map[string]interface{}{"other": map[string]interface{}{}},
	}.middleware()
	if _, ok := mw.Config["plugin"].(map[string]interface{})["badger"]; !ok {
		t.Errorf("config = %v, want the middleware's own plugin kept", mw.Config)
	}
	plain := traefikAPIMiddleware{TraefikMiddleware: models.TraefikMiddleware{Name: "b"}}.middleware()
	if plain.Config != nil {
		t.Errorf("a middleware without a plugin gained a config: %v", plain.Config)
	}
}

// TestPluginFetcherReadsPangolinsConfiguration covers a Pangolin source: the
// plugins come from the middlewares in the configuration Pangolin serves, as
// Pangolin has no Traefik API to ask. Pangolin cannot say whether Traefik
// loaded a plugin, so it is reported as referenced, not enabled.
func TestPluginFetcherReadsPangolinsConfiguration(t *testing.T) {
	var asked []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		if r.URL.Path != "/api/v1/traefik-config" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"http":{"routers":{},"services":{},"middlewares":{
			"badger":{"plugin":{"badger":{"apiBaseUrl":"http://pangolin:3001/api/v1"}}},
			"redirect-to-https":{"redirectScheme":{"scheme":"https"}}}}}`))
	}))
	defer server.Close()

	fetcher := NewPluginFetcher(models.DataSourceConfig{Type: models.PangolinAPI, URL: server.URL + "/api/v1"})
	if fetcher.ReportsLoaded() {
		t.Error("a Pangolin source claims to report which plugins Traefik loaded")
	}
	plugins, err := fetcher.FetchPlugins(context.Background())
	if err != nil {
		t.Fatalf("FetchPlugins() error = %v (asked %v)", err, asked)
	}
	if len(plugins) != 1 || plugins[0].Name != "badger" || plugins[0].Status != "referenced" ||
		!slices.Equal(plugins[0].UsedBy, []string{"badger"}) {
		t.Errorf("plugins = %+v, want badger referenced by the badger middleware", plugins)
	}
	for _, path := range asked {
		if strings.Contains(path, "/api/http/") {
			t.Errorf("a Traefik API path was asked of Pangolin: %s", path)
		}
	}
}

// TestATraefikSourceReportsLoaded pins the other half of ReportsLoaded.
func TestATraefikSourceReportsLoaded(t *testing.T) {
	if !NewPluginFetcher(models.DataSourceConfig{Type: models.TraefikAPI}).ReportsLoaded() {
		t.Error("a Traefik source does not report which plugins are loaded")
	}
}
