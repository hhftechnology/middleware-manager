package services

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hhftechnology/middleware-manager/models"
)

// TestNewTraefikFetcher tests fetcher creation
func TestNewTraefikFetcher(t *testing.T) {
	config := models.DataSourceConfig{
		Type:          models.TraefikAPI,
		URL:           "http://localhost:8080",
		SkipTLSVerify: true,
	}

	fetcher := NewTraefikFetcher(config)

	if fetcher == nil {
		t.Fatal("NewTraefikFetcher() returned nil")
	}
	if fetcher.config.URL != config.URL {
		t.Errorf("config.URL = %q, want %q", fetcher.config.URL, config.URL)
	}
	if fetcher.httpClient == nil {
		t.Error("httpClient is nil")
	}
	if fetcher.minInterval != 5*time.Second {
		t.Errorf("minInterval = %v, want %v", fetcher.minInterval, 5*time.Second)
	}
}

// TestTraefikFetcher_FetchResources tests fetching resources from mock Traefik API
func TestTraefikFetcher_FetchResources(t *testing.T) {
	mockRouters := []models.TraefikRouter{
		{
			Name:        "test-router",
			Rule:        "Host(`test.example.com`)",
			Service:     "test-service@docker",
			EntryPoints: []string{"websecure"},
			Status:      "enabled",
		},
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/api/http/routers":
			json.NewEncoder(w).Encode(mockRouters)
		case "/api/http/services":
			json.NewEncoder(w).Encode([]models.TraefikService{})
		case "/api/http/middlewares":
			json.NewEncoder(w).Encode([]models.TraefikMiddleware{})
		case "/api/tcp/routers":
			json.NewEncoder(w).Encode([]interface{}{})
		case "/api/tcp/services":
			json.NewEncoder(w).Encode([]interface{}{})
		case "/api/udp/routers":
			json.NewEncoder(w).Encode([]interface{}{})
		case "/api/udp/services":
			json.NewEncoder(w).Encode([]interface{}{})
		case "/api/version":
			w.Write([]byte(`{"Version":"3.3.0"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	config := models.DataSourceConfig{
		Type: models.TraefikAPI,
		URL:  server.URL,
	}

	fetcher := NewTraefikFetcher(config)
	ctx := context.Background()

	resources, err := fetcher.FetchResources(ctx)
	if err != nil {
		t.Fatalf("FetchResources() error = %v", err)
	}

	if resources == nil {
		t.Fatal("FetchResources() returned nil")
	}

	if len(resources.Resources) != 1 {
		t.Errorf("len(Resources) = %d, want 1", len(resources.Resources))
	}

	if len(resources.Resources) > 0 {
		r := resources.Resources[0]
		if r.Host != "test.example.com" {
			t.Errorf("Resource.Host = %q, want %q", r.Host, "test.example.com")
		}
	}
}

// TestTraefikFetcher_FetchFullData tests fetching full data from Traefik API
func TestTraefikFetcher_FetchFullData(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/api/http/routers":
			json.NewEncoder(w).Encode([]models.TraefikRouter{
				{Name: "router1", Rule: "Host(`example.com`)", Status: "enabled"},
			})
		case "/api/http/services":
			json.NewEncoder(w).Encode([]models.TraefikService{
				{Name: "service1"},
			})
		case "/api/http/middlewares":
			json.NewEncoder(w).Encode([]models.TraefikMiddleware{
				{Name: "mw1", Type: "headers"},
			})
		case "/api/tcp/routers":
			json.NewEncoder(w).Encode([]interface{}{})
		case "/api/tcp/services":
			json.NewEncoder(w).Encode([]interface{}{})
		case "/api/udp/routers":
			json.NewEncoder(w).Encode([]interface{}{})
		case "/api/udp/services":
			json.NewEncoder(w).Encode([]interface{}{})
		default:
			w.Write([]byte("[]"))
		}
	}))
	defer server.Close()

	config := models.DataSourceConfig{
		Type: models.TraefikAPI,
		URL:  server.URL,
	}

	fetcher := NewTraefikFetcher(config)
	ctx := context.Background()

	data, err := fetcher.FetchFullData(ctx)
	if err != nil {
		t.Fatalf("FetchFullData() error = %v", err)
	}

	if data == nil {
		t.Fatal("FetchFullData() returned nil")
	}

	if data.GetHTTPRouterCount() != 1 {
		t.Errorf("HTTPRouterCount = %d, want 1", data.GetHTTPRouterCount())
	}
	if data.GetTotalServiceCount() != 1 {
		t.Errorf("ServiceCount = %d, want 1", data.GetTotalServiceCount())
	}
	if data.GetTotalMiddlewareCount() != 1 {
		t.Errorf("MiddlewareCount = %d, want 1", data.GetTotalMiddlewareCount())
	}
}

// TestTraefikFetcher_GetTraefikMiddlewares tests middleware fetching
func TestTraefikFetcher_GetTraefikMiddlewares(t *testing.T) {
	mockMiddlewares := []models.TraefikMiddleware{
		{
			Name:     "test-headers@docker",
			Type:     "headers",
			Provider: "docker",
			Status:   "enabled",
		},
		{
			Name:     "test-ratelimit@file",
			Type:     "rateLimit",
			Provider: "file",
			Status:   "enabled",
		},
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/api/http/middlewares":
			json.NewEncoder(w).Encode(mockMiddlewares)
		case "/api/http/routers":
			json.NewEncoder(w).Encode([]interface{}{})
		case "/api/http/services":
			json.NewEncoder(w).Encode([]interface{}{})
		case "/api/tcp/routers":
			json.NewEncoder(w).Encode([]interface{}{})
		case "/api/tcp/services":
			json.NewEncoder(w).Encode([]interface{}{})
		case "/api/udp/routers":
			json.NewEncoder(w).Encode([]interface{}{})
		case "/api/udp/services":
			json.NewEncoder(w).Encode([]interface{}{})
		default:
			w.Write([]byte("[]"))
		}
	}))
	defer server.Close()

	config := models.DataSourceConfig{
		Type: models.TraefikAPI,
		URL:  server.URL,
	}

	fetcher := NewTraefikFetcher(config)
	ctx := context.Background()

	middlewares, err := fetcher.GetTraefikMiddlewares(ctx)
	if err != nil {
		t.Fatalf("GetTraefikMiddlewares() error = %v", err)
	}

	if len(middlewares) != 2 {
		t.Errorf("len(middlewares) = %d, want 2", len(middlewares))
	}
}

// TestTraefikFetcher_GetTraefikServices tests service fetching
func TestTraefikFetcher_GetTraefikServices(t *testing.T) {
	mockServices := []models.TraefikService{
		{
			Name:     "backend@docker",
			Provider: "docker",
		},
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/api/http/services":
			json.NewEncoder(w).Encode(mockServices)
		case "/api/http/routers":
			json.NewEncoder(w).Encode([]interface{}{})
		case "/api/http/middlewares":
			json.NewEncoder(w).Encode([]interface{}{})
		case "/api/tcp/routers":
			json.NewEncoder(w).Encode([]interface{}{})
		case "/api/tcp/services":
			json.NewEncoder(w).Encode([]interface{}{})
		case "/api/udp/routers":
			json.NewEncoder(w).Encode([]interface{}{})
		case "/api/udp/services":
			json.NewEncoder(w).Encode([]interface{}{})
		default:
			w.Write([]byte("[]"))
		}
	}))
	defer server.Close()

	config := models.DataSourceConfig{
		Type: models.TraefikAPI,
		URL:  server.URL,
	}

	fetcher := NewTraefikFetcher(config)
	ctx := context.Background()

	services, err := fetcher.GetTraefikServices(ctx)
	if err != nil {
		t.Fatalf("GetTraefikServices() error = %v", err)
	}

	if len(services) != 1 {
		t.Errorf("len(services) = %d, want 1", len(services))
	}
}

// TestTraefikFetcher_RateLimiting tests rate limiting behavior
func TestTraefikFetcher_RateLimiting(t *testing.T) {
	var requestCount atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte("[]"))
	}))
	defer server.Close()

	config := models.DataSourceConfig{
		Type: models.TraefikAPI,
		URL:  server.URL,
	}

	fetcher := NewTraefikFetcher(config)
	ctx := context.Background()

	// First request
	_, _ = fetcher.FetchResources(ctx)
	firstCount := requestCount.Load()

	// Immediate second request should be rate limited
	_, err := fetcher.FetchResources(ctx)
	if err == nil {
		t.Error("Second immediate request should be rate limited")
	}

	// Request count should not have increased
	if requestCount.Load() != firstCount {
		t.Errorf("requestCount changed from %d to %d during rate limiting", firstCount, requestCount.Load())
	}
}

// TestTraefikFetcher_FetchResources_ServerError tests error handling on server errors
func TestTraefikFetcher_FetchResources_ServerError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte("internal server error"))
	}))
	defer server.Close()

	config := models.DataSourceConfig{
		Type: models.TraefikAPI,
		URL:  server.URL,
	}

	fetcher := NewTraefikFetcher(config)
	ctx := context.Background()

	_, err := fetcher.FetchResources(ctx)
	if err == nil {
		t.Error("FetchResources() should return error on server error")
	}
}

// TestTraefikFetcher_FetchResources_InvalidJSON tests error handling on invalid JSON
func TestTraefikFetcher_FetchResources_InvalidJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte("not valid json"))
	}))
	defer server.Close()

	config := models.DataSourceConfig{
		Type: models.TraefikAPI,
		URL:  server.URL,
	}

	fetcher := NewTraefikFetcher(config)
	ctx := context.Background()

	_, err := fetcher.FetchResources(ctx)
	if err == nil {
		t.Error("FetchResources() should return error on invalid JSON")
	}
}

// TestTraefikFetcher_FetchResources_ConnectionRefused tests unreachable server
func TestTraefikFetcher_FetchResources_ConnectionRefused(t *testing.T) {
	config := models.DataSourceConfig{
		Type: models.TraefikAPI,
		URL:  "http://127.0.0.1:1", // Port 1 should refuse connections
	}

	fetcher := NewTraefikFetcher(config)
	ctx := context.Background()

	_, err := fetcher.FetchResources(ctx)
	if err == nil {
		t.Error("FetchResources() should return error when server is unreachable")
	}
}

// blockingTransport answers every request with an empty JSON list once
// release is closed, and counts the requests that reach it.
type blockingTransport struct {
	release  chan struct{}
	requests atomic.Int32
}

func (b *blockingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	b.requests.Add(1)
	select {
	case <-b.release:
	case <-r.Context().Done():
		return nil, r.Context().Err()
	}
	body := "[]"
	if r.URL.Path == "/api/version" || r.URL.Path == "/api/overview" {
		body = "{}"
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    r,
	}, nil
}

// TestTraefikFetcher_ConcurrentCallersShareOneFetch checks that callers who
// arrive while a fetch is in flight wait for it instead of starting their own.
func TestTraefikFetcher_ConcurrentCallersShareOneFetch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transport := &blockingTransport{release: make(chan struct{})}
		fetcher := NewTraefikFetcher(models.DataSourceConfig{Type: models.TraefikAPI, URL: "http://traefik.test"})
		fetcher.httpClient = &http.Client{Transport: transport}

		const callers = 3
		errs := make(chan error, callers)
		for range callers {
			go func() {
				_, err := fetcher.FetchResources(context.Background())
				errs <- err
			}()
		}

		// Every caller is now either inside the one fetch or waiting on it.
		synctest.Wait()
		if got := transport.requests.Load(); got != 11 {
			t.Fatalf("requests while callers wait = %d, want 11 (one fetch)", got)
		}

		close(transport.release)
		for range callers {
			if err := <-errs; err != nil {
				t.Errorf("FetchResources() error = %v", err)
			}
		}
		if got := transport.requests.Load(); got != 11 {
			t.Errorf("total requests = %d, want 11", got)
		}
	})
}

func TestJoinCriticalErrors(t *testing.T) {
	tests := []struct {
		name string
		errs []string
		want string
	}{
		{"one", []string{"version: down"}, "critical endpoints failed: version: down"},
		{"finished out of order", []string{"version: down", "http_routers: down"}, "critical endpoints failed: http_routers: down; version: down"},
		{"already in order", []string{"http_routers: down", "version: down"}, "critical endpoints failed: http_routers: down; version: down"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := joinCriticalErrors(tt.errs).Error(); got != tt.want {
				t.Errorf("joinCriticalErrors() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestTraefikFetcherGettersReadMapAnswers checks every getter returns its own
// part of the full read, and that an answer keyed by name lists its entries
// in name order with each name taken from its key.
func TestTraefikFetcherGettersReadMapAnswers(t *testing.T) {
	keyed := `{"zeta":{},"alpha":{},"mike":{}}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/overview":
			_, _ = w.Write([]byte(`{"providers":["file","docker"]}`))
		case "/api/version":
			_, _ = w.Write([]byte(`{"version":"3.4.1","codename":"chaource"}`))
		default:
			_, _ = w.Write([]byte(keyed))
		}
	}))
	t.Cleanup(server.Close)
	f := NewTraefikFetcher(models.DataSourceConfig{Type: models.TraefikAPI, URL: server.URL})
	ctx := context.Background()
	want := []string{"alpha", "mike", "zeta"}

	names := func(n int, name func(i int) string) []string {
		out := make([]string, 0, n)
		for i := range n {
			out = append(out, name(i))
		}
		return out
	}

	tests := []struct {
		name string
		get  func() ([]string, error)
		want []string
	}{
		{"http routers", func() ([]string, error) {
			l, err := f.GetTraefikRouters(ctx)
			return names(len(l), func(i int) string { return l[i].Name }), err
		}, want},
		{"http services", func() ([]string, error) {
			l, err := f.GetTraefikServices(ctx)
			return names(len(l), func(i int) string { return l[i].Name }), err
		}, want},
		{"http middlewares", func() ([]string, error) {
			l, err := f.GetTraefikMiddlewares(ctx)
			return names(len(l), func(i int) string { return l[i].Name }), err
		}, want},
		{"tcp routers", func() ([]string, error) {
			l, err := f.GetTCPRouters(ctx)
			return names(len(l), func(i int) string { return l[i].Name }), err
		}, want},
		{"tcp services", func() ([]string, error) {
			l, err := f.GetTCPServices(ctx)
			return names(len(l), func(i int) string { return l[i].Name }), err
		}, want},
		{"tcp middlewares", func() ([]string, error) {
			l, err := f.GetTCPMiddlewares(ctx)
			return names(len(l), func(i int) string { return l[i].Name }), err
		}, want},
		{"udp routers", func() ([]string, error) {
			l, err := f.GetUDPRouters(ctx)
			return names(len(l), func(i int) string { return l[i].Name }), err
		}, want},
		{"udp services", func() ([]string, error) {
			l, err := f.GetUDPServices(ctx)
			return names(len(l), func(i int) string { return l[i].Name }), err
		}, want},
		{"entrypoints", func() ([]string, error) {
			l, err := f.GetEntrypoints(ctx)
			return names(len(l), func(i int) string { return l[i].Name }), err
		}, want},
		{"overview", func() ([]string, error) {
			o, err := f.GetOverview(ctx)
			if err != nil {
				return nil, err
			}
			return o.Providers, nil
		}, []string{"file", "docker"}},
		{"version", func() ([]string, error) {
			v, err := f.GetVersion(ctx)
			if err != nil {
				return nil, err
			}
			return []string{v.Version, v.Codename}, nil
		}, []string{"3.4.1", "chaource"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.get()
			if err != nil {
				t.Fatalf("error = %v", err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

// TestTraefikFetcherGettersReportAFailedRead checks every getter passes on the
// error when Traefik cannot be read, rather than an empty answer.
func TestTraefikFetcherGettersReportAFailedRead(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(server.Close)
	f := NewTraefikFetcher(models.DataSourceConfig{Type: models.TraefikAPI, URL: server.URL})
	ctx := context.Background()

	tests := []struct {
		name string
		get  func() error
	}{
		{"http routers", func() error { _, err := f.GetTraefikRouters(ctx); return err }},
		{"http services", func() error { _, err := f.GetTraefikServices(ctx); return err }},
		{"http middlewares", func() error { _, err := f.GetTraefikMiddlewares(ctx); return err }},
		{"tcp routers", func() error { _, err := f.GetTCPRouters(ctx); return err }},
		{"tcp services", func() error { _, err := f.GetTCPServices(ctx); return err }},
		{"tcp middlewares", func() error { _, err := f.GetTCPMiddlewares(ctx); return err }},
		{"udp routers", func() error { _, err := f.GetUDPRouters(ctx); return err }},
		{"udp services", func() error { _, err := f.GetUDPServices(ctx); return err }},
		{"entrypoints", func() error { _, err := f.GetEntrypoints(ctx); return err }},
		{"running routers", func() error { _, err := f.RunningHTTPRouters(ctx); return err }},
		{"overview", func() error { _, err := f.GetOverview(ctx); return err }},
		{"version", func() error { _, err := f.GetVersion(ctx); return err }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.get(); err == nil {
				t.Fatal("error = nil, want the failed read reported")
			}
		})
	}
}

// TestTraefikFetcherSkipsItsOwnRouterCopies covers the copies this service
// serves in standalone mode: Traefik reports them back under the http
// provider, and read as resources they would match the original resource by
// host and move it onto the copy on every sync. A router of the operator's
// own that only looks like a copy is still a resource.
func TestTraefikFetcherSkipsItsOwnRouterCopies(t *testing.T) {
	routers := `[
	 {"name":"whoami@docker","rule":"Host(` + "`app.example.com`" + `)","service":"whoami","provider":"docker","status":"enabled"},
	 {"name":"whoami-auth@http","rule":"Host(` + "`app.example.com`" + `)","service":"whoami@docker","provider":"http","status":"enabled"},
	 {"name":"blog-auth@http","rule":"Host(` + "`blog.example.com`" + `)","service":"blog@http","provider":"http","status":"enabled"}
	]`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/http/routers":
			_, _ = w.Write([]byte(routers))
		default:
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	t.Cleanup(server.Close)
	f := NewTraefikFetcher(models.DataSourceConfig{Type: models.TraefikAPI, URL: server.URL})

	resources, err := f.FetchResources(context.Background())
	if err != nil {
		t.Fatalf("FetchResources() = %v", err)
	}
	got := make([]string, 0, len(resources.Resources))
	for _, r := range resources.Resources {
		got = append(got, r.ID)
	}
	slices.Sort(got)
	if want := []string{"blog-auth@http", "whoami@docker"}; !slices.Equal(got, want) {
		t.Errorf("resources = %v, want %v", got, want)
	}

	running, err := f.RunningHTTPRouters(context.Background())
	if err != nil {
		t.Fatalf("RunningHTTPRouters() = %v", err)
	}
	if len(running) != 3 || running[1]["observability"] != nil || running[0]["name"] != "whoami@docker" {
		t.Errorf("RunningHTTPRouters() = %v, want the three routers as reported", running)
	}
}

// TestRunningHTTPRoutersReadsAMap covers a Traefik API that answers with an
// object keyed by router name: the key becomes the router's name.
func TestRunningHTTPRoutersReadsAMap(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"whoami@docker":{"rule":"Host(` + "`a.example.com`" + `)"}}`))
	}))
	t.Cleanup(server.Close)
	f := NewTraefikFetcher(models.DataSourceConfig{Type: models.TraefikAPI, URL: server.URL + "/"})

	running, err := f.RunningHTTPRouters(context.Background())
	if err != nil {
		t.Fatalf("RunningHTTPRouters() = %v", err)
	}
	if len(running) != 1 || running[0]["name"] != "whoami@docker" {
		t.Errorf("RunningHTTPRouters() = %v, want the router named by its key", running)
	}
}

// TestTraefikResourcesAreTheRoutersWithAHost reads a Traefik router list with
// one router of each kind that is not a resource, and two that are.
func TestTraefikResourcesAreTheRoutersWithAHost(t *testing.T) {
	host := func(h string) string { return "Host(`" + h + "`)" }
	routers, err := json.Marshal([]map[string]interface{}{
		{"name": "app@docker", "rule": host("app.example.com"), "service": "app", "provider": "docker",
			"entryPoints": []string{"websecure"}, "priority": 42,
			"tls": map[string]interface{}{"domains": []map[string]interface{}{{"main": "example.com", "sans": []string{"*.example.com"}}}}},
		{"name": "plain@file", "rule": host("plain.example.com"), "service": "plain", "provider": "file"},
		{"name": "ping@internal", "rule": "PathPrefix(`/ping`)", "provider": "internal"},
		{"name": "web-to-websecure@internal", "rule": "HostRegexp(`^.+$`)", "provider": "internal"},
		{"name": "dashboard@internal", "rule": host("traefik.example.com"), "provider": "file"},
		{"name": "static@file", "rule": "PathPrefix(`/static`)", "provider": "file"},
	})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/http/routers" {
			_, _ = w.Write(routers)
			return
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	t.Cleanup(server.Close)

	got, err := NewTraefikFetcher(models.DataSourceConfig{Type: models.TraefikAPI, URL: server.URL}).FetchResources(context.Background())
	if err != nil {
		t.Fatalf("FetchResources() = %v", err)
	}
	want := map[string]models.Resource{
		"app@docker": {ID: "app@docker", Host: "app.example.com", ServiceID: "app", Status: "active",
			SourceType: string(models.TraefikAPI), Entrypoints: "websecure", RouterPriority: 42, TLSDomains: "example.com,*.example.com"},
		"plain@file": {ID: "plain@file", Host: "plain.example.com", ServiceID: "plain", Status: "active",
			SourceType: string(models.TraefikAPI)},
	}
	if len(got.Resources) != len(want) {
		t.Fatalf("resources = %+v, want %d", got.Resources, len(want))
	}
	for _, r := range got.Resources {
		if !reflect.DeepEqual(r, want[r.ID]) {
			t.Errorf("resource %s =\n%+v\nwant\n%+v", r.ID, r, want[r.ID])
		}
	}
}
