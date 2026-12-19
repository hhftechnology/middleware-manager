package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/hhftechnology/middleware-manager/services"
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

const iconCatalogue = `[
	{"id":"p-badger","name":"badger","displayName":"Pangolin (Badger)","type":"middleware","import":"github.com/fosrl/badger","latestVersion":"v1.9.0","iconUrl":"https://icons.example/badger.png","stars":182},
	{"id":"p-geo","name":"geoblock","displayName":"GeoBlock","type":"middleware","import":"github.com/PascalMinder/geoblock","latestVersion":"v0.3.3","iconUrl":".assets/icon.png","stars":338},
	{"id":"p-svg","name":"svg","displayName":"Svg","type":"middleware","import":"github.com/acme/svg","latestVersion":"v2.0.0-beta.1","iconUrl":"https://icons.example/logo.svg"},
	{"id":"p-orig","name":"mtls","displayName":"mTLS","type":"middleware","import":"github.com/smerschjohann/mtlswhitelist","latestVersion":"v0.9.0"},
	{"id":"p-local","name":"local","displayName":"Local","type":"middleware","import":"github.com/acme/local","latestVersion":"v9.0.0"}
]`

// fakeIcons replaces the icon fetch for the test, serving icons by address,
// and counts the fetches.
func fakeIcons(t *testing.T, icons map[string]string) *atomic.Int32 {
	t.Helper()
	var calls atomic.Int32
	original := fetchIcon
	fetchIcon = func(_ context.Context, url string) ([]byte, string, error) {
		calls.Add(1)
		data, ok := icons[url]
		if !ok {
			return nil, "", fmt.Errorf("%w: no such icon", services.ErrIconMissing)
		}
		return []byte(data), services.IconType([]byte(data)), nil
	}
	t.Cleanup(func() { fetchIcon = original })
	return &calls
}

func iconHandler(t *testing.T) (*PluginHandler, *atomic.Int32) {
	t.Helper()
	var body atomic.Value
	body.Store(iconCatalogue)
	var fetches atomic.Int32
	h, _ := staticHandler(t, "traefik.yml", map[string]string{"traefik.yml": badgerStatic})
	h.SetCatalogueURL(catalogueServer(t, &body, &fetches).URL)
	return h, &fetches
}

const pngIcon = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"

// TestPluginIconIsServedFromThisOrigin checks a catalogue icon is fetched,
// served as the image it is with the sandbox policy, and kept, so the page's
// policy of images from its own origin only can still show logos.
func TestPluginIconIsServedFromThisOrigin(t *testing.T) {
	h, _ := iconHandler(t)
	calls := fakeIcons(t, map[string]string{
		"https://icons.example/badger.png": pngIcon,
		"https://icons.example/logo.svg":   `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`,
	})

	rec := call(t, h.GetPluginIcon, http.MethodGet, "/api/plugins/catalogue/p-badger/icon", "", params("id", "p-badger"))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" || rec.Body.String() != pngIcon {
		t.Fatalf("badger icon = %d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); csp != "default-src 'none'; style-src 'unsafe-inline'; sandbox" {
		t.Errorf("icon CSP = %q", csp)
	}
	call(t, h.GetPluginIcon, http.MethodGet, "/api/plugins/catalogue/p-badger/icon", "", params("id", "p-badger"))
	if calls.Load() != 1 {
		t.Errorf("the icon was fetched %d times, want once", calls.Load())
	}

	rec = call(t, h.GetPluginIcon, http.MethodGet, "/api/plugins/catalogue/p-svg/icon", "", params("id", "p-svg"))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/svg+xml" ||
		rec.Header().Get("Content-Security-Policy") == "" {
		t.Errorf("svg icon = %d %q, want a sandboxed SVG", rec.Code, rec.Header().Get("Content-Type"))
	}
}

// TestPluginIconFallsBackToInitials checks every case with no icon to show
// answers 404, so the page draws initials, and that a failed fetch is not
// retried on every card render.
func TestPluginIconFallsBackToInitials(t *testing.T) {
	h, _ := iconHandler(t)
	calls := fakeIcons(t, map[string]string{})
	for _, id := range []string{"p-badger", "p-geo", "p-orig", "not-in-the-catalogue"} {
		rec := call(t, h.GetPluginIcon, http.MethodGet, "/api/plugins/catalogue/"+id+"/icon", "", params("id", id))
		wantError(t, rec, http.StatusNotFound, "not_found")
	}
	call(t, h.GetPluginIcon, http.MethodGet, "/api/plugins/catalogue/p-badger/icon", "", params("id", "p-badger"))
	if calls.Load() != 1 {
		t.Errorf("icons were fetched %d times, want once: only badger has an https icon, and its failure is kept", calls.Load())
	}

	rec := call(t, h.GetPluginIcon, http.MethodGet, "/api/plugins/catalogue/x/icon", "", params("id", "../etc"))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("an unsafe id = %d, want 400", rec.Code)
	}
}

// TestPluginIconWithoutACatalogue checks an unreachable catalogue answers 404.
func TestPluginIconWithoutACatalogue(t *testing.T) {
	var body atomic.Value
	var fetches atomic.Int32
	h, _ := staticHandler(t, "traefik.yml", nil)
	h.SetCatalogueURL(catalogueServer(t, &body, &fetches).URL)
	rec := call(t, h.GetPluginIcon, http.MethodGet, "/api/plugins/catalogue/p-badger/icon", "", params("id", "p-badger"))
	wantError(t, rec, http.StatusNotFound, "not_found")
}

// TestTheIconCacheIsBounded checks the icon cache never grows past its cap.
func TestTheIconCacheIsBounded(t *testing.T) {
	h, _ := staticHandler(t, "traefik.yml", nil)
	for i := range maxCachedIcons + 10 {
		h.storeIcon(string(rune('a'+i%26))+string(rune(i)), cachedIcon{})
	}
	if n := len(h.catalogueCache.icons); n > maxCachedIcons {
		t.Errorf("%d icons cached, want at most %d", n, maxCachedIcons)
	}
}

// TestTheCatalogueIsFetchedOnceAndKeptThroughAnOutage checks the catalogue is
// fetched once for the cards, their icons and the update check, and that the
// last one fetched is used when a later fetch fails.
func TestTheCatalogueIsFetchedOnceAndKeptThroughAnOutage(t *testing.T) {
	var body atomic.Value
	body.Store(iconCatalogue)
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

// TestTheCatalogueSaysWhichPluginsHaveAnIcon checks the hasIcon flag the cards
// read to decide between a logo and initials.
func TestTheCatalogueSaysWhichPluginsHaveAnIcon(t *testing.T) {
	h, _ := iconHandler(t)
	rec := call(t, h.GetPluginCatalogue, http.MethodGet, "/api/plugins/catalogue", "", nil)
	var entries []map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &entries); err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"p-badger": true, "p-geo": false, "p-svg": true, "p-orig": false, "p-local": false}
	for _, e := range entries {
		if e["hasIcon"] != want[e["id"].(string)] {
			t.Errorf("%v hasIcon = %v, want %v", e["id"], e["hasIcon"], want[e["id"].(string)])
		}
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
	body.Store(iconCatalogue)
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
		u.LatestVersion != "v1.9.0" || u.CatalogueID != "p-badger" || u.DisplayName != "Pangolin (Badger)" || !u.HasIcon {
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

// TestPluginUpdatesSayWhenThereIsNoIcon checks an update whose catalogue entry
// has no icon the server can serve says so, so the page draws initials
// instead of asking for a logo that answers 404.
func TestPluginUpdatesSayWhenThereIsNoIcon(t *testing.T) {
	var body atomic.Value
	body.Store(iconCatalogue)
	var fetches atomic.Int32
	static := "experimental:\n  plugins:\n    geoblock:\n      moduleName: github.com/PascalMinder/geoblock\n      version: v0.3.1\n"
	h, _ := staticHandler(t, "traefik.yml", map[string]string{"traefik.yml": static})
	h.SetCatalogueURL(catalogueServer(t, &body, &fetches).URL)
	got := updates(t, h)
	if len(got.Updates) != 1 || got.Updates[0].HasIcon {
		t.Errorf("updates = %+v, want geoblock without an icon", got)
	}
}
