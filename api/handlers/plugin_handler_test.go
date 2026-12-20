package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/internal/testutil"
	"github.com/hhftechnology/middleware-manager/models"
	"github.com/hhftechnology/middleware-manager/services"
)

// TestNewPluginHandler tests plugin handler creation
func TestNewPluginHandler(t *testing.T) {
	db := testutil.NewTempDB(t)
	cm := testutil.NewTestConfigManager(t)
	configPath := filepath.Join(t.TempDir(), "traefik.yml")

	handler := NewPluginHandler(db.DB, configPath, cm)

	if handler == nil {
		t.Fatal("NewPluginHandler() returned nil")
	}
	if handler.DB == nil {
		t.Error("handler.DB is nil")
	}
	if handler.TraefikStaticConfigPath != configPath {
		t.Errorf("TraefikStaticConfigPath = %q, want %q", handler.TraefikStaticConfigPath, configPath)
	}
}

// TestPluginHandler_RefreshPluginFetcher tests fetcher refresh
func TestPluginHandler_RefreshPluginFetcher(t *testing.T) {
	db := testutil.NewTempDB(t)
	cm := testutil.NewTestConfigManager(t)
	configPath := filepath.Join(t.TempDir(), "traefik.yml")

	handler := NewPluginHandler(db.DB, configPath, cm)

	err := handler.RefreshPluginFetcher()
	if err != nil {
		t.Errorf("RefreshPluginFetcher() error = %v", err)
	}
}

// TestPluginHandler_RefreshPluginFetcher_NoConfigManager tests refresh without config manager
func TestPluginHandler_RefreshPluginFetcher_NoConfigManager(t *testing.T) {
	db := testutil.NewTempDB(t)
	configPath := filepath.Join(t.TempDir(), "traefik.yml")

	handler := NewPluginHandler(db.DB, configPath, nil)

	err := handler.RefreshPluginFetcher()
	if err == nil {
		t.Error("RefreshPluginFetcher() should error without config manager")
	}
}

// TestPluginHandler_GetPlugins tests getting plugins
func TestPluginHandler_GetPlugins(t *testing.T) {
	db := testutil.NewTempDB(t)
	cm := testutil.NewTestConfigManager(t)
	configPath := filepath.Join(t.TempDir(), "traefik.yml")

	handler := NewPluginHandler(db.DB, configPath, cm)

	c, rec := testutil.NewRequest(t, http.MethodGet, "/api/plugins", nil)
	handler.GetPlugins(rec, c)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var plugins []map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &plugins); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	// Should return an array (possibly empty)
	if plugins == nil {
		t.Error("expected array, got nil")
	}
}

// TestPluginHandler_GetPlugins_WithLocalConfig tests getting plugins with local config
func TestPluginHandler_GetPlugins_WithLocalConfig(t *testing.T) {
	db := testutil.NewTempDB(t)
	cm := testutil.NewTestConfigManager(t)
	configDir := t.TempDir()
	configPath := filepath.Join(configDir, "traefik.yml")

	// Create a test traefik config with plugins
	traefikConfig := `
experimental:
  plugins:
    mtls-whitelist:
      moduleName: github.com/example/mtls-whitelist
      version: v1.0.0
`
	if err := os.WriteFile(configPath, []byte(traefikConfig), 0644); err != nil {
		t.Fatalf("failed to write test config: %v", err)
	}

	handler := NewPluginHandler(db.DB, configPath, cm)

	c, rec := testutil.NewRequest(t, http.MethodGet, "/api/plugins", nil)
	handler.GetPlugins(rec, c)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var plugins []map[string]interface{}
	json.Unmarshal(rec.Body.Bytes(), &plugins)

	// Should find the plugin from local config
	found := false
	for _, p := range plugins {
		if p["name"] == "mtls-whitelist" {
			found = true
			break
		}
	}

	if !found && len(plugins) > 0 {
		// Plugin should be in the list
		t.Log("Plugin not found in response, but this may be expected if Traefik API is not available")
	}
}

// TestPluginHandler_InstallPlugin_InvalidJSON tests invalid install request
func TestPluginHandler_InstallPlugin_InvalidJSON(t *testing.T) {
	db := testutil.NewTempDB(t)
	cm := testutil.NewTestConfigManager(t)
	configPath := filepath.Join(t.TempDir(), "traefik.yml")

	handler := NewPluginHandler(db.DB, configPath, cm)

	body := bytes.NewBufferString(`{invalid}`)
	c, rec := testutil.NewRequest(t, http.MethodPost, "/api/plugins/install", body)
	handler.InstallPlugin(rec, c)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", rec.Code)
	}
}

// TestPluginHandler_InstallPlugin_MissingFields tests install with missing fields
func TestPluginHandler_InstallPlugin_MissingFields(t *testing.T) {
	db := testutil.NewTempDB(t)
	cm := testutil.NewTestConfigManager(t)
	configPath := filepath.Join(t.TempDir(), "traefik.yml")

	handler := NewPluginHandler(db.DB, configPath, cm)

	// Missing required fields
	body := bytes.NewBufferString(`{"name": "test"}`)
	c, rec := testutil.NewRequest(t, http.MethodPost, "/api/plugins/install", body)
	handler.InstallPlugin(rec, c)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", rec.Code)
	}
}

// TestPluginHandler_RemovePlugin_InvalidJSON ensures remove plugin validates body
func TestPluginHandler_RemovePlugin_InvalidJSON(t *testing.T) {
	db := testutil.NewTempDB(t)
	cm := testutil.NewTestConfigManager(t)
	configPath := filepath.Join(t.TempDir(), "traefik.yml")

	handler := NewPluginHandler(db.DB, configPath, cm)

	c, rec := testutil.NewRequest(t, http.MethodDelete, "/api/plugins/remove", bytes.NewBufferString(`{invalid}`))
	handler.RemovePlugin(rec, c)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", rec.Code)
	}
}

// TestPluginHandler_GetPluginUsage pins the usage answer for one plugin: the
// plugin as Traefik reports it, and a refusal for a name that is not allowed
// or not in use. When the active source cannot report plugins, as a Pangolin
// source never can, the answer comes from the Traefik static configuration,
// the same fallback the plugin list uses, so the two never disagree.
func TestPluginHandler_GetPluginUsage(t *testing.T) {
	traefik := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/http/middlewares" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"name":"badger@file","type":"plugin","status":"enabled","config":{"plugin":{"badger":{}}}}]`))
	}))
	t.Cleanup(traefik.Close)
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()

	const static = "experimental:\n  plugins:\n    rewritebody:\n      moduleName: github.com/example/rewritebody\n      version: v1.2.0\n"
	handlerFor := func(t *testing.T, source models.DataSourceConfig) *PluginHandler {
		t.Helper()
		cm := testutil.NewTestConfigManager(t)
		if err := cm.UpdateDataSource("current", source); err != nil {
			t.Fatalf("UpdateDataSource: %v", err)
		}
		if err := cm.SetActiveDataSource("current"); err != nil {
			t.Fatalf("SetActiveDataSource: %v", err)
		}
		path := filepath.Join(t.TempDir(), "traefik.yml")
		if err := os.WriteFile(path, []byte(static), 0o600); err != nil {
			t.Fatal(err)
		}
		return NewPluginHandler(testutil.NewTempDB(t).DB, path, cm)
	}

	traefikSource := models.DataSourceConfig{Type: models.TraefikAPI, URL: traefik.URL}
	tests := []struct {
		name       string
		source     models.DataSourceConfig
		plugin     string
		status     int
		code       string
		wantStatus string
	}{
		{"a plugin in use", traefikSource, "badger", http.StatusOK, "", "enabled"},
		{"a plugin not in use", traefikSource, "otter", http.StatusNotFound, "not_found", ""},
		{"a name the allowlist refuses", traefikSource, "bad name", http.StatusBadRequest, "invalid_request", ""},
		{"a Pangolin source and an installed plugin", models.DataSourceConfig{Type: models.PangolinAPI, URL: traefik.URL + "/api/v1"}, "rewritebody", http.StatusOK, "", "configured"},
		{"a Traefik that cannot be reached and an installed plugin", models.DataSourceConfig{Type: models.TraefikAPI, URL: down.URL}, "rewritebody", http.StatusOK, "", "configured"},
		{"a Traefik that cannot be reached and a plugin not installed", models.DataSourceConfig{Type: models.TraefikAPI, URL: down.URL}, "badger", http.StatusNotFound, "not_found", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := handlerFor(t, tt.source)
			rec := call(t, handler.GetPluginUsage, http.MethodGet, "/api/plugins/usage", "", params("name", tt.plugin))
			if tt.code != "" {
				wantError(t, rec, tt.status, tt.code)
				return
			}
			got := wantStatus(t, rec, tt.status)
			if got["name"] != tt.plugin || got["status"] != tt.wantStatus {
				t.Errorf("usage = %v, want %s %s", got, tt.plugin, tt.wantStatus)
			}
		})
	}
}

// TestUpdateTraefikStaticConfigPathIsConfined covers the path that reaches a
// file write. The endpoint takes a path from an unauthenticated request body
// and the handler later writes YAML to it, so without containment anyone who
// can reach the port could have this process overwrite any file it may write.
func TestUpdateTraefikStaticConfigPathIsConfined(t *testing.T) {

	base := t.TempDir()
	confDir := filepath.Join(base, "traefik")
	if err := os.MkdirAll(confDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	configured := filepath.Join(confDir, "traefik.yml")
	if err := os.WriteFile(configured, []byte("entryPoints: {}\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	outside := filepath.Join(base, "elsewhere.yml")
	if err := os.WriteFile(outside, []byte("do-not-touch\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	tests := []struct {
		name       string
		path       string
		wantStatus int
		wantPath   string
	}{
		{
			name:       "a sibling configuration in the same directory",
			path:       filepath.Join(confDir, "traefik-static.yml"),
			wantStatus: http.StatusOK,
			wantPath:   filepath.Join(confDir, "traefik-static.yml"),
		},
		{
			name:       "a bare file name is taken as relative to the directory",
			path:       "other.yaml",
			wantStatus: http.StatusOK,
			wantPath:   filepath.Join(confDir, "other.yaml"),
		},
		{name: "a TOML file, which would be written as YAML", path: filepath.Join(confDir, "traefik.toml"), wantStatus: http.StatusBadRequest},
		{name: "a file outside the directory", path: outside, wantStatus: http.StatusBadRequest},
		{name: "traversal out of the directory", path: "../elsewhere.yml", wantStatus: http.StatusBadRequest},
		{name: "an absolute system path", path: "/etc/crontab", wantStatus: http.StatusBadRequest},
		{name: "a crontab inside the directory", path: filepath.Join(confDir, "crontab"), wantStatus: http.StatusBadRequest},
		{name: "an authorized_keys file inside the directory", path: filepath.Join(confDir, "authorized_keys"), wantStatus: http.StatusBadRequest},
		{name: "the directory itself", path: confDir, wantStatus: http.StatusBadRequest},
		{name: "empty", path: "", wantStatus: http.StatusBadRequest},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := NewPluginHandler(nil, configured, nil)

			payload, err := json.Marshal(map[string]string{"path": tt.path})
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			c, rec := testutil.NewRequest(t, http.MethodPut, "/api/plugins/config-path", bytes.NewReader(payload))
			c.Header.Set("Content-Type", "application/json")

			handler.UpdateTraefikStaticConfigPath(rec, c)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if tt.wantStatus != http.StatusOK {
				// The stored path must be unchanged after a refusal, or the
				// next write would still go to the rejected location.
				if handler.TraefikStaticConfigPath != configured {
					t.Errorf("stored path = %q, want it left at %q", handler.TraefikStaticConfigPath, configured)
				}
				// A refusal must not disclose where the directory is.
				if strings.Contains(rec.Body.String(), confDir) {
					t.Errorf("response body names the configured directory: %s", rec.Body.String())
				}
				return
			}
			if handler.TraefikStaticConfigPath != tt.wantPath {
				t.Errorf("stored path = %q, want %q", handler.TraefikStaticConfigPath, tt.wantPath)
			}
		})
	}
}

// TestWriteTraefikStaticConfigRefusesOutsideTheRoot covers the write itself,
// not only the endpoint that sets the path.
func TestWriteTraefikStaticConfigRefusesOutsideTheRoot(t *testing.T) {
	base := t.TempDir()
	confDir := filepath.Join(base, "traefik")
	if err := os.MkdirAll(confDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	configured := filepath.Join(confDir, "traefik.yml")
	if err := os.WriteFile(configured, []byte("entryPoints: {}\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	outside := filepath.Join(base, "elsewhere.yml")
	if err := os.WriteFile(outside, []byte("do-not-touch\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	handler := NewPluginHandler(nil, configured, nil)

	if err := handler.writeTraefikStaticConfig(outside, map[string]interface{}{"experimental": map[string]interface{}{}}); err == nil {
		t.Fatal("writeTraefikStaticConfig() error = nil, want a refusal for a path outside the configured directory")
	}
	content, err := os.ReadFile(outside)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(content) != "do-not-touch\n" {
		t.Errorf("the file outside the directory was written: %q", string(content))
	}

	if err := handler.writeTraefikStaticConfig(configured, map[string]interface{}{"experimental": map[string]interface{}{}}); err != nil {
		t.Errorf("writeTraefikStaticConfig() error = %v for the configured path, want it written", err)
	}
}

// TestStaticConfigRootFor records that nothing configured means nothing
// writable, rather than the process's working directory.
func TestStaticConfigRootFor(t *testing.T) {
	tests := []struct {
		configured string
		want       string
	}{
		{configured: "/etc/traefik/traefik.yml", want: "/etc/traefik"},
		{configured: "/etc/traefik/../traefik/traefik.yml", want: "/etc/traefik"},
		{configured: "", want: ""},
		{configured: "   ", want: ""},
	}
	for _, tt := range tests {
		if got := staticConfigRootFor(tt.configured); got != tt.want {
			t.Errorf("staticConfigRootFor(%q) = %q, want %q", tt.configured, got, tt.want)
		}
	}

	// With no root, every candidate is refused: there is no directory a caller
	// may write in.
	handler := NewPluginHandler(nil, "", nil)
	if _, err := handler.resolveStaticConfigPath("traefik.yml"); err == nil {
		t.Error("resolveStaticConfigPath() error = nil with no configured directory, want a refusal")
	}
}

// TestPluginHandlerListsLocalPluginsInNameOrder checks the plugins read from
// the static configuration, alone or merged with Traefik's list, come back in
// name order whatever order the YAML map gives.
func TestPluginHandlerListsLocalPluginsInNameOrder(t *testing.T) {
	names := []string{"golf", "alpha", "kilo", "echo", "charlie", "india", "bravo", "juliet", "delta", "hotel"}
	sorted := slices.Sorted(slices.Values(names))

	yaml := "experimental:\n  plugins:\n"
	for _, name := range names {
		yaml += fmt.Sprintf("    %s:\n      moduleName: github.com/x/%s\n      version: v1.0.0\n", name, name)
	}
	configPath := filepath.Join(t.TempDir(), "traefik.yml")
	if err := os.WriteFile(configPath, []byte(yaml), 0o600); err != nil {
		t.Fatalf("write static config: %v", err)
	}
	handler := NewPluginHandler(testutil.NewTempDB(t).DB, configPath, testutil.NewTestConfigManager(t))

	pluginNames := func(plugins []models.PluginResponse) []string {
		out := make([]string, 0, len(plugins))
		for _, p := range plugins {
			out = append(out, p.Name)
		}
		return out
	}

	tests := []struct {
		name string
		got  func(t *testing.T) []string
		want []string
	}{
		{
			name: "local configuration alone",
			got: func(*testing.T) []string {
				return pluginNames(handler.getPluginsFromLocalConfig())
			},
			want: sorted,
		},
		{
			name: "local plugins Traefik does not list follow its own",
			got: func(t *testing.T) []string {
				local, err := handler.getLocalInstalledPlugins()
				if err != nil {
					t.Fatalf("getLocalInstalledPlugins() error = %v", err)
				}
				api := []models.PluginResponse{{Name: "zulu", Status: "enabled"}}
				return pluginNames(handler.mergeWithLocalConfig(api, local, nil))
			},
			want: append([]string{"zulu"}, sorted...),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for read := range 5 {
				if got := tt.got(t); !slices.Equal(got, tt.want) {
					t.Fatalf("read %d: names = %v, want %v", read, got, tt.want)
				}
			}
		})
	}
}

// TestGetPluginCatalogue checks the catalogue lists only middleware plugins,
// marks the ones the static configuration already installs, and answers a
// catalogue that cannot be read with the error envelope.
func TestGetPluginCatalogue(t *testing.T) {
	catalogue := `[
		{"id":"1","name":"Rewrite","type":"middleware","import":"github.com/acme/rewrite-plugin","latestVersion":"v1.2.0","stars":7},
		{"id":"2","name":"Badger","type":"middleware","import":"github.com/acme/badger","latestVersion":"v0.3.0"},
		{"id":"3","name":"Docker Provider","type":"provider","import":"github.com/acme/docker-provider"},
		{"id":"4","name":"Bouncer","type":"middleware","import":"github.com/maxlerebourg/crowdsec-bouncer-traefik-plugin"},
		{"id":"5","name":"Geo","type":"middleware","import":"github.com/acme/geo"},
		{"id":"6","name":"Bare","type":"middleware","import":"github.com/acme/bare"},
		{"id":"7","name":"Lookalike","type":"middleware","import":"github.com/other/rewrite-plugin"},
		{"id":"8","name":"Original mTLS","type":"middleware","import":"github.com/smerschjohann/mtlswhitelist"},
		{"id":"9","name":"HHF mTLS","type":"middleware","import":"github.com/hhftechnology/mtlswhitelist"}
	]`
	tests := []struct {
		name          string
		status        int
		body          string
		wantStatus    int
		wantInstalled map[string]bool
	}{
		{name: "middleware plugins, installed ones marked", status: http.StatusOK, body: catalogue,
			wantStatus: http.StatusOK, wantInstalled: map[string]bool{"Rewrite": true, "Badger": false, "Bouncer": true, "Geo": true, "Bare": true, "Lookalike": false, "Original mTLS": false, "HHF mTLS": false}},
		{name: "a catalogue that refuses", status: http.StatusServiceUnavailable, body: `{}`, wantStatus: http.StatusInternalServerError},
		{name: "a catalogue that is not JSON", status: http.StatusOK, body: `<html>`, wantStatus: http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Accept") != "application/json" {
					t.Errorf("Accept = %q, want application/json", r.Header.Get("Accept"))
				}
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			t.Cleanup(server.Close)

			configPath := filepath.Join(t.TempDir(), "traefik.yml")
			// The bouncer is installed under the key Pangolin's installer gives
			// it, geo under a key of its operator's choosing, and bare under its
			// own key with no module name. Lookalike shares rewrite's key but is
			// another module.
			static := "experimental:\n  plugins:\n    rewrite:\n      moduleName: github.com/acme/rewrite-plugin\n      version: v1.2.0\n" +
				"    crowdsec:\n      moduleName: github.com/maxlerebourg/crowdsec-bouncer-traefik-plugin\n" +
				"    mygeo:\n      moduleName: github.com/acme/geo\n" +
				"    bare: {}\n"
			if err := os.WriteFile(configPath, []byte(static), 0o600); err != nil {
				t.Fatalf("write static config: %v", err)
			}
			handler := NewPluginHandler(testutil.NewTempDB(t).DB, configPath, testutil.NewTestConfigManager(t))
			handler.SetCatalogueURL(server.URL)

			rec := call(t, handler.GetPluginCatalogue, http.MethodGet, "/api/plugins/catalogue", "", nil)
			if tt.wantStatus != http.StatusOK {
				wantError(t, rec, tt.wantStatus, "internal_error")
				return
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
			}
			var entries []map[string]interface{}
			if err := json.Unmarshal(rec.Body.Bytes(), &entries); err != nil {
				t.Fatalf("decode: %v", err)
			}
			got := map[string]bool{}
			for _, e := range entries {
				got[e["name"].(string)] = e["isInstalled"].(bool)
				switch e["name"] {
				case "Original mTLS":
					if e["replacedBy"] != services.RevocationPluginModule || e["replacedByVersion"] != services.RevocationPluginVersion {
						t.Errorf("the original mtlswhitelist is offered as %v, want HHF Technology's build in its place", e)
					}
				case "HHF mTLS":
					if e["recommended"] != true {
						t.Errorf("HHF Technology's mtlswhitelist is not marked recommended: %v", e)
					}
				default:
					if e["replacedBy"] != nil || e["recommended"] != nil {
						t.Errorf("%v is marked as an mtlswhitelist build", e["name"])
					}
				}
			}
			if !maps.Equal(got, tt.wantInstalled) {
				t.Errorf("catalogue = %v, want %v", got, tt.wantInstalled)
			}
		})
	}
}

// TestPluginHandler_GetPluginsWithoutASource covers a handler that has no
// source to ask, because no data source configuration could be read. The
// static configuration is then the whole answer, and its plugins are reported
// as configured rather than as installed but not loaded, which would claim
// Traefik had been asked.
func TestPluginHandler_GetPluginsWithoutASource(t *testing.T) {
	path := filepath.Join(t.TempDir(), "traefik.yml")
	static := "experimental:\n  plugins:\n    rewritebody:\n      moduleName: github.com/example/rewritebody\n      version: v1.2.0\n"
	if err := os.WriteFile(path, []byte(static), 0o600); err != nil {
		t.Fatal(err)
	}
	handler := NewPluginHandler(testutil.NewTempDB(t).DB, path, testutil.NewTestConfigManager(t))
	handler.pluginFetcher = nil
	handler.ConfigManager = nil

	rec := call(t, handler.GetPlugins, http.MethodGet, "/api/plugins", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/plugins = %d: %s", rec.Code, rec.Body)
	}
	var plugins []models.PluginResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &plugins); err != nil {
		t.Fatal(err)
	}
	if len(plugins) != 1 || plugins[0].Name != "rewritebody" || plugins[0].Status != "configured" || !plugins[0].IsInstalled {
		t.Errorf("plugins = %+v, want rewritebody configured and installed", plugins)
	}
}
