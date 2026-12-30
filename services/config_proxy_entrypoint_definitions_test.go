package services

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

// Review finding 6: in Pangolin mode only assigned middlewares made here are
// served, so a middleware made here that only an entry point names
// (edge@http) was never defined, and Traefik turned off every router on that
// entry point. Its definition, and its chain members', are now served, still
// without taking a name Pangolin already uses.
func TestConfigProxyServesManagerMiddlewaresAnEntrypointNames(t *testing.T) {
	db := newTestDB(t)
	for _, statement := range []string{
		`INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints)
		 VALUES ('res-1', 'router-1', 'app.example.com', 'app-svc', 'org', 'site', 'active', 'websecure')`,
		`INSERT INTO middlewares (id, name, type, config) VALUES ('edge', 'Edge', 'chain', '{"middlewares":["inner"]}')`,
		`INSERT INTO middlewares (id, name, type, config) VALUES ('inner', 'Inner', 'headers', '{"customRequestHeaders":{"X-Edge":"1"}}')`,
		`INSERT INTO middlewares (id, name, type, config) VALUES ('taken', 'Taken', 'headers', '{"customRequestHeaders":{"X-Mine":"1"}}')`,
		`INSERT INTO middlewares (id, name, type, config) VALUES ('unused', 'Unused', 'headers', '{}')`,
		`INSERT INTO middlewares (id, name, type, config) VALUES ('7bca43905c566cee', 'lab-edge', 'headers', '{"customResponseHeaders":{"X-Lab-Edge":"1"}}')`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"http": map[string]interface{}{
			"routers": map[string]interface{}{"router-1": map[string]interface{}{
				"rule": "Host(`app.example.com`)", "service": "app-svc", "entryPoints": []string{"websecure"},
			}},
			"middlewares": map[string]interface{}{"taken": map[string]interface{}{"headers": map[string]interface{}{}}},
			"services": map[string]interface{}{"app-svc": map[string]interface{}{
				"loadBalancer": map[string]interface{}{"servers": []map[string]string{{"url": "http://10.0.0.1"}}},
			}},
		}})
	}))
	t.Cleanup(server.Close)
	cp := newProxyAt(t, db, newTestConfigManager(t), server.URL)
	cp.httpClient = server.Client()
	cp.SetEntrypointSource(func() *EntrypointSnapshot {
		// Traefik reports them missing: that is the failure being fixed.
		return &EntrypointSnapshot{Source: EntrypointSourceTraefikAPI, ReadAt: time.Now(), Entrypoints: []EntrypointInfo{
			{Name: "websecure", Middlewares: []EntrypointMiddleware{
				{Ref: "edge@http", Status: "missing"}, {Ref: "taken@http", Status: "enabled"}, {Ref: "crowdsec@file", Status: "enabled"},
				// Named as the person named it, not by its id: seen in the lab.
				{Ref: "lab-edge@http", Status: "missing"},
			}},
		}}
	})
	config, err := cp.GetMergedConfig(context.Background())
	if err != nil {
		t.Fatalf("GetMergedConfig() error = %v", err)
	}
	served := serveConfig(t, config)
	names := served.middlewareNames()
	for _, want := range []string{"edge", "inner"} {
		if !slices.Contains(names, want) {
			t.Errorf("served middlewares = %v, want %s defined", names, want)
		}
	}
	if !slices.Contains(names, "7bca43905c566cee") {
		t.Errorf("served middlewares = %v, want the middleware an entry point names by its name defined", names)
	}
	if got := served.chainReferences(t, "lab-edge"); !slices.Equal(got, []string{"7bca43905c566cee"}) {
		t.Errorf("lab-edge = %v, want a chain to the middleware's own name", got)
	}
	if slices.Contains(names, "unused") {
		t.Errorf("an unassigned middleware no entry point names was served: %v", names)
	}
	taken, _ := served.middlewares["taken"].(map[string]interface{})
	if headers, _ := taken["headers"].(map[string]interface{}); len(headers) != 0 {
		t.Errorf("Pangolin's own taken middleware was replaced: %v", taken)
	}
}
