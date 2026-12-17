package handlers

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/internal/testutil"
	"github.com/hhftechnology/middleware-manager/models"
	"github.com/hhftechnology/middleware-manager/services"
	"gopkg.in/yaml.v3"
)

// newPluginHandlerAt returns a handler pointed at a static configuration
// file in a fresh directory, holding content unless content is empty.
func newPluginHandlerAt(t *testing.T, content string) (*PluginHandler, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "traefik.yml")
	if content != "" {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
	}
	db := testutil.NewTempDB(t)
	return NewPluginHandler(db.DB, path, nil), path
}

// readStaticConfig parses the static configuration file at path.
func readStaticConfig(t *testing.T, path string) map[string]interface{} {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	var config map[string]interface{}
	if err := yaml.Unmarshal(data, &config); err != nil {
		t.Fatalf("the written configuration is not yaml: %v", err)
	}
	return config
}

// pluginEntry returns experimental.plugins.<key> from a parsed configuration.
func pluginEntry(config map[string]interface{}, key string) (map[string]interface{}, bool) {
	experimental, _ := config["experimental"].(map[string]interface{})
	plugins, _ := experimental["plugins"].(map[string]interface{})
	entry, ok := plugins[key].(map[string]interface{})
	return entry, ok
}

func TestPluginHandler_InstallPlugin(t *testing.T) {
	tests := []struct {
		name        string
		existing    string
		body        string
		wantStatus  int
		wantCode    string
		wantKey     string
		wantVersion string
		keepKey     string
		goneKey     string
	}{
		{
			name:        "into a file that does not exist yet",
			body:        `{"moduleName":"github.com/example/geoblock","version":"v0.3.0"}`,
			wantStatus:  http.StatusOK,
			wantKey:     "geoblock",
			wantVersion: "v0.3.0",
		},
		{
			name:       "beside what the file already holds",
			existing:   "entryPoints:\n  web:\n    address: \":80\"\nexperimental:\n  plugins:\n    other:\n      moduleName: example.com/other\n",
			body:       `{"moduleName":"github.com/example/Bouncer-plugin"}`,
			wantStatus: http.StatusOK,
			wantKey:    "bouncer",
			keepKey:    "other",
		},
		{
			name:        "the CrowdSec bouncer under the key the shipped Crowdsec template names",
			body:        `{"moduleName":"github.com/maxlerebourg/crowdsec-bouncer-traefik-plugin","version":"v1.8.4"}`,
			wantStatus:  http.StatusOK,
			wantKey:     "crowdsec",
			wantVersion: "v1.8.4",
			goneKey:     "crowdsec-bouncer-traefik",
		},
		{
			name:        "a module already configured under a key of its own keeps that key",
			existing:    "experimental:\n  plugins:\n    geo:\n      moduleName: github.com/PascalMinder/geoblock\n      version: v0.2.0\n      settings:\n        envs: [A]\n",
			body:        `{"moduleName":"github.com/PascalMinder/geoblock","version":"v0.3.9"}`,
			wantStatus:  http.StatusOK,
			wantKey:     "geo",
			wantVersion: "v0.3.9",
			goneKey:     "geoblock",
		},
		{
			name:        "the supported mTLS build replaces another build under the key the mTLS middlewares name",
			existing:    "entryPoints:\n  web:\n    address: \":80\"\nexperimental:\n  plugins:\n    mtlswhitelist:\n      moduleName: github.com/smerschjohann/mtlswhitelist\n      version: v0.3.0\n    hhf:\n      moduleName: github.com/hhftechnology/mtlswhitelist\n      version: v0.4.0\n",
			body:        `{"moduleName":"github.com/hhftechnology/mtlswhitelist","version":"v0.5.0"}`,
			wantStatus:  http.StatusOK,
			wantKey:     "mtlswhitelist",
			wantVersion: "v0.5.0",
			keepKey:     "hhf",
		},
		{name: "a module name with no last segment", body: `{"moduleName":"github.com/example/"}`, wantStatus: http.StatusBadRequest, wantCode: "invalid_request"},
		{name: "an experimental section that is not a map", existing: "experimental: on\n", body: `{"moduleName":"example.com/x"}`, wantStatus: http.StatusInternalServerError, wantCode: "internal_error"},
		{name: "a plugins section that is not a map", existing: "experimental:\n  plugins: [a]\n", body: `{"moduleName":"example.com/x"}`, wantStatus: http.StatusInternalServerError, wantCode: "internal_error"},
		{name: "a file that is not yaml", existing: "experimental: [\n", body: `{"moduleName":"example.com/x"}`, wantStatus: http.StatusInternalServerError, wantCode: "internal_error"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler, path := newPluginHandlerAt(t, tt.existing)
			rec := call(t, handler.InstallPlugin, http.MethodPost, "/api/plugins/install", tt.body, nil)

			if tt.wantCode != "" {
				wantError(t, rec, tt.wantStatus, tt.wantCode)
				if tt.existing != "" {
					if data, _ := os.ReadFile(path); string(data) != tt.existing {
						t.Errorf("a refused install changed the file to %q", data)
					}
				}
				return
			}

			body := wantStatus(t, rec, tt.wantStatus)
			if body["pluginKey"] != tt.wantKey {
				t.Errorf("pluginKey = %v, want %q", body["pluginKey"], tt.wantKey)
			}
			config := readStaticConfig(t, path)
			entry, ok := pluginEntry(config, tt.wantKey)
			if !ok {
				t.Fatalf("experimental.plugins.%s is missing from %v", tt.wantKey, config)
			}
			if name, _ := entry["moduleName"].(string); name == "" {
				t.Errorf("the entry has no module name: %v", entry)
			}
			version, hasVersion := entry["version"]
			if tt.wantVersion != "" && version != tt.wantVersion {
				t.Errorf("version = %v, want %q", version, tt.wantVersion)
			}
			if tt.wantVersion == "" && hasVersion {
				t.Errorf("a version was written when none was given: %v", version)
			}
			if tt.goneKey != "" {
				if _, ok := pluginEntry(config, tt.goneKey); ok {
					t.Errorf("a second entry %q was added for a module already configured: %v", tt.goneKey, config)
				}
			}
			if tt.wantKey == "mtlswhitelist" && entry["moduleName"] != "github.com/hhftechnology/mtlswhitelist" {
				t.Errorf("the mTLS middlewares' key still loads %v", entry["moduleName"])
			}
			if tt.wantKey == "geo" {
				if settings, _ := entry["settings"].(map[string]interface{}); settings == nil {
					t.Errorf("the settings of the existing entry were lost: %v", entry)
				}
			}
			if tt.keepKey != "" {
				if _, ok := pluginEntry(config, tt.keepKey); !ok {
					t.Errorf("the existing plugin %q was lost", tt.keepKey)
				}
				if _, ok := config["entryPoints"]; !ok {
					t.Error("the rest of the configuration was lost")
				}
			}
		})
	}
}

func TestPluginHandler_InstallPluginWithNoPathConfigured(t *testing.T) {
	handler := NewPluginHandler(testutil.NewTempDB(t).DB, "", nil)
	rec := call(t, handler.InstallPlugin, http.MethodPost, "/api/plugins/install", `{"moduleName":"example.com/x"}`, nil)
	wantError(t, rec, http.StatusInternalServerError, "internal_error")
}

func TestPluginHandler_RemovePlugin(t *testing.T) {
	const twoPlugins = "experimental:\n  plugins:\n    geoblock:\n      moduleName: github.com/example/geoblock\n    other:\n      moduleName: example.com/other\n"
	const onePlugin = "entryPoints: {}\nexperimental:\n  plugins:\n    geoblock:\n      moduleName: github.com/example/geoblock\n"

	tests := []struct {
		name             string
		existing         string
		body             string
		wantStatus       int
		wantCode         string
		wantExperimental bool
		removedKey       string
	}{
		{name: "one of two leaves the other", existing: twoPlugins, body: `{"moduleName":"github.com/example/geoblock"}`, wantStatus: http.StatusOK, wantExperimental: true},
		{name: "the last one takes the empty sections with it", existing: onePlugin, body: `{"moduleName":"github.com/example/geoblock"}`, wantStatus: http.StatusOK},
		{name: "a plugin configured under a key of its own", existing: "experimental:\n  plugins:\n    geo:\n      moduleName: github.com/example/geoblock\n    other:\n      moduleName: example.com/other\n", body: `{"moduleName":"github.com/example/geoblock"}`, wantStatus: http.StatusOK, wantExperimental: true, removedKey: "geo"},
		{name: "a plugin that is not there", existing: onePlugin, body: `{"moduleName":"example.com/absent"}`, wantStatus: http.StatusNotFound, wantCode: "not_found"},
		{name: "a file that is not there", body: `{"moduleName":"github.com/example/geoblock"}`, wantStatus: http.StatusNotFound, wantCode: "not_found"},
		{name: "a file that is not yaml", existing: "experimental: [\n", body: `{"moduleName":"example.com/x"}`, wantStatus: http.StatusInternalServerError, wantCode: "internal_error"},
		{name: "no module name", existing: onePlugin, body: `{}`, wantStatus: http.StatusBadRequest, wantCode: "invalid_request"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler, path := newPluginHandlerAt(t, tt.existing)
			rec := call(t, handler.RemovePlugin, http.MethodDelete, "/api/plugins/remove", tt.body, nil)

			if tt.wantCode != "" {
				wantError(t, rec, tt.wantStatus, tt.wantCode)
				if strings.Contains(rec.Body.String(), filepath.Dir(path)) {
					t.Errorf("the server's own path was sent to the caller: %s", rec.Body.String())
				}
				return
			}

			wantStatus(t, rec, tt.wantStatus)
			config := readStaticConfig(t, path)
			removed := tt.removedKey
			if removed == "" {
				removed = "geoblock"
			}
			if _, ok := pluginEntry(config, removed); ok {
				t.Error("the removed plugin is still configured")
			}
			if _, has := config["experimental"]; has != tt.wantExperimental {
				t.Errorf("experimental present = %v, want %v: %v", has, tt.wantExperimental, config)
			}
		})
	}
}

func TestPluginHandler_RemovePluginWithNoPathConfigured(t *testing.T) {
	handler := NewPluginHandler(testutil.NewTempDB(t).DB, "", nil)
	rec := call(t, handler.RemovePlugin, http.MethodDelete, "/api/plugins/remove", `{"moduleName":"example.com/x"}`, nil)
	wantError(t, rec, http.StatusInternalServerError, "internal_error")
}

func TestPluginHandler_GetTraefikStaticConfigPath(t *testing.T) {
	handler, path := newPluginHandlerAt(t, "")
	body := wantStatus(t, call(t, handler.GetTraefikStaticConfigPath, http.MethodGet, "/api/plugins/configpath", "", nil), http.StatusOK)
	if body["path"] != path {
		t.Errorf("path = %v, want %q", body["path"], path)
	}

	unset := NewPluginHandler(testutil.NewTempDB(t).DB, "", nil)
	body = wantStatus(t, call(t, unset.GetTraefikStaticConfigPath, http.MethodGet, "/api/plugins/configpath", "", nil), http.StatusOK)
	if body["path"] != "" || body["message"] == nil {
		t.Errorf("an unset path answered %v", body)
	}
}

// TestPluginHandler_GetPluginsFromTheLocalFile covers the fallback used when
// no data source can report plugins: the static configuration file is the
// only record, so every plugin in it is listed as configured.
func TestPluginHandler_GetPluginsFromTheLocalFile(t *testing.T) {
	handler, _ := newPluginHandlerAt(t, "experimental:\n  plugins:\n    geoblock:\n      moduleName: github.com/example/geoblock\n      version: v0.3.0\n    bare: {}\n")

	rec := call(t, handler.GetPlugins, http.MethodGet, "/api/plugins", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var plugins []models.PluginResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &plugins); err != nil {
		t.Fatalf("decode: %v", err)
	}
	byName := map[string]models.PluginResponse{}
	for _, p := range plugins {
		byName[p.Name] = p
	}
	if len(byName) != 2 {
		t.Fatalf("got %d plugins, want 2: %+v", len(byName), plugins)
	}
	geoblock := byName["geoblock"]
	if !geoblock.IsInstalled || geoblock.ModuleName != "github.com/example/geoblock" || geoblock.InstalledVersion != "v0.3.0" {
		t.Errorf("geoblock = %+v", geoblock)
	}
	if bare := byName["bare"]; bare.ModuleName != "bare" || !bare.IsInstalled {
		t.Errorf("an entry with no module name should fall back to its key: %+v", bare)
	}
}

func TestGetPluginKey(t *testing.T) {
	tests := []struct{ module, want string }{
		{"github.com/example/geoblock", "geoblock"},
		{"github.com/maxlerebourg/crowdsec-bouncer-traefik-plugin", "crowdsec"},
		{"github.com/maxlerebourg/crowdsec-bouncer-traefik-plugin@v1.8.4", "crowdsec"},
		{"github.com/example/Bouncer-plugin", "bouncer"},
		{"github.com/example/thing.git", "thing"},
		{"github.com/example/thing@v1.2.0", "thing"},
		{"standalone", "standalone"},
		{"github.com/example/", ""},
		{"", ""},
	}
	for _, tt := range tests {
		if got := getPluginKey(tt.module); got != tt.want {
			t.Errorf("getPluginKey(%q) = %q, want %q", tt.module, got, tt.want)
		}
	}
}

// TestRevocationFollowsTheStaticConfigPathInSettings pins that a static
// configuration path saved in Settings is the one the revocation check reads,
// not the one set at start.
func TestRevocationFollowsTheStaticConfigPathInSettings(t *testing.T) {
	plugins, startPath := newPluginHandlerAt(t, "experimental:\n  plugins: {}\n")
	moved := filepath.Join(filepath.Dir(startPath), "moved.yml")
	if err := os.WriteFile(moved, []byte("experimental:\n  plugins:\n    mtlswhitelist:\n      moduleName: "+services.RevocationPluginModule+"\n      version: v0.5.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mtls := NewMTLSHandler(testutil.NewTempDB(t).DB)
	mtls.SetTraefikConfigPath(startPath)
	if mtls.pluginEnforcesRevocation() {
		t.Fatal("the file set at start names no plugin, yet it counts as refusing revoked certificates")
	}
	mtls.StaticConfigPath = plugins.CurrentStaticConfigPath
	wantStatus(t, call(t, plugins.UpdateTraefikStaticConfigPath, http.MethodPut, "/api/plugins/configpath", `{"path":"`+moved+`"}`, nil), http.StatusOK)
	if got := plugins.CurrentStaticConfigPath(); got != moved {
		t.Errorf("CurrentStaticConfigPath() = %q, want %q", got, moved)
	}
	if !mtls.pluginEnforcesRevocation() || !mtls.revocationCapable() {
		t.Error("the path saved in Settings names HHF Technology's build, but the revocation check still reads the file set at start")
	}
}
