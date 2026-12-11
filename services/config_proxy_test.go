package services

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"
)

func TestConfigProxyCachesAndInvalidates(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)

	var hits int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"http": map[string]interface{}{
				"middlewares": map[string]interface{}{},
				"routers":     map[string]interface{}{},
				"services":    map[string]interface{}{},
			},
		})
	}))
	defer server.Close()

	cp := NewConfigProxy(db, cm, server.URL)
	cp.httpClient = server.Client()

	if _, err := cp.GetMergedConfig(); err != nil {
		t.Fatalf("first fetch failed: %v", err)
	}
	if hits != 1 {
		t.Fatalf("expected first call to hit server once, got %d", hits)
	}

	// Cached path should not hit server again.
	if _, err := cp.GetMergedConfig(); err != nil {
		t.Fatalf("cached fetch failed: %v", err)
	}
	if hits != 1 {
		t.Fatalf("expected cached call to avoid server, hits=%d", hits)
	}

	cp.InvalidateCache()
	if _, err := cp.GetMergedConfig(); err != nil {
		t.Fatalf("post-invalidate fetch failed: %v", err)
	}
	if hits != 2 {
		t.Fatalf("expected cache invalidation to refetch, hits=%d", hits)
	}
}

func TestConfigProxyPreservesServersTransports(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"http": map[string]interface{}{
				"middlewares": map[string]interface{}{},
				"routers":     map[string]interface{}{},
				"services": map[string]interface{}{
					"14-example-service": map[string]interface{}{
						"loadBalancer": map[string]interface{}{
							"servers": []map[string]interface{}{
								{"url": "https://10.0.0.1:12345"},
							},
							"serversTransport": "14-transport",
						},
					},
				},
				"serversTransports": map[string]interface{}{
					"14-transport": map[string]interface{}{
						"serverName":         "example.com",
						"insecureSkipVerify": true,
					},
				},
			},
		})
	}))
	defer server.Close()

	cp := NewConfigProxy(db, cm, server.URL)
	cp.httpClient = server.Client()

	config, err := cp.GetMergedConfig()
	if err != nil {
		t.Fatalf("GetMergedConfig() error = %v", err)
	}

	if config.HTTP == nil {
		t.Fatal("config.HTTP is nil")
	}

	transportRaw, exists := config.HTTP.ServersTransports["14-transport"]
	if !exists {
		t.Fatalf("serversTransport %q was not preserved", "14-transport")
	}

	transport, ok := transportRaw.(map[string]interface{})
	if !ok {
		t.Fatalf("serversTransport has type %T, want map[string]interface{}", transportRaw)
	}

	if got, ok := transport["serverName"].(string); !ok || got != "example.com" {
		t.Fatalf("serverName = %#v, want %q", transport["serverName"], "example.com")
	}
	if got, ok := transport["insecureSkipVerify"].(bool); !ok || !got {
		t.Fatalf("insecureSkipVerify = %#v, want true", transport["insecureSkipVerify"])
	}

	serviceRaw, exists := config.HTTP.Services["14-example-service"]
	if !exists {
		t.Fatalf("service %q not found", "14-example-service")
	}
	service, ok := serviceRaw.(map[string]interface{})
	if !ok {
		t.Fatalf("service has type %T, want map[string]interface{}", serviceRaw)
	}

	loadBalancerRaw, exists := service["loadBalancer"]
	if !exists {
		t.Fatalf("service %q missing loadBalancer", "14-example-service")
	}
	loadBalancer, ok := loadBalancerRaw.(map[string]interface{})
	if !ok {
		t.Fatalf("loadBalancer has type %T, want map[string]interface{}", loadBalancerRaw)
	}

	if got, ok := loadBalancer["serversTransport"].(string); !ok || got != "14-transport" {
		t.Fatalf("loadBalancer.serversTransport = %#v, want %q", loadBalancer["serversTransport"], "14-transport")
	}
}

func TestConfigGeneratorWritesConfigFile(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)
	confDir := t.TempDir()

	generator := NewConfigGenerator(db, confDir, cm, true)
	if err := generator.generateConfig(); err != nil {
		t.Fatalf("generateConfig failed: %v", err)
	}

	if _, err := os.Stat(filepath.Join(confDir, "resource-overrides.yml")); err != nil {
		t.Fatalf("expected config file to be written: %v", err)
	}

	// Subsequent generation with no changes should be a no-op but still succeed.
	time.Sleep(10 * time.Millisecond)
	if err := generator.generateConfig(); err != nil {
		t.Fatalf("second generateConfig failed: %v", err)
	}
}

// TestConfigProxyAppliesAssignedService covers the link between a resource and
// the custom service assigned to it. applyResourceOverrides points the
// resource's router at the service id, so the service's definition has to be
// in the same config: a router naming a service Traefik does not know is
// dropped, which took the resource offline rather than sending it somewhere
// else, and nothing in the config said why.
func TestConfigProxyAppliesAssignedService(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)

	const (
		resourceID = "res-1"
		routerID   = "router-1"
		serviceID  = "svc-custom"
		otherSvcID = "svc-unassigned"
	)

	if _, err := db.Exec(
		`INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints)
		 VALUES (?, ?, ?, ?, ?, ?, 'active', 'websecure')`,
		resourceID, routerID, "app.example.com", "pangolin-svc", "org", "site",
	); err != nil {
		t.Fatalf("insert resource: %v", err)
	}
	for _, svc := range []struct{ id, name string }{{serviceID, "Custom LB"}, {otherSvcID, "Unassigned"}} {
		if _, err := db.Exec(
			`INSERT INTO services (id, name, type, config, status) VALUES (?, ?, 'loadBalancer', ?, 'active')`,
			svc.id, svc.name, `{"servers":[{"url":"http://10.0.0.5:8080"}]}`,
		); err != nil {
			t.Fatalf("insert service %s: %v", svc.id, err)
		}
	}
	if _, err := db.Exec(
		`INSERT INTO resource_services (resource_id, service_id) VALUES (?, ?)`,
		resourceID, serviceID,
	); err != nil {
		t.Fatalf("insert resource_services: %v", err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"http": map[string]interface{}{
				"middlewares": map[string]interface{}{},
				"routers": map[string]interface{}{
					routerID: map[string]interface{}{
						"rule":        "Host(`app.example.com`)",
						"service":     "pangolin-svc",
						"entryPoints": []string{"websecure"},
					},
				},
				"services": map[string]interface{}{
					"pangolin-svc": map[string]interface{}{
						"loadBalancer": map[string]interface{}{
							"servers": []map[string]string{{"url": "http://10.0.0.1:80"}},
						},
					},
				},
			},
		})
	}))
	defer server.Close()

	cp := NewConfigProxy(db, cm, server.URL)
	cp.httpClient = server.Client()

	config, err := cp.GetMergedConfig()
	if err != nil {
		t.Fatalf("GetMergedConfig() error = %v", err)
	}

	// normalizeRouterOrder rewrites each router into an OrderedRouter so the
	// emitted JSON matches the upstream field order.
	router, ok := config.HTTP.Routers[routerID].(*OrderedRouter)
	if !ok {
		t.Fatalf("router %q missing from the merged config, got %#v", routerID, config.HTTP.Routers)
	}
	if router.Service != serviceID {
		t.Fatalf("router service = %q, want %q", router.Service, serviceID)
	}

	svc, ok := config.HTTP.Services[serviceID]
	if !ok {
		t.Fatalf("the router points at service %q but its definition is absent; services present: %v", serviceID, serviceKeys(config))
	}
	entry, ok := svc.(map[string]interface{})
	if !ok {
		t.Fatalf("service %q = %#v, want a map keyed by service type", serviceID, svc)
	}
	if _, ok := entry["loadBalancer"]; !ok {
		t.Errorf("service %q = %#v, want a loadBalancer entry", serviceID, entry)
	}

	if _, ok := config.HTTP.Services[otherSvcID]; ok {
		t.Errorf("service %q is assigned to no resource and must not be written into the config", otherSvcID)
	}
	if _, ok := config.HTTP.Services["pangolin-svc"]; !ok {
		t.Error("the upstream service definition was dropped from the merged config")
	}
}

// serviceKeys lists the HTTP service names in a merged config, for failure
// messages that say what was there instead.
func serviceKeys(config *ProxiedTraefikConfig) []string {
	keys := make([]string, 0, len(config.HTTP.Services))
	for k := range config.HTTP.Services {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// TestConfigProxyFailsClosedOnUnreadableAssignments covers what happens when
// the external middleware assignments cannot be read. Emitting the config
// anyway would publish routers with some of their middlewares missing, and a
// dropped middleware is often the one enforcing an allowlist or an auth step,
// so the merge fails and the caller serves the last good config instead.
func TestConfigProxyFailsClosedOnUnreadableAssignments(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)

	if _, err := db.Exec(
		`INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status)
		 VALUES ('res-1', 'router-1', 'app.example.com', 'svc', 'org', 'site', 'active')`,
	); err != nil {
		t.Fatalf("insert resource: %v", err)
	}
	if _, err := db.Exec(`DROP TABLE resource_external_middlewares`); err != nil {
		t.Fatalf("drop resource_external_middlewares: %v", err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"http": map[string]interface{}{
				"middlewares": map[string]interface{}{},
				"routers":     map[string]interface{}{},
				"services":    map[string]interface{}{},
			},
		})
	}))
	defer server.Close()

	cp := NewConfigProxy(db, cm, server.URL)
	cp.httpClient = server.Client()

	if _, err := cp.fetchResourceData(); err == nil {
		t.Fatal("fetchResourceData() error = nil, want an error when the assignments cannot be read")
	}

	config, err := cp.GetMergedConfig()
	if err == nil {
		t.Fatalf("GetMergedConfig() error = nil, want an error; it returned %#v", config)
	}
}

// TestFindMatchingRouterIsDeterministic covers issue #113. Two routers can
// name the same host: the main one and the redirect that sends plain traffic
// to it, and in some installs more than that. The selection used to range over
// the router map and return the first acceptable match, so Go's randomised map
// iteration decided which router an override was applied to, and the answer
// changed between reads of the same data.
func TestFindMatchingRouterIsDeterministic(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)
	cp := NewConfigProxy(db, cm, "http://127.0.0.1:1")

	routers := map[string]interface{}{
		"app-redirect": map[string]interface{}{
			"rule":        "Host(`app.example.com`)",
			"entryPoints": []interface{}{"web"},
		},
		"app-secure": map[string]interface{}{
			"rule":        "Host(`app.example.com`)",
			"entryPoints": []interface{}{"websecure"},
		},
		"app-api": map[string]interface{}{
			"rule":        "Host(`app.example.com`) && PathPrefix(`/api`)",
			"entryPoints": []interface{}{"websecure"},
		},
		"other": map[string]interface{}{
			"rule":        "Host(`other.example.com`)",
			"entryPoints": []interface{}{"websecure"},
		},
	}

	// The most specific secure router wins: an override written for
	// Host && PathPrefix was meant for the narrower route.
	wantName := "app-api"

	for i := 0; i < 1000; i++ {
		name, router := cp.findMatchingRouter(routers, "app.example.com")
		if name != wantName {
			t.Fatalf("call %d: findMatchingRouter() = %q, want %q; the selection depends on map order", i, name, wantName)
		}
		if router == nil {
			t.Fatalf("call %d: router is nil", i)
		}
	}

	if name, _ := cp.findMatchingRouter(routers, "absent.example.com"); name != "" {
		t.Errorf("findMatchingRouter() = %q for an unknown host, want no match", name)
	}
}

// TestFindMatchingRouterRanking records the order the kinds of router are
// preferred in, so a change to it is a deliberate one.
func TestFindMatchingRouterRanking(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)
	cp := NewConfigProxy(db, cm, "http://127.0.0.1:1")

	secure := map[string]interface{}{"rule": "Host(`a.example.com`)", "entryPoints": []interface{}{"websecure"}}
	plain := map[string]interface{}{"rule": "Host(`a.example.com`)", "entryPoints": []interface{}{"web"}}

	tests := []struct {
		name    string
		routers map[string]interface{}
		want    string
	}{
		{
			name:    "a secure main router beats a plain one",
			routers: map[string]interface{}{"zzz-main": secure, "aaa-plain": plain},
			want:    "zzz-main",
		},
		{
			name:    "a main router beats a redirect",
			routers: map[string]interface{}{"aaa-redirect": secure, "zzz-main": plain},
			want:    "zzz-main",
		},
		{
			name:    "a redirect is used when it is all there is",
			routers: map[string]interface{}{"aaa-redirect": secure},
			want:    "aaa-redirect",
		},
		{
			name:    "the name settles an exact tie",
			routers: map[string]interface{}{"bbb": secure, "aaa": secure},
			want:    "aaa",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Repeated because a wrong answer here would otherwise show up
			// only on the run where the map happened to iterate the other way.
			for i := 0; i < 100; i++ {
				if got, _ := cp.findMatchingRouter(tt.routers, "a.example.com"); got != tt.want {
					t.Fatalf("call %d: findMatchingRouter() = %q, want %q", i, got, tt.want)
				}
			}
		})
	}
}

// TestGetMergedConfigIsByteIdentical is the end-to-end form of the same
// guarantee: Traefik polls this endpoint, so a config that differs between
// identical reads makes Traefik reload routes that did not change.
func TestGetMergedConfigIsByteIdentical(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)

	if _, err := db.Exec(
		`INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints, router_priority)
		 VALUES ('res-1', '', 'app.example.com', 'svc', 'org', 'site', 'active', 'websecure', 150)`,
	); err != nil {
		t.Fatalf("insert resource: %v", err)
	}
	for i, name := range []string{"Allow List", "Secure Headers", "Rate Limit"} {
		if _, err := db.Exec(
			`INSERT INTO middlewares (id, name, type, config) VALUES (?, ?, 'headers', '{"customRequestHeaders":{}}')`,
			fmt.Sprintf("mw-%d", i), name,
		); err != nil {
			t.Fatalf("insert middleware: %v", err)
		}
		if _, err := db.Exec(
			`INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES ('res-1', ?, ?)`,
			fmt.Sprintf("mw-%d", i), 100-i,
		); err != nil {
			t.Fatalf("insert assignment: %v", err)
		}
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"http": map[string]interface{}{
				"middlewares": map[string]interface{}{},
				"routers": map[string]interface{}{
					"app-secure":   map[string]interface{}{"rule": "Host(`app.example.com`)", "service": "svc", "entryPoints": []string{"websecure"}},
					"app-redirect": map[string]interface{}{"rule": "Host(`app.example.com`)", "service": "svc", "entryPoints": []string{"web"}},
				},
				"services": map[string]interface{}{
					"svc": map[string]interface{}{"loadBalancer": map[string]interface{}{"servers": []map[string]string{{"url": "http://10.0.0.1:80"}}}},
				},
			},
		})
	}))
	defer server.Close()

	cp := NewConfigProxy(db, cm, server.URL)
	cp.httpClient = server.Client()

	var first []byte
	for i := 0; i < 50; i++ {
		cp.InvalidateCache()
		config, err := cp.GetMergedConfig()
		if err != nil {
			t.Fatalf("call %d: GetMergedConfig() error = %v", i, err)
		}
		encoded, err := json.Marshal(config)
		if err != nil {
			t.Fatalf("call %d: marshal: %v", i, err)
		}
		if first == nil {
			first = encoded
			continue
		}
		if !bytes.Equal(first, encoded) {
			t.Fatalf("call %d differs from the first read.\nfirst: %s\nnow:   %s", i, first, encoded)
		}
	}
}

// TestGetMergedConfigStandaloneTraefik covers issue #107: with the Traefik data
// source active there is no Pangolin to ask, and every poll of the config
// endpoint used to answer 500 because the proxy fetched Pangolin regardless.
func TestGetMergedConfigStandaloneTraefik(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)

	const middlewareID = "mw-crowdsec"

	if _, err := db.Exec(
		`INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints, source_type)
		 VALUES ('res-1', 'whoami@docker', 'app.example.com', 'whoami@docker', 'org', 'site', 'active', 'websecure', 'traefik')`,
	); err != nil {
		t.Fatalf("insert resource: %v", err)
	}
	if _, err := db.Exec(
		`INSERT INTO middlewares (id, name, type, config) VALUES (?, 'Crowdsec Bouncer', 'plugin', ?)`,
		middlewareID, `{"bouncer":{"enabled":"true"}}`,
	); err != nil {
		t.Fatalf("insert middleware: %v", err)
	}
	if _, err := db.Exec(
		`INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES ('res-1', ?, 100)`,
		middlewareID,
	); err != nil {
		t.Fatalf("insert resource_middlewares: %v", err)
	}

	// Stands in for Pangolin. Reaching it at all is the defect.
	var pangolinHits int
	pangolin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pangolinHits++
		http.Error(w, "pangolin is not part of this deployment", http.StatusBadGateway)
	}))
	defer pangolin.Close()

	cp := NewConfigProxy(db, cm, pangolin.URL)
	cp.httpClient = pangolin.Client()

	// With Pangolin active, an unreachable upstream is still an error: serving
	// an empty configuration there would take every router offline.
	if _, err := cp.GetMergedConfig(); err == nil {
		t.Fatal("GetMergedConfig() with the Pangolin source active and the upstream failing returned no error")
	}
	if pangolinHits != 1 {
		t.Fatalf("Pangolin was called %d times in Pangolin mode, want 1", pangolinHits)
	}

	if err := cm.SetActiveDataSource("traefik"); err != nil {
		t.Fatalf("SetActiveDataSource(traefik): %v", err)
	}
	cp.InvalidateCache()

	config, err := cp.GetMergedConfig()
	if err != nil {
		t.Fatalf("GetMergedConfig() with the Traefik source active: %v", err)
	}
	if pangolinHits != 1 {
		t.Fatalf("Pangolin was called %d times in all; it must not be called once the Traefik source is active", pangolinHits)
	}
	if config.HTTP == nil {
		t.Fatal("the merged config carries no http section")
	}
	if _, ok := config.HTTP.Middlewares["Crowdsec Bouncer"]; !ok {
		t.Errorf("the assigned middleware is missing from the standalone config; middlewares present: %v", middlewareKeys(config))
	}

	// The response must survive a round trip: Traefik's HTTP provider decodes
	// it on every poll.
	body, err := json.Marshal(config)
	if err != nil {
		t.Fatalf("marshal merged config: %v", err)
	}
	var decoded map[string]interface{}
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("the standalone config is not valid JSON: %v", err)
	}
}

// middlewareKeys lists the HTTP middleware names in a merged config, for
// failure messages that say what was there instead.
func middlewareKeys(config *ProxiedTraefikConfig) []string {
	keys := make([]string, 0, len(config.HTTP.Middlewares))
	for k := range config.HTTP.Middlewares {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
