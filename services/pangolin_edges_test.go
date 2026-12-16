package services

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hhftechnology/middleware-manager/models"
)

func TestPangolinResourcesSkipRoutersThatAreNotResources(t *testing.T) {
	var config models.PangolinTraefikConfig
	config.HTTP.Routers = map[string]models.PangolinRouter{
		"app-router":          {Rule: "Host(`app.example.com`)", Service: "app", EntryPoints: []string{"websecure", "web"}},
		"ranked-router":       {Rule: "Host(`ranked.example.com`)", Priority: 250},
		"path-only-router":    {Rule: "PathPrefix(`/static`)"},
		"api-router":          {Rule: "Host(`pangolin.example.com`) && PathPrefix(`/api/v1`)"},
		"next-router":         {Rule: "Host(`pangolin.example.com`)"},
		"ws-router":           {Rule: "Host(`pangolin.example.com`)"},
		"app-router-redirect": {Rule: "Host(`app.example.com`)"},
	}

	got := NewPangolinFetcher(models.DataSourceConfig{}).convertConfigToResources(&config)

	want := map[string]models.Resource{
		"app-router": {ID: "app-router", Host: "app.example.com", ServiceID: "app", Status: "active",
			SourceType: string(models.PangolinAPI), Entrypoints: "websecure,web", RouterPriority: 100},
		"ranked-router": {ID: "ranked-router", Host: "ranked.example.com", Status: "active",
			SourceType: string(models.PangolinAPI), RouterPriority: 250},
	}
	if len(got.Resources) != len(want) {
		t.Fatalf("resources = %+v, want only %v", got.Resources, want)
	}
	for _, r := range got.Resources {
		if r != want[r.ID] {
			t.Errorf("resource %s = %+v, want %+v", r.ID, r, want[r.ID])
		}
	}
}

func TestPangolinFetchFailsWithoutAUsableResponse(t *testing.T) {
	closed := httptest.NewServer(http.NotFoundHandler())
	closedURL := closed.URL
	closed.Close()

	huge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat(" ", maxUpstreamResponse+1)))
	}))
	defer huge.Close()

	tests := []struct {
		name    string
		url     string
		wantErr string
	}{
		{"address that is not a URL", "http://bad host", "failed to create request"},
		{"nothing listening", closedURL, "HTTP request failed"},
		{"response over the size limit", huge.URL, "failed to read response"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fetcher := NewPangolinFetcher(models.DataSourceConfig{Type: models.PangolinAPI, URL: tt.url})
			_, err := fetcher.FetchResources(context.Background())
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("FetchResources() error = %v, want it to mention %q", err, tt.wantErr)
			}
			if fetcher.cached() != nil {
				t.Error("a failed fetch left a configuration in the cache")
			}
		})
	}
}

func TestPangolinListsReportAFailedFetch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer server.Close()

	lists := map[string]func(*PangolinFetcher) error{
		"middlewares": func(f *PangolinFetcher) error { _, err := f.GetTraefikMiddlewares(context.Background()); return err },
		"services":    func(f *PangolinFetcher) error { _, err := f.GetTraefikServices(context.Background()); return err },
		"routers":     func(f *PangolinFetcher) error { _, err := f.GetTraefikRouters(context.Background()); return err },
	}
	for name, list := range lists {
		t.Run(name, func(t *testing.T) {
			fetcher := NewPangolinFetcher(models.DataSourceConfig{Type: models.PangolinAPI, URL: server.URL})
			if err := list(fetcher); err == nil || !strings.Contains(err.Error(), "502") {
				t.Fatalf("error = %v, want the upstream status", err)
			}
		})
	}
}

func TestPangolinListsReadTheCachedConfigOnce(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(`{"http":{"routers":{"r":{"rule":"Host(` + "`a.example.com`" + `)"}}}}`))
	}))
	defer server.Close()

	fetcher := NewPangolinFetcher(models.DataSourceConfig{Type: models.PangolinAPI, URL: server.URL})
	// No rate limit, so only the lists' own use of the cache keeps them from
	// reading the upstream again.
	fetcher.minInterval = 0
	for range 3 {
		routers, err := fetcher.GetTraefikRouters(context.Background())
		if err != nil || len(routers) != 1 {
			t.Fatalf("GetTraefikRouters() = %v, %v", routers, err)
		}
		if _, err := fetcher.GetTraefikMiddlewares(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if got := hits.Load(); got != 1 {
		t.Errorf("upstream read %d times, want once", got)
	}
}

func TestServiceConversionsDropWhatTheyCannotRead(t *testing.T) {
	unencodable := map[string]interface{}{"servers": make(chan int)}
	wrongShape := map[string]interface{}{"servers": "not a list", "services": 7, "service": []int{1}}
	conversions := map[string]func(interface{}) bool{
		"loadBalancer": func(v interface{}) bool { return convertToLoadBalancer(v) == nil },
		"weighted":     func(v interface{}) bool { return convertToWeighted(v) == nil },
		"mirroring":    func(v interface{}) bool { return convertToMirroring(v) == nil },
		"failover":     func(v interface{}) bool { return convertToFailover(v) == nil },
	}
	inputs := map[string]interface{}{"nothing": nil, "unencodable": unencodable, "wrong shape": wrongShape}
	for name, isNil := range conversions {
		for input, value := range inputs {
			t.Run(name+"/"+input, func(t *testing.T) {
				if !isNil(value) {
					t.Errorf("%s(%s) kept a value", name, input)
				}
			})
		}
		t.Run(name+"/readable", func(t *testing.T) {
			if isNil(map[string]interface{}{}) {
				t.Errorf("%s dropped an empty but readable value", name)
			}
		})
	}
}
