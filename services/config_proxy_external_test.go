package services

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/internal/testutil/faultdb"
)

// externalProxySetup seeds one resource with a middleware this service owns
// and two that Traefik's other providers own, and serves an upstream router
// that already carries middlewares of its own.
func externalProxySetup(t *testing.T) (*database.DB, *httptest.Server) {
	t.Helper()
	db := newTestDB(t)
	statements := []string{
		`INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints)
		 VALUES ('res-1', 'router-1', 'app.example.com', 'app-svc', 'org', 'site', 'active', 'websecure')`,
		`INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints)
		 VALUES ('res-2', 'router-2', 'other.example.com', 'app-svc', 'org', 'site', 'active', 'websecure')`,
		`INSERT INTO middlewares (id, name, type, config) VALUES ('allow-list', 'Allow List', 'ipAllowList', '{"sourceRange":["10.0.0.0/8"]}')`,
		`INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES ('res-1', 'allow-list', 100)`,
		`INSERT INTO resource_external_middlewares (resource_id, middleware_name, priority) VALUES ('res-1', 'crowdsec@file', 150)`,
		`INSERT INTO resource_external_middlewares (resource_id, middleware_name, priority) VALUES ('res-1', 'auth@docker', 50)`,
		`INSERT INTO resource_external_middlewares (resource_id, middleware_name, priority) VALUES ('res-2', 'only-other@file', 100)`,
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	router := func(host string, middlewares ...string) map[string]interface{} {
		return map[string]interface{}{
			"rule": "Host(`" + host + "`)", "service": "app-svc",
			"entryPoints": []string{"websecure"}, "middlewares": middlewares,
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"http": map[string]interface{}{
			"routers": map[string]interface{}{
				"router-1": router("app.example.com", "auth@docker", "pangolin-badger"),
				"router-2": router("other.example.com"),
			},
			"services": map[string]interface{}{"app-svc": map[string]interface{}{
				"loadBalancer": map[string]interface{}{"servers": []map[string]string{{"url": "http://10.0.0.1"}}},
			}},
		}})
	}))
	t.Cleanup(server.Close)
	return db, server
}

// TestConfigProxyAttachesNativeMiddlewares checks that a middleware another
// Traefik provider declares, attached by name, reaches the router in priority
// order among this service's own, ahead of what the upstream router carried,
// and only on the resource it was attached to.
func TestConfigProxyAttachesNativeMiddlewares(t *testing.T) {
	db, server := externalProxySetup(t)
	cp := NewConfigProxy(db, newTestConfigManager(t), server.URL)
	cp.httpClient = server.Client()

	config, err := cp.GetMergedConfig(context.Background())
	if err != nil {
		t.Fatalf("GetMergedConfig() error = %v", err)
	}
	served := serveConfig(t, config)

	want := map[string][]string{
		"router-1": {"crowdsec@file", "allow-list", "auth@docker", "pangolin-badger"},
		"router-2": {"only-other@file"},
	}
	for router, wantRefs := range want {
		got := served.routerMiddlewares(t, router)
		if strings.Join(got, ",") != strings.Join(wantRefs, ",") {
			t.Errorf("%s middlewares = %v, want %v", router, got, wantRefs)
		}
	}
	for _, native := range []string{"crowdsec@file", "auth@docker", "only-other@file"} {
		if _, declared := served.middlewares[native]; declared {
			t.Errorf("%s belongs to another provider and must not be declared here", native)
		}
	}
}

// TestConfigProxyRefusesAnIncompleteNativeList covers the fail-closed read of
// attached native middlewares: a read that stops partway, or a row that cannot
// be read, must not produce a router missing the middleware that may be its
// allowlist.
func TestConfigProxyRefusesAnIncompleteNativeList(t *testing.T) {
	tests := []struct {
		name    string
		fault   func(*faultdb.Faults)
		wantErr string
	}{
		{"read stops after one row", func(f *faultdb.Faults) { f.BreakRows("FROM resource_external_middlewares", 1) }, "failed to read external middlewares"},
		{"a row cannot be read", func(f *faultdb.Faults) { f.NullRow("FROM resource_external_middlewares", 0) }, "failed to scan external middleware"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, server := externalProxySetup(t)
			faulty, faults := faultdb.Wrap(t, db)
			tt.fault(faults)
			cp := NewConfigProxy(faulty, newTestConfigManager(t), server.URL)
			cp.httpClient = server.Client()

			if _, err := cp.fetchResourceData(); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("fetchResourceData() error = %v, want %q", err, tt.wantErr)
			}
			if config, err := cp.GetMergedConfig(context.Background()); err == nil {
				t.Fatalf("GetMergedConfig() served %#v from an incomplete read", config)
			}
		})
	}
}
