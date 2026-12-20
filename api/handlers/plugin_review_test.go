package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hhftechnology/middleware-manager/models"
	"github.com/hhftechnology/middleware-manager/services"
)

// TestAFailedCatalogueRefreshIsNotRetriedOnEveryRequest checks an expired
// catalogue whose refresh fails is served stale, marked so, without another
// fetch per request until the retry interval passes.
func TestAFailedCatalogueRefreshIsNotRetriedOnEveryRequest(t *testing.T) {
	var body atomic.Value
	body.Store(iconCatalogue)
	var fetches atomic.Int32
	h, _ := staticHandler(t, "traefik.yml", map[string]string{"traefik.yml": badgerStatic})
	h.SetCatalogueURL(catalogueServer(t, &body, &fetches).URL)
	if _, _, err := h.catalogue(context.Background()); err != nil {
		t.Fatal(err)
	}

	h.catalogueCache.at = h.catalogueCache.at.Add(-2 * catalogueFresh)
	body.Store("")
	for range 3 {
		plugins, stale, err := h.catalogue(context.Background())
		if err != nil || !stale || len(plugins) == 0 {
			t.Fatalf("catalogue() = %d plugins, stale %v, %v; want the last one, stale", len(plugins), stale, err)
		}
	}
	if fetches.Load() != 2 {
		t.Errorf("the catalogue was fetched %d times, want one refresh after the first fetch", fetches.Load())
	}
	if got := updates(t, h); !got.Stale || !got.Checked {
		t.Errorf("updates = %+v, want checked against a stale catalogue", got)
	}

	// Once the retry interval passes, the refresh is tried again.
	h.catalogueCache.retryAt = time.Now().Add(-time.Second)
	body.Store(iconCatalogue)
	if _, stale, err := h.catalogue(context.Background()); err != nil || stale || fetches.Load() != 3 {
		t.Errorf("after the retry interval: stale %v, %v, %d fetches; want a fresh fetch", stale, err, fetches.Load())
	}
}

// TestAFailedFirstCatalogueFetchIsNotRetriedOnEveryRequest covers an outage
// with no catalogue to fall back on.
func TestAFailedFirstCatalogueFetchIsNotRetriedOnEveryRequest(t *testing.T) {
	var body atomic.Value
	var fetches atomic.Int32
	h, _ := staticHandler(t, "traefik.yml", nil)
	h.SetCatalogueURL(catalogueServer(t, &body, &fetches).URL)
	for range 3 {
		if _, _, err := h.catalogue(context.Background()); err == nil {
			t.Fatal("catalogue() succeeded against a failing catalogue")
		}
	}
	if fetches.Load() != 1 {
		t.Errorf("the catalogue was fetched %d times, want once", fetches.Load())
	}
}

// TestACatalogueWaitEndsWithTheRequest checks a request that stops waiting on
// a slow refresh gets the last catalogue at once.
func TestACatalogueWaitEndsWithTheRequest(t *testing.T) {
	release := make(chan struct{})
	var slow atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if slow.Load() {
			<-release
		}
		_, _ = w.Write([]byte(iconCatalogue))
	}))
	defer server.Close()
	defer close(release)

	h, _ := staticHandler(t, "traefik.yml", nil)
	h.SetCatalogueURL(server.URL)
	if _, _, err := h.catalogue(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.catalogueCache.at = h.catalogueCache.at.Add(-2 * catalogueFresh)
	slow.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	plugins, stale, err := h.catalogue(ctx)
	if err != nil || !stale || len(plugins) == 0 {
		t.Errorf("catalogue() = %d plugins, stale %v, %v; want the last catalogue", len(plugins), stale, err)
	}
}

// TestACancelledIconFetchIsNotRemembered checks an icon fetch cut short by
// the request is tried again on the next one, and that a failure that may
// pass is remembered only briefly.
func TestACancelledIconFetchIsNotRemembered(t *testing.T) {
	h, _ := iconHandler(t)
	var calls atomic.Int32
	var mode atomic.Value
	mode.Store("cancel")
	original := fetchIcon
	fetchIcon = func(ctx context.Context, _ string) ([]byte, string, error) {
		calls.Add(1)
		switch mode.Load() {
		case "cancel":
			return nil, "", context.Canceled
		case "transient":
			return nil, "", errors.New("the icon answered with status 503")
		}
		return []byte(pngIcon), "image/png", nil
	}
	t.Cleanup(func() { fetchIcon = original })

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/plugins/catalogue/p-badger/icon", nil)
	req.SetPathValue("id", "p-badger")
	// The catalogue is read first, so it is in place before the request ends.
	if _, _, err := h.catalogue(context.Background()); err != nil {
		t.Fatal(err)
	}
	cancel()
	h.GetPluginIcon(httptest.NewRecorder(), req)
	if _, cached := h.catalogueCache.icons["p-badger"]; cached {
		t.Fatal("a cancelled fetch was remembered")
	}

	mode.Store("transient")
	call(t, h.GetPluginIcon, http.MethodGet, "/api/plugins/catalogue/p-badger/icon", "", params("id", "p-badger"))
	if icon := h.catalogueCache.icons["p-badger"]; icon.ttl != iconRetry {
		t.Errorf("a failure that may pass is kept for %v, want %v", icon.ttl, iconRetry)
	}

	mode.Store("ok")
	icon := h.catalogueCache.icons["p-badger"]
	icon.at = time.Now().Add(-iconRetry - time.Second)
	h.catalogueCache.icons["p-badger"] = icon
	rec := call(t, h.GetPluginIcon, http.MethodGet, "/api/plugins/catalogue/p-badger/icon", "", params("id", "p-badger"))
	if rec.Code != http.StatusOK || h.catalogueCache.icons["p-badger"].ttl != iconFresh {
		t.Errorf("icon after the retry = %d, want the icon, kept for %v", rec.Code, iconFresh)
	}
}

// TestACachedIconFollowsTheCatalogue checks an icon kept for one address is
// not served once the catalogue names another, and that the browser is sent
// 304 for an icon it already has.
func TestACachedIconFollowsTheCatalogue(t *testing.T) {
	h, _ := iconHandler(t)
	fakeIcons(t, map[string]string{
		"https://icons.example/badger.png": pngIcon,
		"https://icons.example/new.png":    pngIcon + "new",
	})
	rec := call(t, h.GetPluginIcon, http.MethodGet, "/x", "", params("id", "p-badger"))
	etag := rec.Header().Get("ETag")
	if rec.Code != http.StatusOK || etag == "" || rec.Header().Get("Cache-Control") != "private, no-cache" {
		t.Fatalf("icon = %d etag %q cache %q", rec.Code, etag, rec.Header().Get("Cache-Control"))
	}

	again := httptest.NewRequest(http.MethodGet, "/x", nil)
	again.SetPathValue("id", "p-badger")
	again.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	h.GetPluginIcon(rec304, again)
	if rec304.Code != http.StatusNotModified {
		t.Errorf("icon with its ETag = %d, want 304", rec304.Code)
	}
	if csp := rec304.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox") {
		t.Errorf("304 policy = %q, want the icon's sandbox: the browser takes it over the cached one", csp)
	}

	h.catalogueCache.plugins[0].IconURL = "https://icons.example/new.png"
	rec = call(t, h.GetPluginIcon, http.MethodGet, "/x", "", params("id", "p-badger"))
	if rec.Body.String() != pngIcon+"new" {
		t.Errorf("icon after the catalogue changed = %q, want the new icon", rec.Body)
	}
}

// TestTheFetchersSharedListIsNotChanged checks the merge works on a copy of
// the fetcher's cached list, which every request is handed.
func TestTheFetchersSharedListIsNotChanged(t *testing.T) {
	pangolin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"http":{"middlewares":{"badger":{"plugin":{"badger":{}}}}}}`))
	}))
	defer pangolin.Close()
	h, _ := staticHandler(t, "traefik.yml", map[string]string{"traefik.yml": badgerStatic})
	h.pluginFetcher = services.NewPluginFetcher(models.DataSourceConfig{Type: models.PangolinAPI, URL: pangolin.URL})

	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.knownPlugins(context.Background())
		}()
	}
	wg.Wait()
	cached, err := h.pluginFetcher.FetchPlugins(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(cached) != 1 || cached[0].ModuleName != "badger" || cached[0].InstalledVersion != "" {
		t.Errorf("the fetcher's list = %+v, want it as Pangolin reported it", cached)
	}
}

// TestMergeWritesThroughAGrowingList pins the merge writing to the list it
// returns even when appending a plugin moves the list.
func TestMergeWritesThroughAGrowingList(t *testing.T) {
	h, _ := staticHandler(t, "traefik.yml", nil)
	// A slice with no spare room, so the first append moves it.
	api := []models.PluginResponse{{Name: "zeta", Status: "enabled"}}
	api = api[:1:1]
	local := map[string]map[string]interface{}{
		"alpha": {"moduleName": "github.com/a/alpha", "version": "v1.0.0"},
		"zeta":  {"moduleName": "github.com/a/zeta", "version": "v2.0.0"},
	}
	merged := h.mergeWithLocalConfig(api, local, nil)
	for _, p := range merged {
		if p.Name == "zeta" && (p.InstalledVersion != "v2.0.0" || p.ModuleName != "github.com/a/zeta") {
			t.Errorf("zeta = %+v, want the static configuration's module and version", p)
		}
	}
}

// TestPluginStateMatchesAPluginKnownOnlyByItsKey checks a plugin a middleware
// names by key alone is matched to Traefik's state, not listed twice.
func TestPluginStateMatchesAPluginKnownOnlyByItsKey(t *testing.T) {
	plugins := []models.PluginResponse{{Name: "badger", ModuleName: "badger", Status: "referenced", UsageCount: 2, IsInstalled: true}}
	got := mergePluginState(plugins, map[string]string{"github.com/fosrl/badger": "v1.8.0"}, true)
	if len(got) != 1 || got[0].ModuleName != "github.com/fosrl/badger" || got[0].InstalledVersion != "v1.8.0" ||
		got[0].UsageCount != 2 || got[0].Status != "referenced" {
		t.Errorf("merged = %+v, want one badger with its module, version and usage", got)
	}
}

// TestPluginStateDoesNotBringBackARemovedPlugin covers a plugin taken out of
// a static configuration that is read: Traefik's state still names it, as
// Traefik keeps the file, but it is not listed.
func TestPluginStateDoesNotBringBackARemovedPlugin(t *testing.T) {
	h, _ := staticHandler(t, "traefik.yml", map[string]string{"traefik.yml": "entryPoints: {}\n"})
	h.SetPluginsStoragePath(writePluginState(t, `{"github.com/fosrl/badger":"v1.8.0"}`))
	if plugins := listPlugins(t, h); len(plugins) != 0 {
		t.Errorf("plugins = %v, want none: the static configuration lists none", plugins)
	}
}

// TestUpdatesOfferOnlyEntriesOfTheStaticConfiguration checks a plugin known
// only from Traefik's state is not offered an update, which would write a new
// entry, and that each offered update names the entry it changes.
func TestUpdatesOfferOnlyEntriesOfTheStaticConfiguration(t *testing.T) {
	var body atomic.Value
	body.Store(iconCatalogue)
	var fetches atomic.Int32
	h, _ := staticHandler(t, "traefik.yml", nil)
	h.SetCatalogueURL(catalogueServer(t, &body, &fetches).URL)
	h.SetPluginsStoragePath(writePluginState(t, `{"github.com/fosrl/badger":"v1.8.0"}`))
	got := updates(t, h)
	if len(got.Updates) != 0 {
		t.Errorf("updates = %+v, want none for a plugin only Traefik's state names", got.Updates)
	}
	if got.Complete {
		t.Error("an update check without the static configuration is reported complete")
	}

	h2, _ := staticHandler(t, "traefik.yml", map[string]string{"traefik.yml": badgerStatic})
	h2.SetCatalogueURL(catalogueServer(t, &body, &fetches).URL)
	got = updates(t, h2)
	if !got.Complete || len(got.Updates) != 1 || got.Updates[0].PluginKey != "badger" {
		t.Errorf("updates = %+v, want badger offered under its key, complete", got)
	}
}

// TestUpdatesNameTheOutdatedAlias covers one module under two keys, one
// current and one not: the update names the outdated key, and applying it
// changes that key alone.
func TestUpdatesNameTheOutdatedAlias(t *testing.T) {
	var body atomic.Value
	body.Store(iconCatalogue)
	var fetches atomic.Int32
	static := "experimental:\n  plugins:\n" +
		"    a:\n      moduleName: github.com/fosrl/badger\n      version: v1.9.0\n" +
		"    b:\n      moduleName: github.com/fosrl/badger\n      version: v1.8.0\n"
	h, dir := staticHandler(t, "traefik.yml", map[string]string{"traefik.yml": static})
	h.SetCatalogueURL(catalogueServer(t, &body, &fetches).URL)
	got := updates(t, h)
	if len(got.Updates) != 1 || got.Updates[0].PluginKey != "b" {
		t.Fatalf("updates = %+v, want key b", got.Updates)
	}
	rec := call(t, h.InstallPlugin, http.MethodPost, "/api/plugins/install",
		`{"moduleName":"github.com/fosrl/badger","version":"v1.9.0","pluginKey":"b","fromVersion":"v1.8.0"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("update = %d: %s", rec.Code, rec.Body)
	}
	written, _ := os.ReadFile(filepath.Join(dir, "traefik.yml"))
	if strings.Count(string(written), "v1.9.0") != 2 || strings.Contains(string(written), "v1.8.0") {
		t.Errorf("file after the update:\n%s", written)
	}
}

// TestAnUpdateChecksItsTarget checks an update is refused, and the file left
// alone, when its entry is gone, loads another module, or changed version
// since the update was offered.
func TestAnUpdateChecksItsTarget(t *testing.T) {
	for name, body := range map[string]string{
		"entry gone":     `{"moduleName":"github.com/fosrl/badger","version":"v1.9.0","pluginKey":"gone","fromVersion":"v1.8.0"}`,
		"another module": `{"moduleName":"github.com/other/badger","version":"v1.9.0","pluginKey":"badger","fromVersion":"v1.8.0"}`,
		"changed since":  `{"moduleName":"github.com/fosrl/badger","version":"v1.9.0","pluginKey":"badger","fromVersion":"v1.7.0"}`,
	} {
		t.Run(name, func(t *testing.T) {
			h, dir := staticHandler(t, "traefik.yml", map[string]string{"traefik.yml": badgerStatic})
			rec := call(t, h.InstallPlugin, http.MethodPost, "/api/plugins/install", body, nil)
			wantError(t, rec, http.StatusConflict, "conflict")
			written, _ := os.ReadFile(filepath.Join(dir, "traefik.yml"))
			if string(written) != badgerStatic {
				t.Errorf("the file changed:\n%s", written)
			}
		})
	}
	// With no static configuration, an update cannot create one.
	h, dir := staticHandler(t, "traefik.yml", nil)
	rec := call(t, h.InstallPlugin, http.MethodPost, "/api/plugins/install",
		`{"moduleName":"github.com/fosrl/badger","version":"v1.9.0","pluginKey":"badger"}`, nil)
	wantError(t, rec, http.StatusConflict, "conflict")
	if _, err := os.Stat(filepath.Join(dir, "traefik.yml")); !os.IsNotExist(err) {
		t.Errorf("an update created the static configuration (stat: %v)", err)
	}
}

// TestPangolinIsNotAskedForTraefiksOverview checks a Pangolin source makes no
// Traefik-only request at all.
func TestPangolinIsNotAskedForTraefiksOverview(t *testing.T) {
	var asked []string
	var mu sync.Mutex
	pangolin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.URL.Path)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"http":{"middlewares":{"badger":{"plugin":{"badger":{}}}}}}`))
	}))
	defer pangolin.Close()
	fetcher := services.NewPluginFetcher(models.DataSourceConfig{Type: models.PangolinAPI, URL: pangolin.URL + "/api/v1"})
	if _, err := fetcher.FetchPlugins(context.Background()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, path := range asked {
		if strings.Contains(path, "/api/overview") || strings.Contains(path, "/api/http/") {
			t.Errorf("Pangolin was asked for %s", path)
		}
	}
}

// TestTheUpdateResponseShape pins the update check's fields the page reads.
func TestTheUpdateResponseShape(t *testing.T) {
	data, err := json.Marshal(PluginUpdatesResponse{Updates: []PluginUpdate{}})
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"checked"`, `"complete"`, `"stale"`, `"updates":[]`} {
		if !strings.Contains(string(data), field) {
			t.Errorf("%s lacks %s", data, field)
		}
	}
}

// TestTheStaticReadSaysWhetherTheFileWasThere checks the read that lists the
// static configuration's plugins also tells a missing file from an empty one,
// so a file gone between the status and the read is not taken as read.
func TestTheStaticReadSaysWhetherTheFileWasThere(t *testing.T) {
	h, dir := staticHandler(t, "traefik.yml", map[string]string{"traefik.yml": "entryPoints: {}\n"})
	plugins, found, err := h.readStaticPlugins()
	if err != nil || !found || len(plugins) != 0 {
		t.Errorf("empty file: plugins %v, found %v, err %v; want none, found", plugins, found, err)
	}
	if err := os.Remove(filepath.Join(dir, "traefik.yml")); err != nil {
		t.Fatal(err)
	}
	plugins, found, err = h.readStaticPlugins()
	if err != nil || found || len(plugins) != 0 {
		t.Errorf("missing file: plugins %v, found %v, err %v; want none, not found", plugins, found, err)
	}
	if inventory := h.knownPlugins(context.Background()); inventory.staticRead || inventory.static != nil {
		t.Errorf("inventory without the file = %+v, want it not read", inventory)
	}
}

// TestTheUpdateCheckUsesTheInventorysStaticConfiguration checks the update
// check judges entries by the static configuration the inventory was read
// from, not by a second read that could find the file changed or gone.
func TestTheUpdateCheckUsesTheInventorysStaticConfiguration(t *testing.T) {
	h, _ := staticHandler(t, "traefik.yml", map[string]string{"traefik.yml": badgerStatic})
	inventory := h.knownPlugins(context.Background())
	if !inventory.staticRead || inventory.static["badger"] == nil {
		t.Fatalf("inventory = %+v, want badger's static entry kept", inventory)
	}
}
