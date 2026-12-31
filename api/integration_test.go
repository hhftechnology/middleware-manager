package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hhftechnology/middleware-manager/api"
	"github.com/hhftechnology/middleware-manager/app"
	"github.com/hhftechnology/middleware-manager/internal/testutil/fakeupstream"
)

// integrationClient bounds every request, so a hung route fails the test
// instead of stalling it.
var integrationClient = &http.Client{Timeout: 30 * time.Second}

// integrationAdminToken is the admin token the walk runs with. Every call
// sends it, as a script does; the sign-in routes are walked too.
const integrationAdminToken = "integration-admin-0123456789"

// call is one request of the integration walk. route is the pattern it
// exercises, as the route table names it; path and body may hold {name}
// placeholders that earlier calls filled in.
type call struct {
	route string
	path  string
	body  string
	want  int
	// before runs ahead of the request, for a call that needs the upstream
	// to have changed first.
	before func(t *testing.T, env *walkEnv)
	// keep reads what a later call needs out of this call's answer.
	keep func(t *testing.T, vars map[string]string, body []byte)
}

// walkEnv is what a call's before hook may change: the ids found so far, and
// whether Pangolin still serves the app and grafana resources.
type walkEnv struct {
	base    string
	vars    map[string]string
	dropped *atomic.Bool
}

// TestIntegrationEveryRoute boots the whole service against the fake upstream,
// waits for the first import from Pangolin, then calls every route in the
// table once, in an order where each call has what it needs, and finally
// cancels and expects a clean stop. A route added to the table and not to this
// walk fails the test, so the walk cannot fall behind the table.
func TestIntegrationEveryRoute(t *testing.T) {
	handler, err := fakeupstream.Handler(fakeupstream.Options{})
	if err != nil {
		t.Fatal(err)
	}
	var dropped atomic.Bool
	reduced := pangolinWithout(t, handler, "1-", "2-")
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if dropped.Load() && r.URL.Path == fakeupstream.PangolinPath+"/traefik-config" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(reduced)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer upstream.Close()

	dir := t.TempDir()
	staticConfig := filepath.Join(dir, "traefik", "traefik.yml")
	if err := os.MkdirAll(filepath.Dir(staticConfig), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(staticConfig, []byte("entryPoints:\n  web:\n    address: \":80\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The certificates root exists, as Traefik's mounted folder does: a
	// rollover is refused when the bundle Traefik reads cannot be written.
	if err := os.MkdirAll(filepath.Join(dir, "mtls"), 0o755); err != nil {
		t.Fatal(err)
	}
	settings := map[string]string{
		"DB_PATH":                    filepath.Join(dir, "mm.db"),
		"CONFIG_DIR":                 filepath.Join(dir, "config"),
		"TRAEFIK_CONF_DIR":           filepath.Join(dir, "conf"),
		"UI_PATH":                    filepath.Join(dir, "ui"),
		"MTLS_CERTS_ROOT":            filepath.Join(dir, "mtls"),
		"TRAEFIK_STATIC_CONFIG_PATH": staticConfig,
		"PANGOLIN_API_URL":           upstream.URL + fakeupstream.PangolinPath,
		"TRAEFIK_API_URL":            upstream.URL,
		"PLUGIN_CATALOGUE_URL":       upstream.URL + fakeupstream.CataloguePath,
		"ALLOW_LOCAL_DATA_SOURCES":   "true",
		"CHECK_INTERVAL_SECONDS":     "1",
		"LOG_LEVEL":                  "error",
		"ADMIN_TOKEN":                integrationAdminToken,
	}
	cfg := app.LoadConfig(func(key string) (string, bool) {
		v, ok := settings[key]
		return v, ok
	}, false)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	base := "http://" + listener.Addr().String()

	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	go func() { stopped <- app.Run(ctx, cfg, listener) }()

	vars := map[string]string{
		"upstream": upstream.URL,
		"static":   staticConfig,
	}
	waitForImport(t, base, vars)
	env := &walkEnv{base: base, vars: vars, dropped: &dropped}

	visited := map[string]bool{}
	for _, c := range walk() {
		visited[c.route] = true
		method, _, _ := strings.Cut(c.route, " ")
		path := fill(c.path, vars)
		t.Run(method+" "+path, func(t *testing.T) {
			if c.before != nil {
				c.before(t, env)
			}
			body := do(t, method, base+path, fill(c.body, vars))
			if body.status != c.want {
				t.Fatalf("%s %s = %d, want %d: %s", method, path, body.status, c.want, body.data)
			}
			if c.keep != nil {
				c.keep(t, vars, body.data)
			}
		})
	}

	var missing []string
	for _, r := range api.RouteTable() {
		route := r[0] + " " + r[1]
		if !visited[route] {
			missing = append(missing, route)
		}
		delete(visited, route)
	}
	sort.Strings(missing)
	for _, r := range missing {
		t.Errorf("route %s is not called by the integration walk", r)
	}
	for r := range visited {
		t.Errorf("the walk calls %s, which is not in the route table", r)
	}

	cancel()
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatalf("Run() after cancel = %v, want nil", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Run() did not return after cancel")
	}
	if resp, err := http.Get(base + "/health"); err == nil {
		resp.Body.Close()
		t.Error("the server still answers after Run returned")
	}
}

// walk lists the calls in order. Reads come before the writes that depend on
// them, and each thing created is removed by the end, so the walk also covers
// the delete routes on something that exists.
func walk() []call {
	ok, created := http.StatusOK, http.StatusCreated
	return []call{
		{route: "GET /health", path: "/health", want: ok},
		{route: "GET /ready", path: "/ready", want: ok},
		{route: "GET /api/auth/session", path: "/api/auth/session", want: ok},
		{route: "POST /api/auth/login", path: "/api/auth/login", body: `{"token":"` + integrationAdminToken + `"}`, want: ok},
		{route: "POST /api/auth/logout", path: "/api/auth/logout", want: ok},
		{route: "GET /api/version", path: "/api/version", want: ok},

		{route: "GET /api/resources/{id}", path: "/api/resources/{res}", want: ok},
		{route: "GET /api/traefik-config", path: "/api/traefik-config", want: ok, keep: hasRouter("1-app-router")},
		{route: "GET /api/v1/traefik-config", path: "/api/v1/traefik-config", want: ok, keep: hasRouter("1-app-router")},
		{route: "GET /api/traefik-config/status", path: "/api/traefik-config/status", want: ok},
		{route: "GET /api/v1/traefik-config/status", path: "/api/v1/traefik-config/status", want: ok},
		{route: "POST /api/traefik-config/invalidate", path: "/api/traefik-config/invalidate", want: ok},
		{route: "POST /api/v1/traefik-config/invalidate", path: "/api/v1/traefik-config/invalidate", want: ok},

		{route: "GET /api/traefik/data", path: "/api/traefik/data", want: ok},
		{route: "GET /api/traefik/entrypoints", path: "/api/traefik/entrypoints", want: ok},
		{route: "GET /api/traefik/middlewares", path: "/api/traefik/middlewares", want: ok},
		{route: "GET /api/traefik/overview", path: "/api/traefik/overview", want: ok},
		{route: "GET /api/traefik/routers", path: "/api/traefik/routers", want: ok},
		{route: "GET /api/traefik/services", path: "/api/traefik/services", want: ok},
		{route: "GET /api/traefik/version", path: "/api/traefik/version", want: ok},

		{route: "GET /api/datasource", path: "/api/datasource", want: ok},
		{route: "GET /api/datasource/active", path: "/api/datasource/active", want: ok},
		{route: "POST /api/datasource/{name}/test", path: "/api/datasource/pangolin/test", want: ok},
		{route: "PUT /api/datasource/{name}", path: "/api/datasource/traefik", body: `{"type":"traefik","url":"{upstream}"}`, want: ok},
		{route: "PUT /api/datasource/active", path: "/api/datasource/active", body: `{"name":"pangolin"}`, want: ok},

		{route: "GET /api/middlewares", path: "/api/middlewares", want: ok},
		{route: "POST /api/middlewares", path: "/api/middlewares", body: `{"name":"walk-headers","type":"headers","config":{"customRequestHeaders":{"X-Walk":"1"}}}`, want: created, keep: keepID("mw")},
		{route: "GET /api/middlewares/{id}", path: "/api/middlewares/{mw}", want: ok},
		{route: "PUT /api/middlewares/{id}", path: "/api/middlewares/{mw}", body: `{"name":"walk-headers","type":"headers","config":{"customRequestHeaders":{"X-Walk":"2"}}}`, want: ok},

		{route: "GET /api/services", path: "/api/services", want: ok},
		{route: "POST /api/services", path: "/api/services", body: `{"name":"walk-service","type":"loadBalancer","config":{"servers":[{"url":"http://10.0.0.1:80"}]}}`, want: created, keep: keepID("svc")},
		{route: "GET /api/services/{id}", path: "/api/services/{svc}", want: ok},
		{route: "PUT /api/services/{id}", path: "/api/services/{svc}", body: `{"name":"walk-service","type":"loadBalancer","config":{"servers":[{"url":"http://10.0.0.2:80"}]}}`, want: ok},

		// Read, and so cache, the configuration just before a change: the
		// change must not wait out the cache before Traefik is handed it.
		{route: "GET /api/v1/traefik-config", path: "/api/v1/traefik-config", want: ok},
		{route: "POST /api/resources/{id}/middlewares", path: "/api/resources/{res}/middlewares", body: `{"middleware_id":"{mw}","priority":100}`, want: ok},
		{route: "GET /api/v1/traefik-config", path: "/api/v1/traefik-config", want: ok, keep: routerUses("1-app-router", "mw")},
		{route: "POST /api/resources/{id}/middlewares/bulk", path: "/api/resources/{res}/middlewares/bulk", body: `{"middlewares":[{"middleware_id":"{mw}","priority":50}]}`, want: ok},
		{route: "DELETE /api/resources/{id}/middlewares/{middlewareId}", path: "/api/resources/{res}/middlewares/{mw}", want: ok},
		{route: "POST /api/browser-gateways/{gatewayId}/middlewares", path: "/api/browser-gateways/9/middlewares", body: `{"middleware_id":"{mw}","priority":100}`, want: ok,
			keep: gatewayChanged(3)},
		{route: "DELETE /api/browser-gateways/{gatewayId}/middlewares/{middlewareId}", path: "/api/browser-gateways/9/middlewares/{mw}", want: ok,
			keep: gatewayChanged(3)},
		{route: "POST /api/browser-gateways/{gatewayId}/external-middlewares", path: "/api/browser-gateways/9/external-middlewares", body: `{"middleware_name":"walk@file","priority":100}`, want: ok,
			keep: gatewayChanged(3)},
		{route: "DELETE /api/browser-gateways/{gatewayId}/external-middlewares/{name}", path: "/api/browser-gateways/9/external-middlewares/walk@file", want: ok,
			keep: gatewayChanged(3)},
		{route: "PUT /api/browser-gateways/{gatewayId}/mtls", path: "/api/browser-gateways/9/mtls", body: `{"mtls_enabled":false}`, want: ok},
		{route: "GET /api/resources/{id}/external-middlewares", path: "/api/resources/{res}/external-middlewares", want: ok},
		{route: "POST /api/resources/{id}/external-middlewares", path: "/api/resources/{res}/external-middlewares", body: `{"middleware_name":"walk@file","priority":100}`, want: ok},
		{route: "DELETE /api/resources/{id}/external-middlewares/{name}", path: "/api/resources/{res}/external-middlewares/walk@file", want: ok},
		{route: "POST /api/resources/{id}/service", path: "/api/resources/{res}/service", body: `{"service_id":"{svc}"}`, want: ok},
		{route: "GET /api/resources/{id}/service", path: "/api/resources/{res}/service", want: ok},
		{route: "DELETE /api/resources/{id}/service", path: "/api/resources/{res}/service", want: ok},

		{route: "PUT /api/resources/{id}/config/http", path: "/api/resources/{res}/config/http", body: `{"entrypoints":"websecure"}`, want: ok},
		{route: "PUT /api/resources/{id}/config/tls", path: "/api/resources/{res}/config/tls", body: `{"tls_domains":"app.example.com"}`, want: ok},
		{route: "PUT /api/resources/{id}/config/tcp", path: "/api/resources/{res}/config/tcp", body: `{"tcp_enabled":false}`, want: ok},
		{route: "PUT /api/resources/{id}/config/headers", path: "/api/resources/{res}/config/headers", body: `{"custom_headers":{"X-Walk":"1"}}`, want: ok},
		{route: "PUT /api/resources/{id}/config/priority", path: "/api/resources/{res}/config/priority", body: `{"router_priority":200}`, want: ok},
		{route: "PUT /api/resources/{id}/config/mtls", path: "/api/resources/{res}/config/mtls", body: `{"mtls_enabled":false}`, want: ok},
		{route: "PUT /api/resources/{id}/config/mtlswhitelist", path: "/api/resources/{res}/config/mtlswhitelist", body: `{"rules":[]}`, want: ok},
		{route: "PUT /api/resources/{id}/config/tls-hardening", path: "/api/resources/{res}/config/tls-hardening", body: `{"tls_hardening_enabled":true}`, want: ok},
		{route: "PUT /api/resources/{id}/config/secure-headers", path: "/api/resources/{res}/config/secure-headers", body: `{"secure_headers_enabled":true}`, want: ok},

		{route: "GET /api/security/config", path: "/api/security/config", want: ok},
		{route: "PUT /api/security/tls-hardening/enable", path: "/api/security/tls-hardening/enable", want: ok},
		{route: "PUT /api/security/tls-hardening/disable", path: "/api/security/tls-hardening/disable", want: ok},
		{route: "PUT /api/security/post-quantum-only/enable", path: "/api/security/post-quantum-only/enable", want: ok},
		{route: "PUT /api/security/post-quantum-only/disable", path: "/api/security/post-quantum-only/disable", want: ok},
		{route: "PUT /api/security/secure-headers/enable", path: "/api/security/secure-headers/enable", want: ok},
		{route: "PUT /api/security/secure-headers/config", path: "/api/security/secure-headers/config", body: `{"x_frame_options":"DENY"}`, want: ok},
		{route: "PUT /api/security/secure-headers/disable", path: "/api/security/secure-headers/disable", want: ok},
		{route: "POST /api/security/check-duplicates", path: "/api/security/check-duplicates", body: `{"name":"walk-headers"}`, want: ok},

		{route: "GET /api/mtls/config", path: "/api/mtls/config", want: ok},
		{route: "PUT /api/mtls/config/path", path: "/api/mtls/config/path", body: `{"certs_base_path":"certs"}`, want: ok},
		{route: "POST /api/mtls/ca", path: "/api/mtls/ca", body: `{"common_name":"Walk CA","validity_days":1}`, want: created},
		{route: "GET /api/mtls/clients", path: "/api/mtls/clients", want: ok},
		{route: "POST /api/mtls/clients", path: "/api/mtls/clients", body: `{"name":"laptop","p12_password":"walk-secret-pass","validity_days":1}`, want: created, keep: keepID("client")},
		{route: "GET /api/mtls/clients/{id}", path: "/api/mtls/clients/{client}", want: ok},
		{route: "GET /api/mtls/clients/{id}/download", path: "/api/mtls/clients/{client}/download", want: ok},
		{route: "PUT /api/mtls/clients/{id}/revoke", path: "/api/mtls/clients/{client}/revoke", want: ok},
		{route: "GET /api/mtls/revocation", path: "/api/mtls/revocation", want: ok},
		{route: "DELETE /api/mtls/clients/{id}", path: "/api/mtls/clients/{client}", want: ok},
		{route: "GET /api/mtls/crl", path: "/api/mtls/crl", want: ok},
		{route: "POST /api/mtls/ca/rollover", path: "/api/mtls/ca/rollover", body: `{"common_name":"Walk CA 2","validity_days":1,"overlap_days":1}`, want: ok, keep: keepField("previous_ca_fingerprint", "prevca")},
		{route: "POST /api/mtls/ca/end-overlap", path: "/api/mtls/ca/end-overlap", body: `{"previous_ca_fingerprint":"{prevca}"}`, want: ok},
		{route: "PUT /api/mtls/enable", path: "/api/mtls/enable", want: ok},
		{route: "GET /api/mtls/middleware/config", path: "/api/mtls/middleware/config", want: ok},
		{route: "PUT /api/mtls/middleware/config", path: "/api/mtls/middleware/config", body: `{"rules":"[]","reject_message":"Denied","refresh_interval":60}`, want: ok},
		{route: "GET /api/mtls/plugin/check", path: "/api/mtls/plugin/check", want: ok},
		{route: "PUT /api/mtls/disable", path: "/api/mtls/disable", want: ok},
		{route: "DELETE /api/mtls/ca", path: "/api/mtls/ca", want: ok},
		{route: "POST /api/mtls/ca/cleanup", path: "/api/mtls/ca/cleanup", want: ok},

		{route: "GET /api/plugins/catalogue", path: "/api/plugins/catalogue", want: ok, keep: catalogueHas("rewritebody", "geoblock", "badger")},
		{route: "GET /api/plugins/configpath", path: "/api/plugins/configpath", want: ok},
		{route: "PUT /api/plugins/configpath", path: "/api/plugins/configpath", body: `{"path":"{static}"}`, want: ok},
		{route: "POST /api/plugins/install", path: "/api/plugins/install", body: `{"moduleName":"github.com/example/rewritebody","version":"v1.2.0"}`, want: ok},
		{route: "GET /api/plugins", path: "/api/plugins", want: ok},
		{route: "GET /api/plugins/updates", path: "/api/plugins/updates", want: ok},
		{route: "GET /api/plugins/{name}/usage", path: "/api/plugins/rewritebody/usage", want: ok},
		{route: "DELETE /api/plugins/remove", path: "/api/plugins/remove", body: `{"moduleName":"github.com/example/rewritebody"}`, want: ok},

		{route: "DELETE /api/middlewares/{id}", path: "/api/middlewares/{mw}", want: ok},
		{route: "DELETE /api/services/{id}", path: "/api/services/{svc}", want: ok},
		{route: "POST /api/resources/bulk-delete-disabled", path: "/api/resources/bulk-delete-disabled", body: `{"ids":["{res2}"]}`, want: ok, before: dropFromPangolin},
		{route: "DELETE /api/resources/{id}", path: "/api/resources/{res}", want: ok},
		{route: "GET /api/resources", path: "/api/resources", want: ok},
	}
}

// dropFromPangolin removes the app and grafana routers from what Pangolin
// serves and waits until the next import has marked both resources disabled,
// which is the only state they can be deleted in.
func dropFromPangolin(t *testing.T, env *walkEnv) {
	t.Helper()
	env.dropped.Store(true)
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		disabled := 0
		for _, id := range []string{env.vars["res"], env.vars["res2"]} {
			got := do(t, http.MethodGet, env.base+"/api/resources/"+id, "")
			var resource struct {
				Status string `json:"status"`
			}
			if got.status == http.StatusOK && json.Unmarshal(got.data, &resource) == nil && resource.Status == "disabled" {
				disabled++
			}
		}
		if disabled == 2 {
			return
		}
	}
	t.Fatal("the resources dropped from Pangolin were not marked disabled in time")
}

// pangolinWithout returns the Pangolin fixture without the HTTP routers whose
// names start with one of prefixes.
func pangolinWithout(t *testing.T, handler http.Handler, prefixes ...string) []byte {
	t.Helper()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, fakeupstream.PangolinPath+"/traefik-config", nil))
	var config map[string]map[string]map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &config); err != nil {
		t.Fatalf("decode the pangolin fixture: %v", err)
	}
	for name := range config["http"]["routers"] {
		for _, prefix := range prefixes {
			if strings.HasPrefix(name, prefix) {
				delete(config["http"]["routers"], name)
			}
		}
	}
	reduced, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	return reduced
}

// waitForImport polls the resource list until the first import from the fake
// Pangolin has landed, then keeps the ids of two of its resources. The import
// runs on its own goroutine, so there is no event to wait on; the deadline
// bounds a broken import instead of a sleep guessing at its length.
func waitForImport(t *testing.T, base string, vars map[string]string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		got := do(t, http.MethodGet, base+"/api/resources", "")
		var resources []struct {
			ID   string `json:"id"`
			Host string `json:"host"`
		}
		if got.status != http.StatusOK || json.Unmarshal(got.data, &resources) != nil {
			continue
		}
		for _, r := range resources {
			switch r.Host {
			case "app.example.com":
				vars["res"] = r.ID
			case "grafana.example.com":
				vars["res2"] = r.ID
			}
		}
		if vars["res"] != "" && vars["res2"] != "" {
			return
		}
	}
	t.Fatal("the resources from the fake Pangolin were not imported in time")
}

type answer struct {
	status int
	data   []byte
}

func do(t *testing.T, method, url, body string) answer {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+integrationAdminToken)
	resp, err := integrationClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s %s: %v", method, url, err)
	}
	return answer{status: resp.StatusCode, data: data}
}

// fill replaces each {name} in s that vars knows. A placeholder vars does not
// know is left as it is, so a route pattern's own {id} is never mistaken for
// one.
func fill(s string, vars map[string]string) string {
	for name, value := range vars {
		s = strings.ReplaceAll(s, "{"+name+"}", value)
	}
	return s
}

func keepID(name string) func(*testing.T, map[string]string, []byte) {
	return func(t *testing.T, vars map[string]string, body []byte) {
		t.Helper()
		var created struct {
			ID json.RawMessage `json:"id"`
		}
		if err := json.Unmarshal(body, &created); err != nil || len(created.ID) == 0 {
			t.Fatalf("the answer has no id: %s", body)
		}
		vars[name] = strings.Trim(string(created.ID), `"`)
	}
}

// keepField saves a string field of the answer as vars[name].
func keepField(field, name string) func(*testing.T, map[string]string, []byte) {
	return func(t *testing.T, vars map[string]string, body []byte) {
		t.Helper()
		var answer map[string]any
		if err := json.Unmarshal(body, &answer); err != nil {
			t.Fatalf("the answer is not JSON: %s", body)
		}
		value, _ := answer[field].(string)
		if value == "" {
			t.Fatalf("the answer has no %s: %s", field, body)
		}
		vars[name] = value
	}
}

func hasRouter(name string) func(*testing.T, map[string]string, []byte) {
	return func(t *testing.T, _ map[string]string, body []byte) {
		t.Helper()
		var config struct {
			HTTP struct {
				Routers map[string]json.RawMessage `json:"routers"`
			} `json:"http"`
		}
		if err := json.Unmarshal(body, &config); err != nil {
			t.Fatalf("the configuration is not JSON: %v", err)
		}
		if _, ok := config.HTTP.Routers[name]; !ok {
			t.Errorf("the configuration has no router %s", name)
		}
	}
}

// routerUses checks that a router in the configuration carries the
// middleware whose id an earlier call kept under name.
func routerUses(router, name string) func(*testing.T, map[string]string, []byte) {
	return func(t *testing.T, vars map[string]string, body []byte) {
		t.Helper()
		var config struct {
			HTTP struct {
				Routers map[string]struct {
					Middlewares []string `json:"middlewares"`
				} `json:"routers"`
			} `json:"http"`
		}
		if err := json.Unmarshal(body, &config); err != nil {
			t.Fatalf("the configuration is not JSON: %v", err)
		}
		got := config.HTTP.Routers[router].Middlewares
		if !slices.Contains(got, vars[name]+"@http") && !slices.Contains(got, vars[name]) {
			t.Errorf("router %s has middlewares %v, want %s among them", router, got, vars[name])
		}
	}
}

func catalogueHas(names ...string) func(*testing.T, map[string]string, []byte) {
	return func(t *testing.T, _ map[string]string, body []byte) {
		t.Helper()
		var plugins []struct {
			Name string `json:"name"`
		}
		if err := json.NewDecoder(bytes.NewReader(body)).Decode(&plugins); err != nil {
			t.Fatalf("the catalogue is not a list: %s", body)
		}
		got := make([]string, 0, len(plugins))
		for _, p := range plugins {
			got = append(got, p.Name)
		}
		if strings.Join(got, ",") != strings.Join(names, ",") {
			t.Errorf("catalogue = %v, want %v", got, names)
		}
	}
}

// gatewayChanged checks a browser gateway answer changed n routers.
func gatewayChanged(n int) func(*testing.T, map[string]string, []byte) {
	return func(t *testing.T, _ map[string]string, body []byte) {
		t.Helper()
		var answer struct {
			Changed []json.RawMessage `json:"changed"`
		}
		if err := json.Unmarshal(body, &answer); err != nil || len(answer.Changed) != n {
			t.Fatalf("gateway change = %s (%v), want %d routers changed", body, err, n)
		}
	}
}
