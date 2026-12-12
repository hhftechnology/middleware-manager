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
)

// staticWithLocal loads one registry plugin and two Traefik loads from its own disk.
const staticWithLocal = "experimental:\n" +
	"  plugins:\n" +
	"    geoblock:\n      moduleName: github.com/PascalMinder/geoblock\n      version: v0.3.3\n" +
	"  localPlugins:\n" +
	"    mtlswhitelist:\n      moduleName: github.com/smerschjohann/mtlswhitelist\n" +
	"    crowdsec:\n      moduleName: github.com/maxlerebourg/crowdsec-bouncer-traefik-plugin\n"

func localPluginHandler(t *testing.T) (*PluginHandler, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "traefik.yml")
	if err := os.WriteFile(path, []byte(staticWithLocal), 0o600); err != nil {
		t.Fatal(err)
	}
	handler := NewPluginHandler(testutil.NewTempDB(t).DB, path, testutil.NewTestConfigManager(t))
	handler.pluginFetcher = nil
	handler.ConfigManager = nil
	return handler, path
}

// TestLocalPluginsAreListedAsInstalledAndLocal checks a plugin Traefik loads
// from experimental.localPlugins is listed as installed, marked local, and
// that the registry plugin is not.
func TestLocalPluginsAreListedAsInstalledAndLocal(t *testing.T) {
	handler, _ := localPluginHandler(t)
	rec := call(t, handler.GetPlugins, http.MethodGet, "/api/plugins", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/plugins = %d: %s", rec.Code, rec.Body)
	}
	var plugins []models.PluginResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &plugins); err != nil {
		t.Fatal(err)
	}
	got := map[string]models.PluginResponse{}
	for _, p := range plugins {
		got[p.Name] = p
	}
	for name, local := range map[string]bool{"geoblock": false, "mtlswhitelist": true, "crowdsec": true} {
		p, ok := got[name]
		if !ok || !p.IsInstalled || p.Local != local {
			t.Errorf("%s = %+v (listed %v), want installed with local %v", name, p, ok, local)
		}
	}
	if strings.Contains(rec.Body.String(), localPluginMarker) {
		t.Errorf("the internal marker reached the answer: %s", rec.Body)
	}
}

// TestLocalPluginsAreNotAddedOrRemovedByTheManager checks an install of a
// module Traefik already loads locally, or under a key a local plugin holds,
// and a removal of a local plugin are refused with 409, and the file is left
// exactly as it was.
func TestLocalPluginsAreNotAddedOrRemovedByTheManager(t *testing.T) {
	tests := []struct {
		name    string
		handler func(h *PluginHandler) http.HandlerFunc
		method  string
		body    string
		want    string
	}{
		{"install a module loaded locally", func(h *PluginHandler) http.HandlerFunc { return h.InstallPlugin }, http.MethodPost,
			`{"moduleName":"github.com/smerschjohann/mtlswhitelist","version":"v0.4.2"}`, "local plugin 'mtlswhitelist'"},
		{"install under a key a local plugin holds", func(h *PluginHandler) http.HandlerFunc { return h.InstallPlugin }, http.MethodPost,
			`{"moduleName":"github.com/other/crowdsec-plugin","version":"v1.0.0"}`, "local plugin 'crowdsec'"},
		{"remove a local plugin", func(h *PluginHandler) http.HandlerFunc { return h.RemovePlugin }, http.MethodDelete,
			`{"moduleName":"github.com/maxlerebourg/crowdsec-bouncer-traefik-plugin"}`, "does not remove local plugins"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler, path := localPluginHandler(t)
			body := wantStatus(t, call(t, tt.handler(handler), tt.method, "/api/plugins", tt.body, nil), http.StatusConflict)
			if msg, _ := body["message"].(string); !strings.Contains(msg, tt.want) {
				t.Errorf("message = %q, want it to contain %q", msg, tt.want)
			}
			if raw, _ := os.ReadFile(path); string(raw) != staticWithLocal {
				t.Errorf("the static configuration changed:\n%s", raw)
			}
		})
	}
}

// TestMTLSCheckSeesALocalPlugin checks the mTLS plugin check finds
// mtlswhitelist when Traefik loads it as a local plugin.
func TestMTLSCheckSeesALocalPlugin(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "traefik.yml")
	if err := os.WriteFile(path, []byte(staticWithLocal), 0o600); err != nil {
		t.Fatal(err)
	}
	handler, _ := newMTLSHandlerIn(t, dir)
	handler.SetTraefikConfigPath(path)
	body := wantStatus(t, call(t, handler.CheckPlugin, http.MethodGet, "/api/mtls/plugin", "", nil), http.StatusOK)
	if body["installed"] != true || body["version"] != "" {
		t.Errorf("got %v, want installed with no version", body)
	}
}
