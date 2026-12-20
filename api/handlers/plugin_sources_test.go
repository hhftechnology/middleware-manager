package handlers

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hhftechnology/middleware-manager/models"
	"github.com/hhftechnology/middleware-manager/services"
)

// twoPluginsStatic declares Badger by hand and geoblock, which nothing uses.
const twoPluginsStatic = "experimental:\n  plugins:\n" +
	"    badger:\n      moduleName: github.com/fosrl/badger\n      version: v1.8.0\n" +
	"    geoblock:\n      moduleName: github.com/PascalMinder/geoblock\n      version: v0.3.3\n"

// TestPangolinSourcePluginsMergeWithTheStaticConfiguration covers the stack
// in the report: a Pangolin source whose configuration uses Badger, and a
// static configuration that declares it by hand. Badger is listed once, with
// the static configuration's module and version and Pangolin's usage, and no
// plugin is said to wait for a restart, as Pangolin cannot tell.
func TestPangolinSourcePluginsMergeWithTheStaticConfiguration(t *testing.T) {
	pangolin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/traefik-config" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"http":{"middlewares":{"badger":{"plugin":{"badger":{"apiBaseUrl":"x"}}}}}}`))
	}))
	defer pangolin.Close()

	h, _ := staticHandler(t, "traefik.yml", map[string]string{"traefik.yml": twoPluginsStatic})
	h.pluginFetcher = services.NewPluginFetcher(models.DataSourceConfig{Type: models.PangolinAPI, URL: pangolin.URL + "/api/v1"})

	plugins := listPlugins(t, h)
	if len(plugins) != 2 {
		t.Fatalf("plugins = %v, want badger and geoblock once each", plugins)
	}
	badger := plugins["badger"]
	if badger.ModuleName != "github.com/fosrl/badger" || badger.InstalledVersion != "v1.8.0" || !badger.IsInstalled ||
		badger.UsageCount != 1 || badger.Status != "configured" {
		t.Errorf("badger = %+v, want github.com/fosrl/badger v1.8.0, configured, used once", badger)
	}
	if geo := plugins["geoblock"]; geo.Status != "configured" || !geo.IsInstalled {
		t.Errorf("geoblock = %+v, want installed and configured, not waiting for a restart", geo)
	}
}

// TestPangolinSourceListsAPluginTheStaticConfigurationDoesNotShow covers a
// stack whose static configuration the manager cannot see: the plugin Pangolin
// uses is still listed, as referenced.
func TestPangolinSourceListsAPluginTheStaticConfigurationDoesNotShow(t *testing.T) {
	pangolin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"http":{"middlewares":{"badger":{"plugin":{"badger":{}}}}}}`))
	}))
	defer pangolin.Close()

	h, _ := staticHandler(t, "traefik.yml", nil)
	h.pluginFetcher = services.NewPluginFetcher(models.DataSourceConfig{Type: models.PangolinAPI, URL: pangolin.URL})
	badger, ok := listPlugins(t, h)["badger"]
	if !ok || badger.Status != "referenced" || !badger.IsInstalled {
		t.Errorf("badger = %+v (listed %v), want referenced and installed", badger, ok)
	}
}

// TestTraefikSourcePluginsMergeWithTheStaticConfiguration covers a Traefik
// source, in the shape Traefik's API answers: the used plugin is loaded, with
// the static configuration's module, and the unused one waits for a restart.
func TestTraefikSourcePluginsMergeWithTheStaticConfiguration(t *testing.T) {
	traefik := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/http/middlewares":
			_, _ = w.Write([]byte(`[{"plugin":{"badger":{}},"status":"enabled","name":"badger@http","provider":"http","type":"badger"}]`))
		case "/api/overview":
			_, _ = w.Write([]byte(`{}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer traefik.Close()

	h, _ := staticHandler(t, "traefik.yml", map[string]string{"traefik.yml": twoPluginsStatic})
	h.pluginFetcher = services.NewPluginFetcher(models.DataSourceConfig{Type: models.TraefikAPI, URL: traefik.URL})
	plugins := listPlugins(t, h)
	if badger := plugins["badger"]; badger.Status != "enabled" || badger.ModuleName != "github.com/fosrl/badger" || badger.InstalledVersion != "v1.8.0" {
		t.Errorf("badger = %+v, want enabled github.com/fosrl/badger v1.8.0", badger)
	}
	if geo := plugins["geoblock"]; geo.Status != "not_loaded" {
		t.Errorf("geoblock = %+v, want not_loaded", geo)
	}
}
