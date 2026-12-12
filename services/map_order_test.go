package services

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/hhftechnology/middleware-manager/models"
)

// pangolinConfigWithManyNames is a Pangolin answer whose routers, middlewares
// and services are all keyed by manyNames, so any list built in map order
// would come out shuffled on almost every read.
func pangolinConfigWithManyNames() models.PangolinTraefikConfig {
	var cfg models.PangolinTraefikConfig
	cfg.HTTP.Routers = map[string]models.PangolinRouter{}
	cfg.HTTP.Middlewares = map[string]map[string]interface{}{}
	cfg.HTTP.Services = map[string]models.PangolinService{}
	for _, name := range manyNames {
		cfg.HTTP.Routers[name] = models.PangolinRouter{
			Rule:        "Host(`" + name + ".example.com`)",
			Service:     name,
			EntryPoints: []string{"websecure"},
		}
		cfg.HTTP.Middlewares[name] = map[string]interface{}{"headers": map[string]interface{}{}}
		cfg.HTTP.Services[name] = models.PangolinService{
			LoadBalancer: map[string]interface{}{"servers": []interface{}{map[string]interface{}{"url": "http://10.0.0.1"}}},
		}
	}
	return cfg
}

// TestPangolinFetcherListsInNameOrder checks that every list the Pangolin
// fetcher builds from its configuration maps comes back sorted by name, read
// after read.
func TestPangolinFetcherListsInNameOrder(t *testing.T) {
	sorted := slices.Sorted(slices.Values(manyNames))
	cfg := pangolinConfigWithManyNames()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(cfg)
	}))
	t.Cleanup(server.Close)

	tests := []struct {
		name  string
		names func(ctx context.Context, f *PangolinFetcher) ([]string, error)
	}{
		{
			name: "resources",
			names: func(ctx context.Context, f *PangolinFetcher) ([]string, error) {
				collection, err := f.FetchResources(ctx)
				if err != nil {
					return nil, err
				}
				out := make([]string, 0, len(collection.Resources))
				for _, r := range collection.Resources {
					out = append(out, r.ID)
				}
				return out, nil
			},
		},
		{
			name: "middlewares",
			names: func(ctx context.Context, f *PangolinFetcher) ([]string, error) {
				list, err := f.GetTraefikMiddlewares(ctx)
				out := make([]string, 0, len(list))
				for _, m := range list {
					out = append(out, m.Name)
				}
				return out, err
			},
		},
		{
			name: "services",
			names: func(ctx context.Context, f *PangolinFetcher) ([]string, error) {
				list, err := f.GetTraefikServices(ctx)
				out := make([]string, 0, len(list))
				for _, s := range list {
					out = append(out, s.Name)
				}
				return out, err
			},
		},
		{
			name: "routers",
			names: func(ctx context.Context, f *PangolinFetcher) ([]string, error) {
				list, err := f.GetTraefikRouters(ctx)
				out := make([]string, 0, len(list))
				for _, r := range list {
					out = append(out, r.Name)
				}
				return out, err
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for read := range 5 {
				f := NewPangolinFetcher(models.DataSourceConfig{Type: models.PangolinAPI, URL: server.URL})
				got, err := tt.names(context.Background(), f)
				if err != nil {
					t.Fatalf("read %d: %v", read, err)
				}
				if !slices.Equal(got, sorted) {
					t.Fatalf("read %d: names = %v, want %v", read, got, sorted)
				}
			}
		})
	}
}

// TestPluginFetcherChoosesPluginsInNameOrder checks the plugin list and the
// plugin details read from a middleware do not depend on map order.
func TestPluginFetcherChoosesPluginsInNameOrder(t *testing.T) {
	sorted := slices.Sorted(slices.Values(manyNames))

	// A plugin middleware whose config names several plugins, each with its
	// own module name and version, takes the first by name.
	pluginConfig := map[string]interface{}{}
	for _, name := range manyNames {
		pluginConfig[name] = map[string]interface{}{"moduleName": "github.com/x/" + name, "version": "v-" + name}
	}
	several := models.TraefikMiddleware{Name: "several@file", Type: "plugin", Config: map[string]interface{}{"plugin": pluginConfig}}

	tests := []struct {
		name string
		got  func() []string
		want []string
	}{
		{
			name: "plugins enabled in the overview are listed by name",
			got: func() []string {
				overview := &models.TraefikPluginOverview{}
				overview.Plugins.Enabled = manyNames
				f := NewPluginFetcher(models.DataSourceConfig{})
				out := []string{}
				for _, p := range f.buildPluginResponses(nil, overview) {
					out = append(out, p.Name)
				}
				return out
			},
			want: sorted,
		},
		{
			name: "a middleware naming several plugins gives the first by name",
			got: func() []string {
				return []string{extractPluginName(several), extractModuleName(several, ""), extractVersion(several)}
			},
			want: []string{sorted[0], "github.com/x/" + sorted[0], "v-" + sorted[0]},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for read := range 20 {
				if got := tt.got(); !slices.Equal(got, tt.want) {
					t.Fatalf("read %d: got %v, want %v", read, got, tt.want)
				}
			}
		})
	}
}
