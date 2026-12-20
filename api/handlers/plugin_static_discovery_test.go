package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/internal/testutil"
	"github.com/hhftechnology/middleware-manager/models"
)

// badgerStatic is a static configuration with one plugin added by hand, the
// way Pangolin's installer and the test kit's traefik.yml declare Badger.
const badgerStatic = "api:\n  insecure: true\n  dashboard: true\n\n" +
	"providers:\n  http:\n    endpoint: \"http://pangolin:3001/api/v1/traefik-config\"\n    pollInterval: \"2s\"\n" +
	"  file:\n    filename: \"/fixture/dynamic.yml\"\n\n" +
	"experimental:\n  plugins:\n    badger:\n      moduleName: \"github.com/fosrl/badger\"\n      version: \"v1.8.0\"\n"

// staticHandler is a plugin handler with no data source, configured with the
// file at configured, after writing files (name to content) into its folder.
func staticHandler(t *testing.T, configured string, files map[string]string) (*PluginHandler, string) {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	handler := NewPluginHandler(testutil.NewTempDB(t).DB, filepath.Join(dir, configured), nil)
	handler.pluginFetcher = nil
	return handler, dir
}

func listPlugins(t *testing.T, h *PluginHandler) map[string]models.PluginResponse {
	t.Helper()
	rec := call(t, h.GetPlugins, http.MethodGet, "/api/plugins", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/plugins = %d: %s", rec.Code, rec.Body)
	}
	var plugins []models.PluginResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &plugins); err != nil {
		t.Fatal(err)
	}
	byName := map[string]models.PluginResponse{}
	for _, p := range plugins {
		byName[p.Name] = p
	}
	return byName
}

func staticStatus(t *testing.T, h *PluginHandler) map[string]interface{} {
	t.Helper()
	rec := call(t, h.GetTraefikStaticConfigPath, http.MethodGet, "/api/plugins/configpath", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/plugins/configpath = %d: %s", rec.Code, rec.Body)
	}
	return decodeJSON(t, rec)
}

// TestAPluginAddedByHandIsListed pins the report: a plugin written into the
// static configuration by hand, not through the manager, is listed as
// installed with its version.
func TestAPluginAddedByHandIsListed(t *testing.T) {
	h, _ := staticHandler(t, "traefik.yml", map[string]string{"traefik.yml": badgerStatic})
	badger, ok := listPlugins(t, h)["badger"]
	if !ok || !badger.IsInstalled || badger.ModuleName != "github.com/fosrl/badger" || badger.InstalledVersion != "v1.8.0" {
		t.Fatalf("badger = %+v (listed %v), want installed github.com/fosrl/badger v1.8.0", badger, ok)
	}
	if got := staticStatus(t, h); got["status"] != staticFound || got["effectivePath"] != got["path"] {
		t.Errorf("configpath = %v, want found at the configured path", got)
	}
}

// TestTheStaticConfigurationIsFoundUnderAnotherUsualName covers a stack that
// mounts the file under another name than the manager's default: the file
// beside it is used, for listing and for the status the page shows.
func TestTheStaticConfigurationIsFoundUnderAnotherUsualName(t *testing.T) {
	for _, name := range []string{"traefik.yaml", "traefik_config.yml", "traefik_config.yaml"} {
		t.Run(name, func(t *testing.T) {
			h, dir := staticHandler(t, "traefik.yml", map[string]string{name: badgerStatic})
			if _, ok := listPlugins(t, h)["badger"]; !ok {
				t.Fatalf("badger is not listed from %s", name)
			}
			got := staticStatus(t, h)
			if got["status"] != staticDiscovered || got["effectivePath"] != filepath.Join(dir, name) ||
				got["path"] != filepath.Join(dir, "traefik.yml") {
				t.Errorf("configpath = %v, want %s discovered in place of traefik.yml", got, name)
			}
			// The revocation check keeps to the configured path: a file only
			// found beside it does not vouch for the build Traefik loads
			// until it is confirmed as the path.
			if h.CurrentStaticConfigPath() != filepath.Join(dir, "traefik.yml") {
				t.Errorf("CurrentStaticConfigPath = %q, want the configured file", h.CurrentStaticConfigPath())
			}
		})
	}
}

// TestTheConfiguredFileWinsOverOthersBesideIt checks discovery never replaces
// a configured file that is there.
func TestTheConfiguredFileWinsOverOthersBesideIt(t *testing.T) {
	h, _ := staticHandler(t, "traefik_config.yml", map[string]string{
		"traefik.yml":        "experimental:\n  plugins:\n    other:\n      moduleName: github.com/a/other\n      version: v1.0.0\n",
		"traefik_config.yml": badgerStatic,
	})
	plugins := listPlugins(t, h)
	if _, ok := plugins["badger"]; !ok {
		t.Error("the configured file's plugin is not listed")
	}
	if _, ok := plugins["other"]; ok {
		t.Error("a plugin from another file in the folder is listed")
	}
}

// TestDiscoveryPrefersTraefiksOwnNames pins the order: Traefik's default name
// before Pangolin's.
func TestDiscoveryPrefersTraefiksOwnNames(t *testing.T) {
	h, dir := staticHandler(t, "missing.yml", map[string]string{
		"traefik_config.yml": "experimental: {}\n",
		"traefik.yml":        badgerStatic,
	})
	if got := staticStatus(t, h)["effectivePath"]; got != filepath.Join(dir, "traefik.yml") {
		t.Errorf("effectivePath = %v, want traefik.yml", got)
	}
}

// TestAMissingStaticConfigurationIsReported checks the page can tell an empty
// configuration from one it cannot see: no file in the folder is reported as
// missing rather than as a configuration without plugins.
func TestAMissingStaticConfigurationIsReported(t *testing.T) {
	h, dir := staticHandler(t, "traefik.yml", map[string]string{"notes.yml": badgerStatic})
	if plugins := listPlugins(t, h); len(plugins) != 0 {
		t.Errorf("plugins = %v, want none", plugins)
	}
	got := staticStatus(t, h)
	if got["status"] != staticMissing || got["effectivePath"] != filepath.Join(dir, "traefik.yml") {
		t.Errorf("configpath = %v, want missing at the configured path", got)
	}
}

// TestAMissingFolderIsReportedAsMissing covers a mount that is not there at all.
func TestAMissingFolderIsReportedAsMissing(t *testing.T) {
	h := NewPluginHandler(testutil.NewTempDB(t).DB, filepath.Join(t.TempDir(), "nope", "traefik.yml"), nil)
	h.pluginFetcher = nil
	if got := staticStatus(t, h)["status"]; got != staticMissing {
		t.Errorf("status = %v, want missing", got)
	}
}

// TestAnUnreadableStaticConfigurationIsReported checks a file that does not
// parse is reported as unreadable, without the parse error in the answer.
func TestAnUnreadableStaticConfigurationIsReported(t *testing.T) {
	h, _ := staticHandler(t, "traefik.yml", map[string]string{"traefik.yml": "experimental: [unclosed\n"})
	rec := call(t, h.GetTraefikStaticConfigPath, http.MethodGet, "/api/plugins/configpath", "", nil)
	got := decodeJSON(t, rec)
	if got["status"] != staticUnreadable {
		t.Errorf("status = %v, want unreadable", got["status"])
	}
	if strings.Contains(rec.Body.String(), "unclosed") || strings.Contains(rec.Body.String(), "yaml") {
		t.Errorf("the parse error reached the answer: %s", rec.Body)
	}
}

// TestAnUnsetPathIsReported covers a manager started with no path at all.
func TestAnUnsetPathIsReported(t *testing.T) {
	h := NewPluginHandler(testutil.NewTempDB(t).DB, "", nil)
	h.pluginFetcher = nil
	if got := staticStatus(t, h)["status"]; got != staticUnset {
		t.Errorf("status = %v, want unset", got)
	}
}

// TestDiscoveryIgnoresADirectoryUnderAUsualName checks a folder named like a
// static configuration is not taken for one.
func TestDiscoveryIgnoresADirectoryUnderAUsualName(t *testing.T) {
	h, dir := staticHandler(t, "traefik.yml", nil)
	if err := os.Mkdir(filepath.Join(dir, "traefik.yaml"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := staticStatus(t, h)["status"]; got != staticMissing {
		t.Errorf("status = %v, want missing", got)
	}
}

// TestAFoundFileIsChangedOnlyOnceConfirmed checks a file only found beside
// the configured path is listed but not written to: installing or removing
// waits until it is saved as the path, as Use this file in Settings does, and
// then goes into that file, not into a new one at the old path.
func TestAFoundFileIsChangedOnlyOnceConfirmed(t *testing.T) {
	h, dir := staticHandler(t, "traefik.yml", map[string]string{"traefik_config.yml": badgerStatic})
	found := filepath.Join(dir, "traefik_config.yml")
	if _, ok := listPlugins(t, h)["badger"]; !ok {
		t.Fatal("badger is not listed from the found file")
	}
	install := `{"moduleName":"github.com/PascalMinder/geoblock","version":"v0.3.3"}`
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"install": call(t, h.InstallPlugin, http.MethodPost, "/api/plugins/install", install, nil),
		"remove":  call(t, h.RemovePlugin, http.MethodDelete, "/api/plugins/remove", `{"moduleName":"github.com/fosrl/badger"}`, nil),
	} {
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "Use this file") {
			t.Errorf("%s before confirming = %d: %s, want 409 asking to confirm the file", name, rec.Code, rec.Body)
		}
	}
	if written, _ := os.ReadFile(found); string(written) != badgerStatic {
		t.Errorf("the found file changed before it was confirmed:\n%s", written)
	}
	if _, err := os.Stat(filepath.Join(dir, "traefik.yml")); !os.IsNotExist(err) {
		t.Errorf("a new traefik.yml was created beside the found file (stat: %v)", err)
	}

	// Use this file saves the found file as the path.
	wantStatus(t, call(t, h.UpdateTraefikStaticConfigPath, http.MethodPut, "/api/plugins/configpath", `{"path":"`+found+`"}`, nil), http.StatusOK)
	if got := staticStatus(t, h); got["status"] != staticFound {
		t.Fatalf("status after confirming = %v, want found", got)
	}
	if rec := call(t, h.InstallPlugin, http.MethodPost, "/api/plugins/install", install, nil); rec.Code != http.StatusOK {
		t.Fatalf("install after confirming = %d: %s", rec.Code, rec.Body)
	}
	written, _ := os.ReadFile(found)
	if !strings.Contains(string(written), "github.com/PascalMinder/geoblock") || !strings.Contains(string(written), "github.com/fosrl/badger") {
		t.Fatalf("traefik_config.yml after install:\n%s", written)
	}
	if rec := call(t, h.RemovePlugin, http.MethodDelete, "/api/plugins/remove", `{"moduleName":"github.com/PascalMinder/geoblock"}`, nil); rec.Code != http.StatusOK {
		t.Fatalf("remove after confirming = %d: %s", rec.Code, rec.Body)
	}
	written, _ = os.ReadFile(found)
	if strings.Contains(string(written), "geoblock") || !strings.Contains(string(written), "badger") {
		t.Errorf("traefik_config.yml after removal:\n%s", written)
	}
}

// TestAFirstInstallStillCreatesTheConfiguredFile keeps the old behaviour when
// there is no static configuration anywhere: the configured file is created.
func TestAFirstInstallStillCreatesTheConfiguredFile(t *testing.T) {
	h, dir := staticHandler(t, "traefik.yml", nil)
	rec := call(t, h.InstallPlugin, http.MethodPost, "/api/plugins/install",
		`{"moduleName":"github.com/PascalMinder/geoblock","version":"v0.3.3"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("install = %d: %s", rec.Code, rec.Body)
	}
	if _, err := os.Stat(filepath.Join(dir, "traefik.yml")); err != nil {
		t.Errorf("the configured file was not created: %v", err)
	}
}
