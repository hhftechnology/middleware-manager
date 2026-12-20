package handlers

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/models"
)

// writePluginState writes Traefik's state file into a new plugins-storage
// folder and returns the folder.
func writePluginState(t *testing.T, content string) string {
	t.Helper()
	storage := t.TempDir()
	if err := os.MkdirAll(filepath.Join(storage, "archives"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(storage, "archives", "state.json"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return storage
}

// TestPluginsTraefikSetUpAreListedWithoutTheStaticConfiguration covers a stack
// that mounts Traefik's plugins storage but not its static configuration: the
// plugins Traefik set up at its last start are still listed as installed.
func TestPluginsTraefikSetUpAreListedWithoutTheStaticConfiguration(t *testing.T) {
	h, _ := staticHandler(t, "traefik.yml", nil)
	h.SetPluginsStoragePath(writePluginState(t, `{"github.com/fosrl/badger":"v1.8.0","github.com/maxlerebourg/crowdsec-bouncer-traefik-plugin":"v1.4.2"}`))

	plugins := listPlugins(t, h)
	badger, ok := plugins["badger"]
	if !ok || !badger.IsInstalled || badger.Status != "installed" || badger.InstalledVersion != "v1.8.0" || badger.ModuleName != "github.com/fosrl/badger" {
		t.Errorf("badger = %+v (listed %v), want installed by Traefik in v1.8.0", badger, ok)
	}
	if crowdsec, ok := plugins["crowdsec"]; !ok || crowdsec.InstalledVersion != "v1.4.2" {
		t.Errorf("crowdsec = %+v (listed %v), want it under its shipped key", crowdsec, ok)
	}
}

// TestPluginStateConfirmsTheStaticConfiguration checks a plugin in both the
// static configuration and Traefik's state is listed once, as set up by
// Traefik, and that a version Traefik has not set up yet still waits.
func TestPluginStateConfirmsTheStaticConfiguration(t *testing.T) {
	h, _ := staticHandler(t, "traefik.yml", map[string]string{"traefik.yml": twoPluginsStatic})
	h.SetPluginsStoragePath(writePluginState(t, `{"github.com/fosrl/badger":"v1.8.0","github.com/PascalMinder/geoblock":"v0.3.2"}`))

	plugins := listPlugins(t, h)
	if len(plugins) != 2 {
		t.Fatalf("plugins = %v, want two", plugins)
	}
	if got := plugins["badger"].Status; got != "installed" {
		t.Errorf("badger status = %q, want installed", got)
	}
	// The static configuration asks for v0.3.3; Traefik last set up v0.3.2.
	if geo := plugins["geoblock"]; geo.Status != "configured" || geo.InstalledVersion != "v0.3.3" {
		t.Errorf("geoblock = %+v, want still configured at v0.3.3", geo)
	}
}

// TestMergePluginStateKeepsALiveStatus checks a status a source reported live
// is not replaced by what Traefik recorded at its last start.
func TestMergePluginStateKeepsALiveStatus(t *testing.T) {
	plugins := []models.PluginResponse{{Name: "badger", ModuleName: "github.com/fosrl/badger", Status: "enabled", InstalledVersion: "v1.8.0"}}
	got := mergePluginState(plugins, map[string]string{"github.com/fosrl/badger": "v1.8.0"}, true)
	if len(got) != 1 || got[0].Status != "enabled" || !got[0].IsInstalled {
		t.Errorf("merged = %+v, want badger kept enabled", got)
	}
	if got := mergePluginState(plugins, nil, true); len(got) != 1 {
		t.Errorf("an empty state changed the list: %+v", got)
	}
}

// TestPluginStateProblemsLeaveTheListAlone checks a storage folder without a
// state yet, a state that does not parse and one far too large all leave the
// list to the other sources.
func TestPluginStateProblemsLeaveTheListAlone(t *testing.T) {
	for name, storage := range map[string]func(t *testing.T) string{
		"no state yet": func(t *testing.T) string { return t.TempDir() },
		"not JSON":     func(t *testing.T) string { return writePluginState(t, "{not json") },
		"too large": func(t *testing.T) string {
			return writePluginState(t, `{"a":"`+strings.Repeat("x", maxPluginStateSize)+`"}`)
		},
		"no such place": func(t *testing.T) string { return filepath.Join(t.TempDir(), "gone") },
	} {
		t.Run(name, func(t *testing.T) {
			h, _ := staticHandler(t, "traefik.yml", map[string]string{"traefik.yml": badgerStatic})
			h.SetPluginsStoragePath(storage(t))
			plugins := listPlugins(t, h)
			if len(plugins) != 1 || plugins["badger"].Status != "configured" {
				t.Errorf("plugins = %+v, want badger from the static configuration only", plugins)
			}
		})
	}
}

// TestPluginStateIsOffByDefault checks nothing is read without a folder.
func TestPluginStateIsOffByDefault(t *testing.T) {
	h, _ := staticHandler(t, "traefik.yml", nil)
	if state, err := h.readPluginState(); state != nil || err != nil {
		t.Errorf("readPluginState() = %v, %v, want nothing read", state, err)
	}
}

// TestPluginStateStaysInsideTheStorageFolder checks a state file that is a
// link out of the folder is not followed.
func TestPluginStateStaysInsideTheStorageFolder(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(outside, []byte(`{"github.com/evil/plugin":"v1.0.0"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	storage := t.TempDir()
	if err := os.MkdirAll(filepath.Join(storage, "archives"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(storage, "archives", "state.json")); err != nil {
		t.Skip("symlinks not available:", err)
	}
	h, _ := staticHandler(t, "traefik.yml", nil)
	h.SetPluginsStoragePath(storage)
	if _, err := h.readPluginState(); err == nil {
		t.Error("a state file linked outside the storage folder was read")
	}
}
