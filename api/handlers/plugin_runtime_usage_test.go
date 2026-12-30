package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/internal/testutil"
	"github.com/hhftechnology/middleware-manager/models"
)

const crowdsecStatic = "experimental:\n  plugins:\n    crowdsec:\n      moduleName: github.com/maxlerebourg/crowdsec-bouncer-traefik-plugin\n      version: v1.4.4\n"

// pangolinAndTraefik is a plugin handler on a Pangolin data source serving
// pangolinBody, with Traefik's API at traefik (nil for none answering).
func pangolinAndTraefik(t *testing.T, pangolinBody string, traefik http.Handler) *PluginHandler {
	t.Helper()
	pangolin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(pangolinBody))
	}))
	t.Cleanup(pangolin.Close)
	if traefik == nil {
		traefik = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) })
	}
	traefikAPI := httptest.NewServer(traefik)
	t.Cleanup(traefikAPI.Close)

	cm := testutil.NewTestConfigManagerAt(t, pangolin.URL+"/api/v1")
	if err := cm.UpdateDataSource("traefik", models.DataSourceConfig{Type: models.TraefikAPI, URL: traefikAPI.URL}); err != nil {
		t.Fatal(err)
	}
	h, _ := staticHandler(t, "traefik.yml", map[string]string{"traefik.yml": crowdsecStatic})
	h.ConfigManager = cm
	return h
}

// runningTraefik answers Traefik's middleware list with these middlewares.
func runningTraefik(middlewares string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/http/middlewares":
			_, _ = w.Write([]byte(middlewares))
		case "/api/overview":
			_, _ = w.Write([]byte(`{"plugins":{"enabled":["crowdsec"]}}`))
		default:
			http.NotFound(w, r)
		}
	})
}

func crowdsecPlugin(t *testing.T, h *PluginHandler) (models.PluginResponse, string) {
	t.Helper()
	rec := call(t, h.GetPlugins, http.MethodGet, "/api/plugins", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/plugins = %d: %s", rec.Code, rec.Body)
	}
	var plugins []models.PluginResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &plugins); err != nil {
		t.Fatalf("decoding the plugin list: %v: %s", err, rec.Body)
	}
	for _, plugin := range plugins {
		if plugin.Name == "crowdsec" {
			return plugin, rec.Body.String()
		}
	}
	t.Fatalf("crowdsec is not listed: %s", rec.Body)
	return models.PluginResponse{}, ""
}

// TestThePluginListCountsTraefiksOwnMiddlewaresInPangolinMode covers a
// CrowdSec middleware Traefik's file provider defines for an entry point:
// Pangolin does not serve it, so its usage comes from Traefik's API.
func TestThePluginListCountsTraefiksOwnMiddlewaresInPangolinMode(t *testing.T) {
	fileOnly := `[{"name":"crowdsec@file","provider":"file","type":"crowdsec","status":"enabled","plugin":{"crowdsec":{"crowdsecLapiKey":"secret-lapi-key"}}}]`
	h := pangolinAndTraefik(t, `{"http":{"middlewares":{}}}`, runningTraefik(fileOnly))
	plugin, body := crowdsecPlugin(t, h)
	if plugin.UsageCount != 1 || len(plugin.UsedBy) != 1 || plugin.UsedBy[0] != "crowdsec@file" {
		t.Errorf("crowdsec usage = %d %v, want crowdsec@file once: %s", plugin.UsageCount, plugin.UsedBy, body)
	}
	if plugin.Status != "enabled" {
		t.Errorf("crowdsec status = %q, want enabled, as Traefik reports it running", plugin.Status)
	}
	if strings.Contains(body, "secret-lapi-key") || strings.Contains(body, `"config"`) {
		t.Errorf("the plugin list carries the middleware's settings: %s", body)
	}
}

// TestThePluginListCountsAPangolinMiddlewareOnce covers a middleware Pangolin
// serves, which Traefik runs as name@http: it is counted once, beside one
// from Traefik's file provider.
func TestThePluginListCountsAPangolinMiddlewareOnce(t *testing.T) {
	both := `[{"name":"crowdsec@file","provider":"file","type":"crowdsec","status":"enabled","plugin":{"crowdsec":{}}},` +
		`{"name":"crowdsec@http","provider":"http","type":"crowdsec","status":"enabled","plugin":{"crowdsec":{}}}]`
	served := `{"http":{"middlewares":{"crowdsec":{"plugin":{"crowdsec":{"crowdsecLapiKey":"secret-lapi-key"}}}}}}`
	h := pangolinAndTraefik(t, served, runningTraefik(both))
	plugin, body := crowdsecPlugin(t, h)
	want := []string{"crowdsec@file", "crowdsec@http"}
	if plugin.UsageCount != 2 || len(plugin.UsedBy) != 2 || plugin.UsedBy[0] != want[0] || plugin.UsedBy[1] != want[1] {
		t.Errorf("crowdsec usage = %d %v, want %v: %s", plugin.UsageCount, plugin.UsedBy, want, body)
	}
	if strings.Contains(body, "secret-lapi-key") {
		t.Errorf("the plugin list carries the middleware's settings: %s", body)
	}
}

// TestThePluginListKeepsPangolinsUsageWhenTraefikIsDown checks a Traefik API
// that does not answer leaves the list as Pangolin reports it.
func TestThePluginListKeepsPangolinsUsageWhenTraefikIsDown(t *testing.T) {
	served := `{"http":{"middlewares":{"crowdsec":{"plugin":{"crowdsec":{}}}}}}`
	h := pangolinAndTraefik(t, served, nil)
	plugin, body := crowdsecPlugin(t, h)
	if plugin.UsageCount != 1 || len(plugin.UsedBy) != 1 || plugin.UsedBy[0] != "crowdsec" {
		t.Errorf("crowdsec usage = %d %v, want Pangolin's crowdsec once: %s", plugin.UsageCount, plugin.UsedBy, body)
	}
}
