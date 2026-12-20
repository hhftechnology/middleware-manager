package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// catalogueServer serves body as the catalogue and counts the fetches.
func catalogueServer(t *testing.T, body *atomic.Value, fetches *atomic.Int32) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetches.Add(1)
		b, _ := body.Load().(string)
		if b == "" {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(b))
	}))
	t.Cleanup(server.Close)
	return server
}

const testCatalogue = `[
	{"id":"p-badger","name":"badger","displayName":"Pangolin (Badger)","type":"middleware","import":"github.com/fosrl/badger","latestVersion":"v1.9.0","iconUrl":"https://icons.example/badger.png","stars":182},
	{"id":"p-geo","name":"geoblock","displayName":"GeoBlock","type":"middleware","import":"github.com/PascalMinder/geoblock","latestVersion":"v0.3.3","iconUrl":".assets/icon.png","stars":338},
	{"id":"p-svg","name":"svg","displayName":"Svg","type":"middleware","import":"github.com/acme/svg","latestVersion":"v2.0.0-beta.1","iconUrl":"https://icons.example/logo.svg"},
	{"id":"p-orig","name":"mtls","displayName":"mTLS","type":"middleware","import":"github.com/smerschjohann/mtlswhitelist","latestVersion":"v0.9.0"},
	{"id":"p-local","name":"local","displayName":"Local","type":"middleware","import":"github.com/acme/local","latestVersion":"v9.0.0"}
]`

// TestTheCatalogueIsFetchedOnceAndKeptThroughAnOutage checks the catalogue is
// fetched once for the cards and the update check, and that the
// last one fetched is used when a later fetch fails.
func TestTheCatalogueIsFetchedOnceAndKeptThroughAnOutage(t *testing.T) {
	var body atomic.Value
	body.Store(testCatalogue)
	var fetches atomic.Int32
	h, _ := staticHandler(t, "traefik.yml", map[string]string{"traefik.yml": badgerStatic})
	h.SetCatalogueURL(catalogueServer(t, &body, &fetches).URL)

	for range 3 {
		if rec := call(t, h.GetPluginCatalogue, http.MethodGet, "/api/plugins/catalogue", "", nil); rec.Code != http.StatusOK {
			t.Fatalf("catalogue = %d", rec.Code)
		}
	}
	call(t, h.GetPluginUpdates, http.MethodGet, "/api/plugins/updates", "", nil)
	if fetches.Load() != 1 {
		t.Errorf("the catalogue was fetched %d times, want once", fetches.Load())
	}

	// An expired catalogue with the source down: the last one stands.
	h.catalogueCache.at = h.catalogueCache.at.Add(-2 * catalogueFresh)
	body.Store("")
	rec := call(t, h.GetPluginCatalogue, http.MethodGet, "/api/plugins/catalogue", "", nil)
	if rec.Code != http.StatusOK || fetches.Load() != 2 {
		t.Errorf("catalogue during an outage = %d after %d fetches, want the last one kept", rec.Code, fetches.Load())
	}
}

func updates(t *testing.T, h *PluginHandler) PluginUpdatesResponse {
	t.Helper()
	rec := call(t, h.GetPluginUpdates, http.MethodGet, "/api/plugins/updates", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/plugins/updates = %d: %s", rec.Code, rec.Body)
	}
	var got PluginUpdatesResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

// TestPluginUpdatesListsNewerCatalogueVersions covers the update check: a
// plugin added by hand at v1.8.0 with v1.9.0 in the catalogue is offered, an
// up-to-date one, a local one, a pre-release and the original mtlswhitelist are
// not.
func TestPluginUpdatesListsNewerCatalogueVersions(t *testing.T) {
	var body atomic.Value
	body.Store(testCatalogue)
	var fetches atomic.Int32
	static := "experimental:\n  plugins:\n" +
		"    badger:\n      moduleName: github.com/fosrl/badger\n      version: v1.8.0\n" +
		"    geoblock:\n      moduleName: github.com/PascalMinder/geoblock\n      version: v0.3.3\n" +
		"    svg:\n      moduleName: github.com/acme/svg\n      version: v2.0.0\n" +
		"    mtlswhitelist:\n      moduleName: github.com/smerschjohann/mtlswhitelist\n      version: v0.1.0\n" +
		"  localPlugins:\n    local:\n      moduleName: github.com/acme/local\n"
	h, _ := staticHandler(t, "traefik.yml", map[string]string{"traefik.yml": static})
	h.SetCatalogueURL(catalogueServer(t, &body, &fetches).URL)

	got := updates(t, h)
	if !got.Checked || len(got.Updates) != 1 {
		t.Fatalf("updates = %+v, want only badger", got)
	}
	u := got.Updates[0]
	if u.Name != "badger" || u.ModuleName != "github.com/fosrl/badger" || u.InstalledVersion != "v1.8.0" ||
		u.LatestVersion != "v1.9.0" || u.CatalogueID != "p-badger" || u.DisplayName != "Pangolin (Badger)" {
		t.Errorf("update = %+v", u)
	}
}

// TestPluginUpdatesWithoutACatalogue checks an unreachable catalogue is
// reported as not checked rather than as no updates.
func TestPluginUpdatesWithoutACatalogue(t *testing.T) {
	var body atomic.Value
	var fetches atomic.Int32
	h, _ := staticHandler(t, "traefik.yml", map[string]string{"traefik.yml": badgerStatic})
	h.SetCatalogueURL(catalogueServer(t, &body, &fetches).URL)
	if got := updates(t, h); got.Checked || got.Updates == nil || len(got.Updates) != 0 {
		t.Errorf("updates = %+v, want not checked with an empty list", got)
	}
}

// TestAnUpdateIsInstalledInPlace checks the update the Settings page applies,
// an install of the newer version, changes the version under the plugin's own
// key and leaves the rest of the file.
func TestAnUpdateIsInstalledInPlace(t *testing.T) {
	h, _ := staticHandler(t, "traefik.yml", map[string]string{"traefik.yml": badgerStatic})
	rec := call(t, h.InstallPlugin, http.MethodPost, "/api/plugins/install", `{"moduleName":"github.com/fosrl/badger","version":"v1.9.0"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("update = %d: %s", rec.Code, rec.Body)
	}
	badger := listPlugins(t, h)["badger"]
	if badger.InstalledVersion != "v1.9.0" {
		t.Errorf("badger = %+v, want v1.9.0", badger)
	}
	if plugins := listPlugins(t, h); len(plugins) != 1 {
		t.Errorf("plugins after the update = %v, want badger alone", plugins)
	}
}
