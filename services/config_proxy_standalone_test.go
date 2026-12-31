package services

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hhftechnology/middleware-manager/models"
)

// runningRoutersJSON is what the fake Traefik API reports: a Docker router
// with every kind of reference and two settings this service has no model for,
// its HTTP to HTTPS redirect on the same host, a copy this service served
// earlier, and an internal router.
const runningRoutersJSON = `[
 {"name":"whoami@docker","rule":"Host(` + "`app.example.com`" + `)","ruleSyntax":"v3","service":"whoami",
  "entryPoints":["websecure"],"middlewares":["authelia"],"priority":0,
  "tls":{"certResolver":"le","options":"modern"},"observability":{"accessLogs":true},
  "status":"enabled","using":["websecure"],"provider":"docker"},
 {"name":"whoami-redirect@docker","rule":"Host(` + "`app.example.com`" + `)","service":"whoami",
  "entryPoints":["web"],"middlewares":["to-https"],"status":"enabled","provider":"docker"},
 {"name":"whoami-auth@http","rule":"Host(` + "`app.example.com`" + `)","service":"whoami@docker",
  "entryPoints":["websecure"],"priority":24,"status":"enabled","provider":"http"},
 {"name":"api@internal","rule":"PathPrefix(` + "`/api`" + `)","service":"api@internal","status":"enabled","provider":"internal"}
]`

// wantCopyJSON is this service's copy of whoami@docker with the crowdsec
// middleware assigned: the original's own middleware kept and qualified, its
// service and TLS options qualified, its other settings kept, its running
// state dropped, and a priority one above the original's rule length (23).
const wantCopyJSON = `{
 "entryPoints":["websecure"],"middlewares":["mw-crowdsec","authelia@docker"],
 "observability":{"accessLogs":true},"priority":24,
 "rule":"Host(` + "`app.example.com`" + `)","ruleSyntax":"v3","service":"whoami@docker",
 "tls":{"certResolver":"le","options":"modern@docker"}
}`

// standaloneFixture is a proxy in standalone mode against a fake Traefik API,
// with a fake Pangolin that counts every call it gets.
type standaloneFixture struct {
	db           *sql.DB
	cm           *ConfigManager
	cp           *ConfigProxy
	traefikHits  *atomic.Int32
	pangolinHits *atomic.Int32
	traefikFails *atomic.Bool
}

func newStandaloneFixture(t *testing.T, routers string) standaloneFixture {
	t.Helper()
	db := newTestDB(t)
	cm := newTestConfigManager(t)

	f := standaloneFixture{
		db:           db.DB,
		cm:           cm,
		traefikHits:  &atomic.Int32{},
		pangolinHits: &atomic.Int32{},
		traefikFails: &atomic.Bool{},
	}
	traefik := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/http/routers" {
			http.NotFound(w, r)
			return
		}
		f.traefikHits.Add(1)
		if f.traefikFails.Load() {
			http.Error(w, "traefik is restarting", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(routers))
	}))
	t.Cleanup(traefik.Close)
	pangolin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.pangolinHits.Add(1)
		_, _ = w.Write([]byte(`{"http":{"routers":{"1-router":{"rule":"Host(` + "`app.example.com`" + `)","service":"1-service","entryPoints":["websecure"]}},"services":{"1-service":{"loadBalancer":{"servers":[{"url":"http://10.0.0.1"}]}}}}}`))
	}))
	t.Cleanup(pangolin.Close)

	if err := cm.UpdateDataSource("traefik", models.DataSourceConfig{Type: models.TraefikAPI, URL: traefik.URL}); err != nil {
		t.Fatal(err)
	}
	if err := cm.SetActiveDataSource("traefik"); err != nil {
		t.Fatal(err)
	}
	f.cp = newProxyAt(t, db, cm, pangolin.URL)
	f.cp.httpClient = pangolin.Client()

	mustExec(t, f.db, `INSERT INTO middlewares (id, name, type, config) VALUES
		('mw-crowdsec', 'Crowdsec', 'plugin', '{"bouncer":{"enabled":"true"}}'),
		('mw-unused', 'Unused', 'headers', '{"customRequestHeaders":{"X-Test":"1"}}')`)
	mustExec(t, f.db, `INSERT INTO services (id, name, type, config, status, source_type) VALUES
		('svc-manual', 'Manual', 'loadBalancer', '{"servers":[{"url":"http://10.0.0.2"}]}', 'active', 'manual'),
		('svc-discovered', 'Discovered', 'loadBalancer', '{"servers":[{"url":"http://10.0.0.3"}]}', 'active', 'pangolin')`)
	return f
}

func mustExec(t *testing.T, db *sql.DB, query string, args ...interface{}) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

// addResource stores a resource as the resource watcher does for a router
// Traefik runs: its id without the provider, its host, and a priority.
func (f standaloneFixture) addResource(t *testing.T, id, routerID, host string, priority int) {
	t.Helper()
	mustExec(t, f.db, `INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints, source_type, router_priority)
		VALUES (?, ?, ?, 'whoami', 'unknown', 'unknown', 'active', 'websecure', 'traefik', ?)`, id, routerID, host, priority)
}

func (f standaloneFixture) assign(t *testing.T, resourceID, middlewareID string) {
	t.Helper()
	mustExec(t, f.db, `INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES (?, ?, 100)`, resourceID, middlewareID)
}

func routerJSON(t *testing.T, router interface{}) map[string]interface{} {
	t.Helper()
	raw, err := json.Marshal(router)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]interface{}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func routerNames(config *ProxiedTraefikConfig) []string {
	names := make([]string, 0, len(config.HTTP.Routers))
	for name := range config.HTTP.Routers {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// TestGetMergedConfigStandaloneTraefik covers standalone Traefik mode: with the Traefik source active the proxy never asks Pangolin,
// serves every middleware and service created here, and puts a resource's
// settings in front of its traffic through a copy of the router Traefik runs.
func TestGetMergedConfigStandaloneTraefik(t *testing.T) {
	var wantCopy map[string]interface{}
	if err := json.Unmarshal([]byte(wantCopyJSON), &wantCopy); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name        string
		routers     string
		setup       func(t *testing.T, f standaloneFixture)
		wantRouters map[string]map[string]interface{}
		wantTraefik int32
	}{
		{
			name: "a resource with a middleware gets a copy of its running router",
			setup: func(t *testing.T, f standaloneFixture) {
				f.addResource(t, "res-1", "whoami", "app.example.com", 10)
				f.assign(t, "res-1", "mw-crowdsec")
			},
			wantRouters: map[string]map[string]interface{}{"whoami-auth": wantCopy},
			wantTraefik: 1,
		},
		{
			name: "a resource stored against the redirect router still copies the main one",
			setup: func(t *testing.T, f standaloneFixture) {
				f.addResource(t, "res-1", "whoami-redirect", "app.example.com", 10)
				f.assign(t, "res-1", "mw-crowdsec")
			},
			wantRouters: map[string]map[string]interface{}{"whoami-auth": wantCopy},
			wantTraefik: 1,
		},
		{
			name: "a resource whose stored router is gone is found by host, not on its copy",
			setup: func(t *testing.T, f standaloneFixture) {
				f.addResource(t, "res-1", "renamed", "app.example.com", 10)
				f.assign(t, "res-1", "mw-crowdsec")
			},
			wantRouters: map[string]map[string]interface{}{"whoami-auth": wantCopy},
			wantTraefik: 1,
		},
		{
			name: "of two routers with one name the first by provider is copied",
			routers: strings.Replace(runningRoutersJSON, "[", `[
 {"name":"whoami@file","rule":"Host(`+"`other.example.com`"+`)","service":"other","entryPoints":["websecure"],"provider":"file"},`, 1),
			setup: func(t *testing.T, f standaloneFixture) {
				f.addResource(t, "res-1", "whoami", "app.example.com", 10)
				f.assign(t, "res-1", "mw-crowdsec")
			},
			wantRouters: map[string]map[string]interface{}{"whoami-auth": wantCopy},
			wantTraefik: 1,
		},
		{
			name: "Traefik's own routers are never copied",
			setup: func(t *testing.T, f standaloneFixture) {
				f.addResource(t, "res-1", "api", "", 10)
				f.assign(t, "res-1", "mw-crowdsec")
			},
			wantRouters: map[string]map[string]interface{}{},
			wantTraefik: 1,
		},
		{
			name: "a higher resource priority is kept",
			setup: func(t *testing.T, f standaloneFixture) {
				f.addResource(t, "res-1", "whoami", "app.example.com", 300)
				f.assign(t, "res-1", "mw-crowdsec")
			},
			wantRouters: map[string]map[string]interface{}{"whoami-auth": withField(wantCopy, "priority", float64(300))},
			wantTraefik: 1,
		},
		{
			name: "a sibling resource on the same host does not move the copy",
			setup: func(t *testing.T, f standaloneFixture) {
				f.addResource(t, "res-1", "whoami", "app.example.com", 10)
				f.assign(t, "res-1", "mw-crowdsec")
				f.addResource(t, "res-2", "whoami-other", "app.example.com", 500)
			},
			wantRouters: map[string]map[string]interface{}{"whoami-auth": wantCopy},
			wantTraefik: 1,
		},
		{
			name: "a resource with nothing to add gets no copy and Traefik is not asked",
			setup: func(t *testing.T, f standaloneFixture) {
				f.addResource(t, "res-1", "whoami", "app.example.com", 10)
			},
			wantRouters: map[string]map[string]interface{}{},
			wantTraefik: 0,
		},
		{
			name: "settings that come to nothing leave no copy",
			setup: func(t *testing.T, f standaloneFixture) {
				f.addResource(t, "res-1", "whoami", "app.example.com", 10)
				mustExec(t, f.db, `UPDATE resources SET secure_headers_enabled = 1 WHERE id = 'res-1'`)
			},
			wantRouters: map[string]map[string]interface{}{},
			wantTraefik: 1,
		},
		{
			name: "a resource whose router is no longer running gets no copy",
			setup: func(t *testing.T, f standaloneFixture) {
				f.addResource(t, "res-1", "gone", "gone.example.com", 10)
				f.assign(t, "res-1", "mw-crowdsec")
			},
			wantRouters: map[string]map[string]interface{}{},
			wantTraefik: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			routers := tt.routers
			if routers == "" {
				routers = runningRoutersJSON
			}
			f := newStandaloneFixture(t, routers)
			tt.setup(t, f)

			config, err := f.cp.GetMergedConfig(context.Background())
			if err != nil {
				t.Fatalf("GetMergedConfig() = %v", err)
			}
			if got := f.pangolinHits.Load(); got != 0 {
				t.Errorf("Pangolin was called %d times; standalone mode must not call it", got)
			}
			if got := f.traefikHits.Load(); got != tt.wantTraefik {
				t.Errorf("the Traefik API was read %d times, want %d", got, tt.wantTraefik)
			}

			got := make(map[string]map[string]interface{}, len(config.HTTP.Routers))
			for name, router := range config.HTTP.Routers {
				got[name] = routerJSON(t, router)
			}
			if !reflect.DeepEqual(got, tt.wantRouters) {
				gotJSON, _ := json.MarshalIndent(got, "", " ")
				wantJSON, _ := json.MarshalIndent(tt.wantRouters, "", " ")
				t.Errorf("routers =\n%s\nwant\n%s", gotJSON, wantJSON)
			}

			// Every middleware and service created here is served, assigned
			// or not, so a router of Traefik's own can reference it with
			// @http. Services recorded from the upstream are not.
			if mws := middlewareKeys(config); !reflect.DeepEqual(mws, []string{"mw-crowdsec", "mw-unused"}) {
				t.Errorf("middlewares = %v, want both created here", mws)
			}
			if _, ok := config.HTTP.Services["svc-manual"]; !ok {
				t.Error("the service created here is not served")
			}
			if _, ok := config.HTTP.Services["svc-discovered"]; ok {
				t.Error("a service recorded from the upstream is served again")
			}
		})
	}
}

func withField(m map[string]interface{}, key string, value interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(m))
	for k, v := range m {
		out[k] = v
	}
	out[key] = value
	return out
}

// TestStandaloneWhenTheTraefikAPIFails covers a Traefik API that cannot be
// read while a resource needs its router copied: the last good configuration
// is served, and with none an error, never a configuration without the copy.
// Without the copy the resource's middlewares, its authentication among them,
// would be off its host.
func TestStandaloneWhenTheTraefikAPIFails(t *testing.T) {
	f := newStandaloneFixture(t, runningRoutersJSON)
	f.addResource(t, "res-1", "whoami", "app.example.com", 10)
	f.assign(t, "res-1", "mw-crowdsec")

	f.traefikFails.Store(true)
	if _, err := f.cp.GetMergedConfig(context.Background()); err == nil {
		t.Fatal("GetMergedConfig() with the Traefik API failing and nothing cached returned no error")
	}

	f.traefikFails.Store(false)
	good, err := f.cp.GetMergedConfig(context.Background())
	if err != nil {
		t.Fatalf("GetMergedConfig() = %v", err)
	}

	f.traefikFails.Store(true)
	// Expiry alone is not a policy change.
	f.cp.cacheExpiry = time.Now().Add(-time.Second)
	stale, err := f.cp.GetMergedConfig(context.Background())
	if err != nil {
		t.Fatalf("GetMergedConfig() with the Traefik API failing after a good poll = %v, want the last good config", err)
	}
	if stale != good {
		t.Error("the configuration served while the Traefik API fails is not the last good one")
	}
	if _, ok := stale.HTTP.Routers["whoami-auth"]; !ok {
		t.Error("the last good configuration lost the copy")
	}

	f.cp.InvalidateCache()
	if config, err := f.cp.GetMergedConfig(context.Background()); err == nil || config != nil {
		t.Fatalf("poll after a policy invalidation = %v, %v; want an error, not the superseded configuration", config, err)
	}
}

// TestStandaloneSwitchesBackToPangolin covers switching the active source
// back at runtime: the next poll after the cache expires is Pangolin's own
// configuration, with no copy of a Traefik router left in it.
func TestStandaloneSwitchesBackToPangolin(t *testing.T) {
	f := newStandaloneFixture(t, runningRoutersJSON)
	f.addResource(t, "res-1", "whoami", "app.example.com", 10)
	f.assign(t, "res-1", "mw-crowdsec")

	if _, err := f.cp.GetMergedConfig(context.Background()); err != nil {
		t.Fatalf("standalone GetMergedConfig() = %v", err)
	}
	if err := f.cm.SetActiveDataSource("pangolin"); err != nil {
		t.Fatal(err)
	}
	f.cp.InvalidateCache()

	config, err := f.cp.GetMergedConfig(context.Background())
	if err != nil {
		t.Fatalf("GetMergedConfig() after switching back = %v", err)
	}
	if got := f.pangolinHits.Load(); got != 1 {
		t.Errorf("Pangolin was called %d times after switching back, want 1", got)
	}
	if names := routerNames(config); !reflect.DeepEqual(names, []string{"1-router"}) {
		t.Errorf("routers after switching back = %v, want only Pangolin's", names)
	}
	if mws := middlewareKeys(config); len(mws) != 0 {
		t.Errorf("middlewares after switching back = %v, want no standalone policy on Pangolin", mws)
	}
}

// TestStandaloneWithAnEmptyTraefik covers a Traefik that runs no routers yet:
// there is nothing to copy, and the middlewares are still served.
func TestStandaloneWithAnEmptyTraefik(t *testing.T) {
	f := newStandaloneFixture(t, `[]`)
	f.addResource(t, "res-1", "whoami", "app.example.com", 10)
	f.assign(t, "res-1", "mw-crowdsec")

	config, err := f.cp.GetMergedConfig(context.Background())
	if err != nil {
		t.Fatalf("GetMergedConfig() = %v", err)
	}
	if len(config.HTTP.Routers) != 0 {
		t.Errorf("routers = %v, want none", routerNames(config))
	}
	if mws := middlewareKeys(config); len(mws) != 2 {
		t.Errorf("middlewares = %v, want both", mws)
	}
	body, err := json.Marshal(config)
	if err != nil || !json.Valid(body) {
		t.Fatalf("the configuration does not encode: %v", err)
	}
}

func TestStandalonePriority(t *testing.T) {
	tests := []struct {
		name     string
		running  map[string]interface{}
		resource int
		want     int
	}{
		{name: "no priority reported, so the rule length", running: map[string]interface{}{"rule": "Host(`a.b`)"}, resource: 0, want: 12},
		{name: "a reported priority", running: map[string]interface{}{"rule": "Host(`a.b`)", "priority": float64(50)}, resource: 10, want: 51},
		{name: "a higher resource priority", running: map[string]interface{}{"priority": float64(50)}, resource: 80, want: 80},
		{name: "a resource priority one step above is kept", running: map[string]interface{}{"priority": float64(50)}, resource: 51, want: 51},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := standalonePriority(tt.running, tt.resource); got != tt.want {
				t.Errorf("standalonePriority() = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestQualifyName(t *testing.T) {
	tests := []struct{ name, provider, want string }{
		{name: "auth", provider: "docker", want: "auth@docker"},
		{name: "auth@file", provider: "docker", want: "auth@file"},
		{name: "auth", provider: "", want: "auth"},
		{name: "", provider: "docker", want: ""},
	}
	for _, tt := range tests {
		if got := qualifyName(tt.name, tt.provider); got != tt.want {
			t.Errorf("qualifyName(%q, %q) = %q, want %q", tt.name, tt.provider, got, tt.want)
		}
	}
}

func TestStandaloneRouterNames(t *testing.T) {
	tests := []struct {
		name    string
		routers []models.TraefikRouter
		want    []string
	}{
		{
			name: "a copy next to its original",
			routers: []models.TraefikRouter{
				{Name: "whoami@docker", Provider: "docker"},
				{Name: "whoami-auth@http", Provider: "http"},
			},
			want: []string{"whoami-auth@http"},
		},
		{
			name:    "a router of the http provider with no original",
			routers: []models.TraefikRouter{{Name: "whoami-auth@http", Provider: "http"}},
			want:    []string{},
		},
		{
			name: "a router of the operator's own named like a copy",
			routers: []models.TraefikRouter{
				{Name: "whoami@docker", Provider: "docker"},
				{Name: "whoami-auth@docker", Provider: "docker"},
			},
			want: []string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := make([]string, 0)
			for name := range standaloneRouterNames(tt.routers) {
				got = append(got, name)
			}
			sort.Strings(got)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("standaloneRouterNames() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestResourceChangesItsRouter(t *testing.T) {
	tests := []struct {
		name     string
		resource resourceData
		want     bool
	}{
		{name: "nothing", resource: resourceData{CustomHeaders: "{}"}, want: false},
		{name: "null headers", resource: resourceData{CustomHeaders: "null"}, want: false},
		{name: "a middleware", resource: resourceData{Middlewares: []middlewareWithPriority{{ID: "m"}}}, want: true},
		{name: "an external middleware", resource: resourceData{ExternalMiddlewares: []externalMiddlewareRef{{Name: "m@file"}}}, want: true},
		{name: "a custom service", resource: resourceData{CustomServiceID: sql.NullString{String: "s", Valid: true}}, want: true},
		{name: "custom headers", resource: resourceData{CustomHeaders: `{"X-A":"1"}`}, want: true},
		{name: "mTLS", resource: resourceData{MTLSEnabled: true}, want: true},
		{name: "TLS hardening", resource: resourceData{TLSHardeningEnabled: true}, want: true},
		{name: "secure headers", resource: resourceData{SecureHeadersEnabled: true}, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := resourceChangesItsRouter(&tt.resource); got != tt.want {
				t.Errorf("resourceChangesItsRouter() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestStandaloneTLSOption covers the TLS option of a standalone copy. Traefik
// picks a host's TLS options during the handshake, before router priority
// counts, so a copy that names other options than the router it copies makes
// Traefik use its defaults for the host and ask for no client certificate.
// The copy takes this service's option only when the original names it.
func TestStandaloneTLSOption(t *testing.T) {
	const (
		globalMTLS = `UPDATE mtls_config SET enabled = 1, ca_cert_path = '/certs/ca.crt' WHERE id = 1`
		mtlsRes    = `UPDATE resources SET mtls_enabled = 1 WHERE id = 'res-1'`
		hardenRes  = `UPDATE resources SET tls_hardening_enabled = 1 WHERE id = 'res-1'`
	)
	withOptions := func(options string) string {
		return strings.Replace(runningRoutersJSON, `"options":"modern"`, options, 1)
	}
	tests := []struct {
		name        string
		routers     string
		statements  []string
		wantOption  string
		wantWarning string
		wantCode    string
	}{
		{
			name:        "an original that serves plain HTTP gets the no-TLS warning",
			routers:     strings.Replace(runningRoutersJSON, `"tls":{"certResolver":"le","options":"modern"},`, "", 1),
			statements:  []string{globalMTLS, mtlsRes},
			wantWarning: "does not use TLS",
			wantCode:    warnRouterWithoutTLS,
		},
		{
			name:        "an original with its own option keeps the copy off mTLS",
			routers:     runningRoutersJSON,
			statements:  []string{globalMTLS, mtlsRes},
			wantWarning: `the TLS option "modern@docker"`,
		},
		{
			name:        "an original on Traefik's default options keeps the copy off mTLS",
			routers:     withOptions(`"options":"default"`),
			statements:  []string{globalMTLS, mtlsRes},
			wantWarning: "Traefik's default TLS options",
		},
		{
			name:        "an original with no options keeps the copy off hardening",
			routers:     strings.Replace(runningRoutersJSON, `,"options":"modern"`, "", 1),
			statements:  []string{hardenRes},
			wantWarning: "Traefik's default TLS options",
		},
		{
			name:       "an original with the same enforcement gets it once on the copy",
			routers:    strings.Replace(withOptions(`"options":"mm-mtls-verify@http"`), `["authelia"]`, `["res-1-mtlsauth@http","authelia"]`, 1),
			statements: []string{globalMTLS, mtlsRes},
			wantOption: mtlsVerifyOption,
		},
		{
			name:       "an original that names the hardened option gets it on the copy",
			routers:    withOptions(`"options":"mm-tls-hardened@http"`),
			statements: []string{hardenRes},
			wantOption: tlsHardenedOption,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newStandaloneFixture(t, tt.routers)
			f.addResource(t, "res-1", "whoami", "app.example.com", 10)
			f.assign(t, "res-1", "mw-crowdsec")
			for _, statement := range tt.statements {
				mustExec(t, f.db, statement)
			}

			config, err := f.cp.GetMergedConfig(context.Background())
			if err != nil {
				t.Fatalf("GetMergedConfig() = %v", err)
			}
			copied := routerJSON(t, config.HTTP.Routers["whoami-auth"])
			tlsConfig, _ := copied["tls"].(map[string]interface{})
			option, _ := tlsConfig["options"].(string)
			middlewares, _ := json.Marshal(copied["middlewares"])

			code := warnStandaloneTLS
			if tt.wantCode != "" {
				code = tt.wantCode
			}
			var warning *ProxyWarning
			for _, w := range f.cp.Warnings() {
				if w.Code == code {
					w := w
					warning = &w
				}
			}
			if tt.wantWarning != "" {
				if warning == nil {
					t.Fatalf("no %s warning; warnings = %+v", code, f.cp.Warnings())
				}
				if warning.ResourceID != "res-1" || !strings.Contains(warning.Message, tt.wantWarning) {
					t.Errorf("warning = %+v, want one for res-1 naming %s", *warning, tt.wantWarning)
				}
				if option == mtlsVerifyOption || option == tlsHardenedOption {
					t.Errorf("the copy names %s, which would clash with the original", option)
				}
				// With mTLS asked for, the copy keeps the whitelist's request
				// rules; hardening alone adds no middleware.
				wantMiddleware := tt.wantCode == "" && strings.Contains(strings.Join(tt.statements, ";"), "mtls_enabled")
				if got := strings.Contains(string(middlewares), "mtlsauth"); got != wantMiddleware {
					t.Errorf("the copy's mTLS middleware present = %v, want %v: %s", got, wantMiddleware, middlewares)
				}
				return
			}
			if warning != nil {
				t.Errorf("unexpected warning %+v", *warning)
			}
			if option != tt.wantOption {
				t.Errorf("the copy's TLS option = %q, want %q", option, tt.wantOption)
			}
			if tt.wantOption == mtlsVerifyOption && (strings.Count(string(middlewares), "mtlsauth") != 1 || config.HTTP.Middlewares["res-1-mtlsauth"] == nil) {
				t.Errorf("expected a single shared mTLS middleware: %s", middlewares)
			}
		})
	}
}

// TestStandaloneRouterKeepsOnlyRouterConfiguration covers a router as Traefik's
// API reports it. The API adds what it knows about the running router to the
// router's own configuration: its name and provider, its status, the entry
// points it uses and its errors, its priority again as a string (priorityStr,
// from v3.7), and in v3.8 Kubernetes metadata. Traefik's HTTP provider reads
// none of these: it refuses the whole payload over the first one it does not
// know ("field not found, node: priorityStr"), so no copy, and none of this
// service's middlewares, would load. The copy keeps every setting the router
// is configured with and nothing else.
func TestStandaloneRouterKeepsOnlyRouterConfiguration(t *testing.T) {
	const reported = `{
	 "name":"app@docker","provider":"docker","status":"enabled","using":["websecure"],
	 "error":["a warning"],"priorityStr":"40","metadata":{"kubernetes":{}},
	 "entryPoints":["websecure","websecure-v6"],"middlewares":["first","second@file","third"],
	 "service":"app","rule":"Host(` + "`app.example.com`" + `)","ruleSyntax":"v3","priority":40,
	 "parentRefs":["parent@docker"],
	 "tls":{"options":"modern","certResolver":"le","domains":[{"main":"example.com","sans":["*.example.com"]}]},
	 "observability":{"accessLogs":true,"metrics":false,"tracing":true,"traceVerbosity":"minimal"},
	 "respondingTimeouts":{"readTimeout":"5s","writeTimeout":"10s"}
	}`
	const want = `{
	 "entryPoints":["websecure","websecure-v6"],"middlewares":["first@docker","second@file","third@docker"],
	 "service":"app@docker","rule":"Host(` + "`app.example.com`" + `)","ruleSyntax":"v3","priority":41,
	 "parentRefs":["parent@docker"],
	 "tls":{"options":"modern@docker","certResolver":"le","domains":[{"main":"example.com","sans":["*.example.com"]}]},
	 "observability":{"accessLogs":true,"metrics":false,"tracing":true,"traceVerbosity":"minimal"},
	 "respondingTimeouts":{"readTimeout":"5s","writeTimeout":"10s"}
	}`

	var running, wantRouter map[string]interface{}
	if err := json.Unmarshal([]byte(reported), &running); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &wantRouter); err != nil {
		t.Fatal(err)
	}
	got, err := standaloneRouter(running, 0)
	if err != nil {
		t.Fatalf("standaloneRouter() = %v", err)
	}
	if gotRouter := routerJSON(t, got); !reflect.DeepEqual(gotRouter, wantRouter) {
		gotJSON, _ := json.MarshalIndent(gotRouter, "", " ")
		t.Errorf("copy =\n%s\nwant\n%s", gotJSON, want)
	}
	// The copy is built from a copy: the router Traefik reported is unchanged.
	if running["priorityStr"] != "40" || running["service"] != "app" {
		t.Errorf("the running router was changed: %v", running)
	}
}

// TestStandaloneRouterOnTraefiksDefaultTLSOptions covers a router with TLS and
// no options of its own. Traefik's API reports its options as "default", and
// Traefik keeps its default options under that name for every provider: named
// "default@docker", the copy would refer to options that do not exist, and
// Traefik would not build it ("unknown TLS options: default@docker").
func TestStandaloneRouterOnTraefiksDefaultTLSOptions(t *testing.T) {
	running := map[string]interface{}{
		"name": "app@file", "provider": "file", "rule": "Host(`app.example.com`)",
		"service": "app", "tls": map[string]interface{}{"options": "default"},
	}
	got, err := standaloneRouter(running, 0)
	if err != nil {
		t.Fatalf("standaloneRouter() = %v", err)
	}
	tlsConfig, _ := routerJSON(t, got)["tls"].(map[string]interface{})
	if tlsConfig["options"] != "default" {
		t.Errorf("tls = %v, want the options left as Traefik's default", tlsConfig)
	}
}
