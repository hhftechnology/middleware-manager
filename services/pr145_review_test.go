package services

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hhftechnology/middleware-manager/models"
)

// CodeRabbit on PR 145: a router coming back from maintenance had its saved
// TLS domains and TCP settings replaced by the blanks of a data source that
// does not supply them (Pangolin supplies neither).
func TestResourceWatcherKeepsSavedTLSAndTCPSettingsWhenARouterReturns(t *testing.T) {
	db := newTestDB(t)
	if _, err := db.Exec(`INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, source_type, entrypoints,
		tls_domains, tcp_enabled, tcp_entrypoints, tcp_sni_rule)
		VALUES ('kept', '5-app-router-auth', 'app.example.test', 'svc', 'org', 'site', 'disabled', 'pangolin', 'websecure',
		'app.example.test,*.example.test', 1, 'tcp', 'HostSNI(` + "`app.example.test`" + `)')`); err != nil {
		t.Fatal(err)
	}
	app := models.Resource{ID: "5-app-router", Host: "app.example.test", ServiceID: "svc", SourceType: "pangolin", Entrypoints: "websecure"}
	rw := &ResourceWatcher{db: db, fetcher: fixedResources{app}}
	if err := rw.checkResources(); err != nil {
		t.Fatal(err)
	}
	var status, domains, tcpEntrypoints string
	var tcp bool
	if err := db.QueryRow(`SELECT status, tls_domains, tcp_enabled, tcp_entrypoints FROM resources WHERE id = 'kept'`).
		Scan(&status, &domains, &tcp, &tcpEntrypoints); err != nil {
		t.Fatal(err)
	}
	if status != "active" || domains != "app.example.test,*.example.test" || !tcp || tcpEntrypoints != "tcp" {
		t.Fatalf("after return: status %q, tls_domains %q, tcp_enabled %v, tcp_entrypoints %q; want active with the saved settings",
			status, domains, tcp, tcpEntrypoints)
	}
}

// Traefik as the data source does read a router's TLS domains, so its value
// still replaces the stored one.
func TestResourceWatcherTakesTLSDomainsFromTraefik(t *testing.T) {
	db := newTestDB(t)
	if _, err := db.Exec(`INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, source_type, entrypoints, tls_domains)
		VALUES ('t1', 'app', 'old.example.test', 'svc', 'org', 'site', 'active', 'traefik', 'websecure', 'old.example.test')`); err != nil {
		t.Fatal(err)
	}
	app := models.Resource{ID: "app", Host: "new.example.test", ServiceID: "svc", SourceType: string(models.TraefikAPI),
		Entrypoints: "websecure", TLSDomains: "new.example.test"}
	rw := &ResourceWatcher{db: db, fetcher: fixedResources{app}}
	if err := rw.checkResources(); err != nil {
		t.Fatal(err)
	}
	var domains string
	if err := db.QueryRow(`SELECT tls_domains FROM resources WHERE pangolin_router_id = 'app' AND status = 'active'`).Scan(&domains); err != nil {
		t.Fatal(err)
	}
	if domains != "new.example.test" {
		t.Fatalf("tls_domains = %q, want Traefik's new.example.test", domains)
	}
}

// jsonUpstream serves body as Pangolin's traefik-config.
func jsonUpstream(t *testing.T, body []byte) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	t.Cleanup(server.Close)
	return server
}

// CodeRabbit on PR 145 (major): holding back an ambiguous returning router
// took it out of the configuration before overrides ran, so a stale active
// resource on the same host found its one remaining sibling by host and put
// its custom service on it. Upstream, the host had two routers, which host
// matching refuses.
func TestHoldingBackARouterLeavesItsSiblingToItself(t *testing.T) {
	db := newTestDB(t)
	upstream := []byte(`{"http":{"routers":{
		"1-a-router":{"rule":"Host(` + "`shared.test`" + `) && PathPrefix(` + "`/a`" + `)","service":"1-a-service","entryPoints":["websecure"]},
		"2-b-router":{"rule":"Host(` + "`shared.test`" + `) && PathPrefix(` + "`/b`" + `)","service":"2-b-service","entryPoints":["websecure"]}},
		"services":{
		"1-a-service":{"loadBalancer":{"servers":[{"url":"http://a:80"}]}},
		"2-b-service":{"loadBalancer":{"servers":[{"url":"http://b:80"}]}}}}}`)
	for _, statement := range []string{
		`INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, source_type, entrypoints)
		 VALUES ('d1', '1-a-router-auth', 'shared.test', '1-a-service', 'org', 'site', 'disabled', 'pangolin', 'websecure'),
		        ('d2', '1-a-router-auth', 'shared.test', '1-a-service', 'org', 'site', 'disabled', 'pangolin', 'websecure'),
		        ('b',  '2-b-router-auth', 'shared.test', '2-b-service', 'org', 'site', 'active',   'pangolin', 'websecure'),
		        ('x',  '9-gone-router-auth', 'shared.test', '9-gone-service', 'org', 'site', 'active', 'pangolin', 'websecure')`,
		`INSERT INTO resource_external_middlewares (resource_id, middleware_name) VALUES ('d1', 'crowdsec@file'), ('d2', 'crowdsec@file')`,
		`INSERT INTO services (id, name, type, config) VALUES ('svc-x', 'X', 'loadBalancer', '{"servers":[{"url":"http://x:80"}]}')`,
		`INSERT INTO resource_services (resource_id, service_id) VALUES ('x', 'svc-x')`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	server := jsonUpstream(t, upstream)
	cp := newProxyAt(t, db, newTestConfigManager(t), server.URL)
	cp.httpClient = server.Client()
	config, err := cp.GetMergedConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, served := config.HTTP.Routers["1-a-router"]; served {
		t.Fatal("the ambiguous returning router was served")
	}
	b, _ := config.HTTP.Routers["2-b-router"].(*OrderedRouter)
	if b == nil || b.Service != "2-b-service" {
		t.Fatalf("2-b-router = %#v, want it served with its own 2-b-service", config.HTTP.Routers["2-b-router"])
	}
}

// CodeRabbit on PR 145: in the window before the watcher disables it, an
// active resource of a gateway router that maintenance took away found the
// lone maintenance router by host and put its middleware on it.
func TestAGoneGatewayRouterDoesNotLendItsMiddlewareToTheMaintenanceRouter(t *testing.T) {
	db := newTestDB(t)
	_, normal := pangolinFixture(t, "pangolin-1.28.3-20-resources.json")
	rw := &ResourceWatcher{db: db, fetcher: normal}
	if err := rw.checkResources(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO resource_external_middlewares (resource_id, middleware_name)
		SELECT id, 'crowdsec@file' FROM resources WHERE pangolin_router_id = 'bg-r17-ui-router-auth'`); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("testdata/pangolin-1.28.3-gateway17-maintenance.json")
	if err != nil {
		t.Fatal(err)
	}
	var upstream map[string]any
	if err := json.Unmarshal(data, &upstream); err != nil {
		t.Fatal(err)
	}
	// Pangolin can publish only the main maintenance router.
	delete(upstream["http"].(map[string]any)["routers"].(map[string]any), "bg-r17-maintenance-router-assets")
	body, err := json.Marshal(upstream)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := servedRouterMiddlewares(t, db, jsonUpstream(t, body), "bg-r17-maintenance-router")
	if slices.Contains(got["bg-r17-maintenance-router"], "crowdsec@file") {
		t.Fatalf("the maintenance router got the gone UI router's middleware: %v", got["bg-r17-maintenance-router"])
	}
}

// CodeRabbit on PR 145: Traefik pages its lists (100 a page by default) and
// the middleware list was read once, so an entry point middleware on page 2
// read as missing.
func TestFetchFullDataReadsEveryPageOfTheMiddlewareList(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/http/middlewares" {
			_, _ = w.Write([]byte("[]"))
			return
		}
		var page []models.TraefikMiddleware
		switch r.URL.Query().Get("page") {
		case "", "1":
			for i := range 100 {
				page = append(page, models.TraefikMiddleware{Name: fmt.Sprintf("mw-%03d@docker", i), Provider: "docker", Type: "headers"})
			}
			w.Header().Set("X-Next-Page", "2")
		case "2":
			page = []models.TraefikMiddleware{{Name: "crowdsec@file", Provider: "file", Type: "plugin", Status: "enabled"}}
			w.Header().Set("X-Next-Page", "1")
		}
		_ = json.NewEncoder(w).Encode(page)
	}))
	t.Cleanup(server.Close)
	data, err := NewTraefikFetcher(models.DataSourceConfig{Type: models.TraefikAPI, URL: server.URL}).FetchFullData(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if n := len(data.HTTPMiddlewares); n != 101 {
		t.Fatalf("%d middlewares read, want 101 over two pages", n)
	}
	if !slices.ContainsFunc(data.HTTPMiddlewares, func(mw models.TraefikMiddleware) bool { return mw.Name == "crowdsec@file" }) {
		t.Fatal("the middleware on page 2 was not read")
	}
}

// CodeRabbit on PR 145: a static file found next to the configured path can
// be an old copy. When Traefik itself reports the entry point's file
// middleware as working, it is not reported missing for want of a file
// provider in that file.
func TestNoMissingFileProviderWhenTraefikSaysTheMiddlewareWorks(t *testing.T) {
	entrypoints := []map[string]any{{"name": "websecure", "http": map[string]any{"middlewares": []string{"crowdsec@file"}}}}
	middlewares := []map[string]any{{"name": "crowdsec@file", "provider": "file", "type": "crowdsec", "status": "enabled"}}
	fetcher := traefikAPI(t, entrypoints, middlewares)
	r := NewEntrypointReader(func() *TraefikFetcher { return fetcher }, staticReader(reporterStatic(false), nil), nil)
	r.Refresh(t.Context())
	if got := problemCodes(r.Snapshot()); len(got) != 0 {
		t.Fatalf("problems = %v, want none: Traefik reports crowdsec@file enabled", got)
	}
}

// CodeRabbit on PR 145: when Traefik has not confirmed the entry point adds
// a chain's member, the warning says it may run twice, not that it does.
func TestChainWarningIsConditionalWhenCoverageIsUnconfirmed(t *testing.T) {
	members := []chainMember{{Ref: "crowdsec@file"}}
	added := []EntrypointMiddleware{{Ref: "crowdsec@file", Status: "unknown"}}
	for _, tc := range []struct {
		confirmed bool
		want      string
		not       string
	}{
		{true, "so it runs twice", "may run twice"},
		{false, "may run twice", "so it runs twice"},
	} {
		state := &mergeState{names: map[string]string{}}
		warnAboutEntrypointMiddlewaresInChain(state, "r1", "router", "edge@http", members, added,
			func(string) bool { return tc.confirmed })
		if len(state.warnings) != 1 {
			t.Fatalf("confirmed=%v: %d warnings", tc.confirmed, len(state.warnings))
		}
		msg := state.warnings[0].Message
		if !strings.Contains(msg, tc.want) || strings.Contains(msg, tc.not) {
			t.Fatalf("confirmed=%v: message %q, want it to say %q", tc.confirmed, msg, tc.want)
		}
	}
}

// CodeRabbit on PR 145: a router the source lists without entry points was
// stored as on websecure, so the API could refuse, as already added by
// websecure, a middleware the proxy keeps because the router's real entry
// points are unknown. Unknown entry points are now stored as unknown.
func TestResourceWatcherStoresUnknownEntrypointsAsUnknown(t *testing.T) {
	db := newTestDB(t)
	app := models.Resource{ID: "5-app-router", Host: "app.example.test", ServiceID: "svc", SourceType: "pangolin"}
	rw := &ResourceWatcher{db: db, fetcher: fixedResources{app}}
	if err := rw.checkResources(); err != nil {
		t.Fatal(err)
	}
	var entrypoints string
	if err := db.QueryRow(`SELECT COALESCE(entrypoints, '') FROM resources WHERE status = 'active'`).Scan(&entrypoints); err != nil {
		t.Fatal(err)
	}
	if entrypoints != "" {
		t.Fatalf("entrypoints = %q, want none stored for a router listed without any", entrypoints)
	}
	snapshot := &EntrypointSnapshot{Source: EntrypointSourceTraefikAPI, ReadAt: time.Now(), Entrypoints: []EntrypointInfo{
		{Name: "websecure", Middlewares: []EntrypointMiddleware{{Ref: "crowdsec@file", Status: "enabled"}}},
	}}
	if got := snapshot.Coverage(strings.Split(entrypoints, ","), "crowdsec@file", time.Now()); got == CoverageFull {
		t.Fatal("unknown entry points count as confirmed coverage")
	}
}

// omissionSetup serves one router on websecure, whose resource is assigned
// crowdsec@file, from an upstream that can be made to fail.
func omissionSetup(t *testing.T, fail *atomic.Bool) *ConfigProxy {
	t.Helper()
	return countedOmissionSetup(t, fail, &atomic.Int32{})
}

// countedOmissionSetup is omissionSetup, counting Pangolin's requests in hits.
func countedOmissionSetup(t *testing.T, fail *atomic.Bool, hits *atomic.Int32) *ConfigProxy {
	t.Helper()
	return omissionSetupServing(t, func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		if fail.Load() {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(omissionAnswer))
	})
}

// omissionAnswer is Pangolin's answer with router-1, the router res-1 owns.
const omissionAnswer = `{"http":{"routers":{"router-1":{"rule":"Host(` + "`app.example.com`" + `)","service":"app-svc","entryPoints":["websecure"]}},
	"services":{"app-svc":{"loadBalancer":{"servers":[{"url":"http://10.0.0.1"}]}}}}}`

// omissionSetupServing is a proxy whose res-1 has crowdsec@file of its own,
// with Pangolin answered by serve.
func omissionSetupServing(t *testing.T, serve http.HandlerFunc) *ConfigProxy {
	t.Helper()
	db := newTestDB(t)
	for _, statement := range []string{
		`INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints)
		 VALUES ('res-1', 'router-1', 'app.example.com', 'app-svc', 'org', 'site', 'active', 'websecure')`,
		`INSERT INTO resource_external_middlewares (resource_id, middleware_name, priority) VALUES ('res-1', 'crowdsec@file', 150)`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	server := httptest.NewServer(serve)
	t.Cleanup(server.Close)
	cp := newProxyAt(t, db, newTestConfigManager(t), server.URL)
	cp.httpClient = server.Client()
	return cp
}

// CodeRabbit on PR 145: leaving a router's own copy out rests on a Traefik
// read that counts for two minutes. A cached build must not outlive it, and
// the last good build kept while the upstream is down must not either. The
// proxy's clock is the test's, so nothing here hangs on how fast it runs.
func TestALeftOutMiddlewareDoesNotOutliveItsConfirmation(t *testing.T) {
	var fail atomic.Bool
	cp := omissionSetup(t, &fail)
	readAt := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	clock := readAt.Add(time.Minute)
	cp.now = func() time.Time { return clock }
	cp.SetEntrypointSource(func() *EntrypointSnapshot {
		s := entrypointSnapshot()
		s.ReadAt = readAt
		return s
	})
	served := func() []string {
		t.Helper()
		config, err := cp.GetMergedConfig(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return serveConfig(t, config).routerMiddlewares(t, "router-1")
	}
	if got := served(); slices.Contains(got, "crowdsec@file") {
		t.Fatalf("confirmed repeat served: %v", got)
	}
	// Near the end of the read's two minutes, the cache ends with it.
	clock = readAt.Add(EntrypointFreshFor - time.Second)
	cp.InvalidateCache()
	if got := served(); slices.Contains(got, "crowdsec@file") {
		t.Fatalf("confirmed repeat served: %v", got)
	}
	cp.cacheMutex.RLock()
	expiry := cp.cacheExpiry
	cp.cacheMutex.RUnlock()
	if deadline := readAt.Add(EntrypointFreshFor); expiry.After(deadline) {
		t.Fatalf("cache lasts until %v, past the confirmation's end %v", expiry, deadline)
	}
	clock = readAt.Add(EntrypointFreshFor + time.Second)
	fail.Store(true)
	if got := served(); !slices.Contains(got, "crowdsec@file") {
		t.Fatalf("with the upstream down and the confirmation over, router-1 = %v, want its own crowdsec@file back", got)
	}
}

// CodeRabbit on PR 145: what one Traefik said its entry points add says
// nothing about another. Once the Traefik address changes, the old read no
// longer confirms anything, until the new Traefik is read.
func TestAnotherTraefikAddressDropsTheOldConfirmation(t *testing.T) {
	entrypoints := []map[string]any{{"name": "websecure", "http": map[string]any{"middlewares": []string{"crowdsec@file"}}}}
	middlewares := []map[string]any{{"name": "crowdsec@file", "provider": "file", "type": "crowdsec", "status": "enabled"}}
	first := traefikAPI(t, entrypoints, middlewares)
	second := traefikAPI(t, []map[string]any{{"name": "websecure"}}, []map[string]any{})
	current := first
	r := NewEntrypointReader(func() *TraefikFetcher { return current }, nil, nil)
	r.Refresh(t.Context())
	full := func() bool {
		return r.Snapshot().Coverage([]string{"websecure"}, "crowdsec@file", time.Now()) == CoverageFull
	}
	if !full() {
		t.Fatal("the first Traefik's confirmation does not count")
	}
	current = second
	if full() {
		t.Fatal("after the address changed, the old Traefik's read still confirms coverage")
	}
	r.Refresh(t.Context())
	if full() {
		t.Fatal("the new Traefik adds nothing, yet coverage is confirmed")
	}
}
