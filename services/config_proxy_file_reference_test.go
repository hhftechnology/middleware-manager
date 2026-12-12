package services

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// TestConfigProxyWarnsAboutFileReferencesToItsOwnMiddlewares checks that a
// chain member typed as "<one of ours>@file" is reported on the status
// endpoint while file output is off, because Traefik then serves that
// middleware as "@http" and drops the router that uses the chain. The served
// configuration keeps the reference exactly as written: the name could belong
// to a file provider the operator runs.
func TestConfigProxyWarnsAboutFileReferencesToItsOwnMiddlewares(t *testing.T) {
	tests := []struct {
		name       string
		refs       string
		served     string // the chain as served, when sanitising changes it
		fileOutput bool
		want       []ProxyWarning
	}{
		{
			name: "our middleware on the file provider",
			refs: `["rate-limit@file"]`,
			want: []ProxyWarning{{Middleware: "edge-chain", Code: warnFileReference}},
		},
		{
			name:   "found by its display name",
			refs:   `["Rate Limit@file"]`,
			served: `["Rate-Limit@file"]`,
			want:   []ProxyWarning{{Middleware: "edge-chain", Code: warnFileReference}},
		},
		{
			name: "each such member once, in the chain's order",
			refs: `["rate-limit@file","headers@file","rate-limit@file"]`,
			want: []ProxyWarning{
				{Middleware: "edge-chain", Code: warnFileReference},
				{Middleware: "edge-chain", Code: warnFileReference},
			},
		},
		{name: "file output on", refs: `["rate-limit@file"]`, fileOutput: true},
		{name: "another provider's middleware", refs: `["chain-internal@file"]`},
		{name: "our middleware without a provider", refs: `["rate-limit"]`},
		{name: "our middleware on this provider", refs: `["rate-limit@http"]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cp, routerID := newChainProxy(t, tt.refs)
			cp.SetFileConfigEnabled(tt.fileOutput)

			config, err := cp.GetMergedConfig(context.Background())
			if err != nil {
				t.Fatalf("GetMergedConfig() error = %v", err)
			}

			sc := serveConfig(t, config)
			served, _ := json.Marshal(sc.chainReferences(t, "edge-chain"))
			wantServed := tt.refs
			if tt.served != "" {
				wantServed = tt.served
			}
			if string(served) != wantServed {
				t.Errorf("served chain = %s, want %s", served, wantServed)
			}
			if mws := sc.routerMiddlewares(t, routerID); len(mws) != 1 || mws[0] != "edge-chain" {
				t.Errorf("router middlewares = %v, want only the chain", mws)
			}

			got := cp.Warnings()
			for i := range got {
				if got[i].Code == warnFileReference && !strings.Contains(got[i].Message, "@http") {
					t.Errorf("warning %q does not say where the middleware is served", got[i].Message)
				}
				got[i].Message = ""
			}
			if len(got) == 0 {
				got = nil
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Warnings() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// newChainProxy returns a proxy over one resource that uses the chain
// edge-chain, whose members are refs, beside the middlewares rate-limit and
// headers this service also holds.
func newChainProxy(t *testing.T, refs string) (*ConfigProxy, string) {
	t.Helper()
	db := newTestDB(t)
	const routerID = "router-1"
	if _, err := db.Exec(
		`INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints)
		 VALUES ('res-1', ?, 'app.example.com', 'app-svc', 'org', 'site', 'active', 'websecure')`, routerID,
	); err != nil {
		t.Fatalf("insert resource: %v", err)
	}
	for _, mw := range []struct{ id, name, typ, config string }{
		{"edge-chain", "Edge Chain", "chain", `{"middlewares":` + refs + `}`},
		{"rate-limit", "Rate Limit", "rateLimit", `{"average":100}`},
		{"headers", "Headers", "headers", `{"frameDeny":true}`},
	} {
		if _, err := db.Exec(`INSERT INTO middlewares (id, name, type, config) VALUES (?, ?, ?, ?)`,
			mw.id, mw.name, mw.typ, mw.config); err != nil {
			t.Fatalf("insert middleware %s: %v", mw.id, err)
		}
	}
	if _, err := db.Exec(`INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES ('res-1', 'edge-chain', 100)`); err != nil {
		t.Fatalf("assign chain: %v", err)
	}

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"http": map[string]interface{}{
				"routers": map[string]interface{}{
					routerID: map[string]interface{}{"rule": "Host(`app.example.com`)", "service": "app-svc", "entryPoints": []string{"websecure"}},
				},
				"services": map[string]interface{}{
					"app-svc": map[string]interface{}{"loadBalancer": map[string]interface{}{"servers": []map[string]string{{"url": "http://10.0.0.1:80"}}}},
				},
			},
		})
	}))
	t.Cleanup(upstream.Close)

	cp := NewConfigProxy(db, newTestConfigManager(t), upstream.URL)
	cp.httpClient = upstream.Client()
	return cp, routerID
}
