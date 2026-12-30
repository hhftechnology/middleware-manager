package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hhftechnology/middleware-manager/models"
	"github.com/hhftechnology/middleware-manager/util"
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

	cp := newProxyAt(t, db, cm, server.URL)
	cp.httpClient = server.Client()

	if _, err := cp.GetMergedConfig(context.Background()); err != nil {
		t.Fatalf("first fetch failed: %v", err)
	}
	if hits != 1 {
		t.Fatalf("expected first call to hit server once, got %d", hits)
	}

	// Cached path should not hit server again.
	if _, err := cp.GetMergedConfig(context.Background()); err != nil {
		t.Fatalf("cached fetch failed: %v", err)
	}
	if hits != 1 {
		t.Fatalf("expected cached call to avoid server, hits=%d", hits)
	}

	cp.InvalidateCache()
	if _, err := cp.GetMergedConfig(context.Background()); err != nil {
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

	cp := newProxyAt(t, db, cm, server.URL)
	cp.httpClient = server.Client()

	config, err := cp.GetMergedConfig(context.Background())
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

	cp := newProxyAt(t, db, cm, server.URL)
	cp.httpClient = server.Client()

	config, err := cp.GetMergedConfig(context.Background())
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

	cp := newProxyAt(t, db, cm, server.URL)
	cp.httpClient = server.Client()

	if _, err := cp.fetchResourceData(); err == nil {
		t.Fatal("fetchResourceData() error = nil, want an error when the assignments cannot be read")
	}

	config, err := cp.GetMergedConfig(context.Background())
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
	cp := newProxyAt(t, db, cm, "http://127.0.0.1:1")

	routers := map[string]interface{}{
		"app-redirect": map[string]interface{}{
			"rule":        "Host(`app.example.com`)",
			"entryPoints": []interface{}{"web"},
		},
		"app-secure": map[string]interface{}{
			"rule":        "Host(`app.example.com`)",
			"entryPoints": []interface{}{"websecure"},
		},
		"other": map[string]interface{}{
			"rule":        "Host(`other.example.com`)",
			"entryPoints": []interface{}{"websecure"},
		},
	}

	// The one main router for the host wins over its redirect companion.
	wantName := "app-secure"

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
	cp := newProxyAt(t, db, cm, "http://127.0.0.1:1")

	secure := map[string]interface{}{"rule": "Host(`a.example.com`)", "entryPoints": []interface{}{"websecure"}}
	plain := map[string]interface{}{"rule": "Host(`a.example.com`)", "entryPoints": []interface{}{"web"}}

	tests := []struct {
		name    string
		routers map[string]interface{}
		want    string
	}{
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
			name:    "a secure redirect beats a plain one",
			routers: map[string]interface{}{"aaa-redirect": plain, "zzz-redirect": secure},
			want:    "zzz-redirect",
		},
		{
			name:    "the name settles a tie between redirects",
			routers: map[string]interface{}{"bbb-redirect": plain, "aaa-redirect": plain},
			want:    "aaa-redirect",
		},
		// Two main routers for one host is what Pangolin's multi-target path
		// routing produces: the host alone cannot say which one the resource
		// owns, so there is no match rather than a guess (#113).
		{
			name:    "two main routers for one host are ambiguous",
			routers: map[string]interface{}{"zzz-main": secure, "aaa-plain": plain},
			want:    "",
		},
		{
			name:    "two identical main routers are ambiguous",
			routers: map[string]interface{}{"bbb": secure, "aaa": secure},
			want:    "",
		},
		{
			name: "path routers are ambiguous even with their redirects",
			routers: map[string]interface{}{
				"catch-all":          map[string]interface{}{"rule": "Host(`a.example.com`) && PathPrefix(`/`)", "entryPoints": []interface{}{"websecure"}},
				"catch-all-redirect": map[string]interface{}{"rule": "Host(`a.example.com`) && PathPrefix(`/`)", "entryPoints": []interface{}{"web"}},
				"specific":           map[string]interface{}{"rule": "Host(`a.example.com`) && PathPrefix(`/app`)", "entryPoints": []interface{}{"websecure"}},
				"specific-redirect":  map[string]interface{}{"rule": "Host(`a.example.com`) && PathPrefix(`/app`)", "entryPoints": []interface{}{"web"}},
			},
			want: "",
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

// TestApplyResourceOverridesSkipsAnAmbiguousHost is the end-to-end form of
// #113: when the stored router id no longer exists and two main routers share
// the host, the override must land on neither of them. Putting the resource's
// priority on the wrong path router reorders the catch-all against the
// specific route.
func TestApplyResourceOverridesSkipsAnAmbiguousHost(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)
	cp := newProxyAt(t, db, cm, "http://127.0.0.1:1")

	routers := map[string]interface{}{
		"catch-all": map[string]interface{}{
			"rule":        "Host(`multi.example.com`) && PathPrefix(`/`)",
			"entryPoints": []interface{}{"websecure"},
			"priority":    10,
		},
		"specific": map[string]interface{}{
			"rule":        "Host(`multi.example.com`) && PathPrefix(`/app`)",
			"entryPoints": []interface{}{"websecure"},
			"priority":    200,
		},
	}
	config := &ProxiedTraefikConfig{HTTP: &HTTPConfig{Routers: routers}}
	cp.initializeConfigMaps(config)
	resources := []*resourceData{{
		ID:                   "resource-1",
		PangolinRouterID:     "a-router-id-pangolin-no-longer-has",
		Host:                 "multi.example.com",
		RouterPriority:       999,
		RouterPriorityManual: true,
		Middlewares:          []middlewareWithPriority{{ID: "mw-1", Priority: 100}},
	}}

	for i := 0; i < 50; i++ {
		cp.applyResourceOverrides(config, newMergeState(config), resources, nil, nil, nil)
		for name, want := range map[string]int{"catch-all": 10, "specific": 200} {
			router := routers[name].(map[string]interface{})
			if router["priority"] != want {
				t.Fatalf("call %d: router %s priority = %v, want %d; an ambiguous host must not be overridden", i, name, router["priority"], want)
			}
			if mws, ok := router["middlewares"]; ok {
				t.Fatalf("call %d: router %s got middlewares %v from an ambiguous host match", i, name, mws)
			}
		}
	}
}

// TestApplyResourceOverridesFindsItsOwnPathRouter is the other half of #113:
// a resource whose stored id is the normalized "-router-auth" form of one of
// several path routers on a host gets its override on that router, and the
// sibling router is left exactly as Pangolin sent it.
func TestApplyResourceOverridesFindsItsOwnPathRouter(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)
	cp := newProxyAt(t, db, cm, "http://127.0.0.1:1")

	routers := map[string]interface{}{
		"5-one-router": map[string]interface{}{
			"rule": "Host(`multi.example.com`) && PathPrefix(`/one`)", "entryPoints": []interface{}{"websecure"}, "priority": 113,
		},
		"5-two-router": map[string]interface{}{
			"rule": "Host(`multi.example.com`) && PathPrefix(`/two`)", "entryPoints": []interface{}{"websecure"}, "priority": 113,
		},
	}
	config := &ProxiedTraefikConfig{HTTP: &HTTPConfig{Routers: routers, Middlewares: map[string]interface{}{}}}
	cp.initializeConfigMaps(config)
	resources := []*resourceData{{
		ID:               "resource-one",
		PangolinRouterID: "5-one-router-auth",
		Host:             "multi.example.com",
		RouterPriority:   113,
		Middlewares:      []middlewareWithPriority{{ID: "mw-1", Priority: 100}},
	}}

	cp.applyResourceOverrides(config, newMergeState(config), resources, nil, nil, nil)
	one := routers["5-one-router"].(map[string]interface{})
	if mws, _ := one["middlewares"].([]string); len(mws) == 0 {
		t.Fatalf("the /one router got no middlewares: %v", one)
	}
	if mws, ok := routers["5-two-router"].(map[string]interface{})["middlewares"]; ok {
		t.Fatalf("the /two router got middlewares %v from another resource", mws)
	}
}

// TestGetMergedConfigIsByteIdentical is the end-to-end form of the same
// guarantee: Traefik polls this endpoint, so a config that differs between
// identical reads makes Traefik reload routes that did not change.
func TestGetMergedConfigIsByteIdentical(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)

	if _, err := db.Exec(
		`INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints, router_priority, router_priority_manual)
		 VALUES ('res-1', 'app-secure', 'app.example.com', 'svc', 'org', 'site', 'active', 'websecure', 150, 1)`,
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

	cp := newProxyAt(t, db, cm, server.URL)
	cp.httpClient = server.Client()

	var first []byte
	for i := 0; i < 50; i++ {
		cp.InvalidateCache()
		config, err := cp.GetMergedConfig(context.Background())
		if err != nil {
			t.Fatalf("call %d: GetMergedConfig() error = %v", i, err)
		}
		encoded, err := json.Marshal(config)
		if err != nil {
			t.Fatalf("call %d: marshal: %v", i, err)
		}
		if first == nil {
			if got := middlewareKeys(config); !slices.Equal(got, []string{"mw-0", "mw-1", "mw-2"}) {
				t.Fatalf("merged middleware = %v, want all three assigned definitions", got)
			}
			first = encoded
			continue
		}
		if !bytes.Equal(first, encoded) {
			t.Fatalf("call %d differs from the first read.\nfirst: %s\nnow:   %s", i, first, encoded)
		}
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

// TestConfigProxyWritesChainsByObjectName covers issue #93: a chain assigned
// in the UI was written out under its display name and referenced its members
// by theirs, so Traefik had nothing to resolve; the members themselves were
// never written out at all.
func TestConfigProxyWritesChainsByObjectName(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)

	const (
		resourceID = "res-1"
		routerID   = "router-1"
		chainID    = "external-chain"
		allowID    = "allow-list"
		rateID     = "rate-limit"
		unusedID   = "in-flight-req"
	)

	if _, err := db.Exec(
		`INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints)
		 VALUES (?, ?, 'app.example.com', 'app-svc', 'org', 'site', 'active', 'websecure')`,
		resourceID, routerID,
	); err != nil {
		t.Fatalf("insert resource: %v", err)
	}

	middlewares := []struct{ id, name, typ, config string }{
		{chainID, "External Chain", "chain", `{"middlewares":["Allow List","Rate Limit","chain-internal@file"]}`},
		{allowID, "Allow List", "ipAllowList", `{"sourceRange":["10.0.0.0/8"]}`},
		{rateID, "Rate Limit", "rateLimit", `{"average":100,"burst":50}`},
		{unusedID, "In Flight Req", "inFlightReq", `{"amount":10}`},
	}
	for _, mw := range middlewares {
		if _, err := db.Exec(
			`INSERT INTO middlewares (id, name, type, config) VALUES (?, ?, ?, ?)`,
			mw.id, mw.name, mw.typ, mw.config,
		); err != nil {
			t.Fatalf("insert middleware %s: %v", mw.id, err)
		}
	}
	// Only the chain is assigned to the resource.
	if _, err := db.Exec(
		`INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES (?, ?, 100)`,
		resourceID, chainID,
	); err != nil {
		t.Fatalf("insert resource_middlewares: %v", err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"http": map[string]interface{}{
				"middlewares": map[string]interface{}{},
				"routers": map[string]interface{}{
					routerID: map[string]interface{}{
						"rule":        "Host(`app.example.com`)",
						"service":     "app-svc",
						"entryPoints": []string{"websecure"},
					},
				},
				"services": map[string]interface{}{
					"app-svc": map[string]interface{}{
						"loadBalancer": map[string]interface{}{
							"servers": []map[string]string{{"url": "http://10.0.0.1:80"}},
						},
					},
				},
			},
		})
	}))
	defer server.Close()

	cp := newProxyAt(t, db, cm, server.URL)
	cp.httpClient = server.Client()

	config, err := cp.GetMergedConfig(context.Background())
	if err != nil {
		t.Fatalf("GetMergedConfig() error = %v", err)
	}

	// Assert on what Traefik is served, not on the structs behind it.
	served := serveConfig(t, config)

	// The chain and the middlewares it references are all declared, keyed by id.
	for _, want := range []string{chainID, allowID, rateID} {
		if _, ok := served.middlewares[want]; !ok {
			t.Errorf("middleware %q is missing from the config; middlewares present: %v", want, served.middlewareNames())
		}
	}
	// A middleware neither assigned nor referenced stays out.
	if _, ok := served.middlewares[unusedID]; ok {
		t.Errorf("middleware %q is assigned to nothing and referenced by nothing; it must not be written out", unusedID)
	}

	// The chain's own references resolve to the declared names.
	gotRefs := served.chainReferences(t, chainID)
	wantRefs := []string{allowID, rateID, "chain-internal@file"}
	if len(gotRefs) != len(wantRefs) {
		t.Fatalf("chain references = %v, want %v", gotRefs, wantRefs)
	}
	for i := range wantRefs {
		if gotRefs[i] != wantRefs[i] {
			t.Errorf("chain reference %d = %q, want %q", i, gotRefs[i], wantRefs[i])
		}
	}

	// The router names the chain the way the config declares it.
	routerRefs := served.routerMiddlewares(t, routerID)
	if len(routerRefs) != 1 || routerRefs[0] != chainID {
		t.Errorf("router middlewares = %v, want [%q]", routerRefs, chainID)
	}

	// Nothing emitted may carry a character Traefik will not resolve.
	served.assertResolvableNames(t)
}

// servedConfig is a merged configuration as Traefik receives it: encoded to
// JSON and read back, so a test sees the response rather than the structs the
// proxy happens to build it from.
type servedConfig struct {
	middlewares map[string]interface{}
	routers     map[string]interface{}
}

func serveConfig(t *testing.T, config *ProxiedTraefikConfig) servedConfig {
	t.Helper()
	body, err := json.Marshal(config)
	if err != nil {
		t.Fatalf("marshal merged config: %v", err)
	}
	var decoded struct {
		HTTP struct {
			Middlewares map[string]interface{} `json:"middlewares"`
			Routers     map[string]interface{} `json:"routers"`
		} `json:"http"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("the merged config is not valid JSON: %v\n%s", err, body)
	}
	return servedConfig{middlewares: decoded.HTTP.Middlewares, routers: decoded.HTTP.Routers}
}

func (s servedConfig) middlewareNames() []string {
	names := make([]string, 0, len(s.middlewares))
	for name := range s.middlewares {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// chainReferences reads the middlewares list of one chain middleware.
func (s servedConfig) chainReferences(t *testing.T, name string) []string {
	t.Helper()
	mw, ok := s.middlewares[name].(map[string]interface{})
	if !ok {
		t.Fatalf("middleware %q = %#v, want an object keyed by middleware type", name, s.middlewares[name])
	}
	chain, ok := mw["chain"].(map[string]interface{})
	if !ok {
		t.Fatalf("middleware %q = %#v, want a chain entry", name, mw)
	}
	return toStrings(t, chain["middlewares"])
}

// routerMiddlewares reads the middleware list of one router.
func (s servedConfig) routerMiddlewares(t *testing.T, name string) []string {
	t.Helper()
	router, ok := s.routers[name].(map[string]interface{})
	if !ok {
		t.Fatalf("router %q = %#v, want an object", name, s.routers[name])
	}
	if router["middlewares"] == nil {
		return nil
	}
	return toStrings(t, router["middlewares"])
}

// toStrings reads a JSON array of strings out of a decoded config.
func toStrings(t *testing.T, value interface{}) []string {
	t.Helper()
	switch typed := value.(type) {
	case []string:
		return typed
	case []interface{}:
		out := make([]string, 0, len(typed))
		for _, entry := range typed {
			s, ok := entry.(string)
			if !ok {
				t.Fatalf("list entry %#v is not a string", entry)
			}
			out = append(out, s)
		}
		return out
	default:
		t.Fatalf("value %#v is not a list of strings", value)
		return nil
	}
}

var traefikNamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]+(@[A-Za-z0-9._-]+)?$`)

// assertResolvableNames checks every middleware the response declares, and
// every reference to one, against the characters Traefik accepts in a name,
// and checks that each reference resolves to something.
func (s servedConfig) assertResolvableNames(t *testing.T) {
	t.Helper()

	declared := make(map[string]struct{}, len(s.middlewares))
	for name := range s.middlewares {
		if !traefikNamePattern.MatchString(name) {
			t.Errorf("middleware is declared as %q, which Traefik cannot resolve", name)
		}
		declared[name] = struct{}{}
	}

	checkRef := func(where, ref string) {
		if !traefikNamePattern.MatchString(ref) {
			t.Errorf("%s references %q, which Traefik cannot resolve", where, ref)
			return
		}
		if strings.Contains(ref, "@") {
			// Another provider's middleware; this config does not declare it.
			return
		}
		if _, ok := declared[ref]; !ok {
			t.Errorf("%s references middleware %q, which the config does not declare", where, ref)
		}
	}

	for name, entry := range s.middlewares {
		mw, ok := entry.(map[string]interface{})
		if !ok {
			continue
		}
		chain, ok := mw["chain"].(map[string]interface{})
		if !ok {
			continue
		}
		for _, ref := range toStrings(t, chain["middlewares"]) {
			checkRef(fmt.Sprintf("chain %q", name), ref)
		}
	}

	for name := range s.routers {
		for _, ref := range s.routerMiddlewares(t, name) {
			checkRef(fmt.Sprintf("router %q", name), ref)
		}
	}
}

// TestFetchPangolinConfigSendsTheTokenOnlyToItsOwnAddress covers an address
// changed in Settings after start. The fetch goes to the saved address with
// the token saved beside it, and the address given at start, which the token
// was never meant for, hears nothing.
func TestFetchPangolinConfigSendsTheTokenOnlyToItsOwnAddress(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)
	const token = "zzsavedtokenzz"

	var oldHits int
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		oldHits++
		http.Error(w, "gone", http.StatusGone)
	}))
	defer old.Close()

	var gotAuth string
	saved := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"http":{"routers":{},"services":{},"middlewares":{}}}`))
	}))
	defer saved.Close()

	if err := cm.UpdateDataSource("pangolin", models.DataSourceConfig{Type: models.PangolinAPI, URL: saved.URL, BearerToken: token}); err != nil {
		t.Fatalf("UpdateDataSource: %v", err)
	}
	cp := NewConfigProxy(db, cm, old.URL)

	if _, err := cp.GetMergedConfig(context.Background()); err != nil {
		t.Fatalf("GetMergedConfig() error = %v", err)
	}
	if oldHits != 0 {
		t.Errorf("the address given at start was asked %d times, want none", oldHits)
	}
	if gotAuth != "Bearer "+token {
		t.Errorf("Authorization at the saved address = %q, want its own token", gotAuth)
	}
}

// TestFetchPangolinConfigSendsNoCredentialsWithTheStartAddress covers a
// Pangolin data source with no address: the address given at start is used,
// and the data source's token is not sent with it.
func TestFetchPangolinConfigSendsNoCredentialsWithTheStartAddress(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)
	var gotAuth string
	start := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"http":{"routers":{},"services":{},"middlewares":{}}}`))
	}))
	defer start.Close()
	if err := cm.UpdateDataSource("pangolin", models.DataSourceConfig{Type: models.PangolinAPI, BearerToken: "zzunusedzz"}); err != nil {
		t.Fatalf("UpdateDataSource: %v", err)
	}
	cp := NewConfigProxy(db, cm, start.URL)
	if _, err := cp.GetMergedConfig(context.Background()); err != nil {
		t.Fatalf("GetMergedConfig() error = %v", err)
	}
	if gotAuth != "" {
		t.Errorf("Authorization = %q, want none for an address the token was not saved with", gotAuth)
	}
}

// TestFetchPangolinConfigSendsCredentials covers the credentials a self-hosted
// Pangolin asks for: it answers 401 on /api/v1/traefik-config whenever its own
// config_token is set, so the token on the data source has to reach the fetch.
func TestFetchPangolinConfigSendsCredentials(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)

	const token = "zztraefikconfigtokenzz"

	var gotAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if gotAuth != "Bearer "+token {
			http.Error(w, `{"error":"Unauthorized"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"http":{"routers":{},"services":{},"middlewares":{}}}`))
	}))
	defer server.Close()

	source := models.DataSourceConfig{Type: models.PangolinAPI, URL: server.URL}
	source.BearerToken = token
	if err := cm.UpdateDataSource("pangolin", source); err != nil {
		t.Fatalf("UpdateDataSource: %v", err)
	}

	cp := newProxyAt(t, db, cm, server.URL)
	cp.httpClient = server.Client()

	if _, err := cp.GetMergedConfig(context.Background()); err != nil {
		t.Fatalf("GetMergedConfig() error = %v; the upstream asked for a token and did not get one", err)
	}
	if gotAuth != "Bearer "+token {
		t.Errorf("Authorization = %q, want the configured bearer token", gotAuth)
	}

	// Basic auth where no token is configured.
	basic := models.DataSourceConfig{Type: models.PangolinAPI, URL: server.URL}
	basic.BasicAuth.Username = "admin"
	basic.BasicAuth.Password = "zzbasicpasswordzz"
	basic.BearerToken = ""
	if err := cm.UpdateDataSource("pangolin", basic); err != nil {
		t.Fatalf("UpdateDataSource: %v", err)
	}
	// The stored token is kept when an update does not carry one, which is the
	// documented behaviour; clear it explicitly to test the basic-auth path.
	stored, err := cm.GetDataSource("pangolin")
	if err != nil {
		t.Fatalf("GetDataSource: %v", err)
	}
	if stored.BearerToken != token {
		t.Fatalf("stored bearer token = %q, want the update without one to keep it", stored.BearerToken)
	}
}

// TestApplyDataSourceCredentials covers the one place that decides what an
// outbound request carries.
func TestApplyDataSourceCredentials(t *testing.T) {
	bearer := models.DataSourceConfig{}
	bearer.BearerToken = "tok"
	bearer.BasicAuth.Username = "admin"
	bearer.BasicAuth.Password = "pw"

	basic := models.DataSourceConfig{}
	basic.BasicAuth.Username = "admin"
	basic.BasicAuth.Password = "pw"

	tests := []struct {
		name       string
		config     models.DataSourceConfig
		wantHeader string
		wantUser   string
	}{
		{"a bearer token wins over basic auth", bearer, "Bearer tok", ""},
		{"basic auth where there is no token", basic, "", "admin"},
		{"nothing configured", models.DataSourceConfig{}, "", ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, "https://upstream.example.com", nil)
			if err != nil {
				t.Fatalf("new request: %v", err)
			}
			applyDataSourceCredentials(req, tc.config)

			if tc.wantHeader != "" {
				if got := req.Header.Get("Authorization"); got != tc.wantHeader {
					t.Errorf("Authorization = %q, want %q", got, tc.wantHeader)
				}
				return
			}
			user, _, hasBasic := req.BasicAuth()
			if tc.wantUser == "" {
				if hasBasic || req.Header.Get("Authorization") != "" {
					t.Errorf("Authorization = %q, want none", req.Header.Get("Authorization"))
				}
				return
			}
			if !hasBasic || user != tc.wantUser {
				t.Errorf("basic auth user = %q (set=%v), want %q", user, hasBasic, tc.wantUser)
			}
		})
	}
}

// TestCredentialsStayOffPlainHTTPToPublicHosts covers the one transport rule
// for every data source: credentials go over https, or over plain http only
// to a container name or a private or loopback address.
func TestCredentialsStayOffPlainHTTPToPublicHosts(t *testing.T) {
	bearer := models.DataSourceConfig{BearerToken: "tok"}
	for _, c := range []struct {
		url  string
		sent bool
	}{
		{"https://traefik.example.com/api", true},
		{"http://traefik:8080/api", true},
		{"http://localhost:8080/api", true},
		{"http://10.0.0.5:8080/api", true},
		{"http://127.0.0.1:8080/api", true},
		{"http://traefik.example.com/api", false},
		{"http://203.0.113.7/api", false},
	} {
		req, err := http.NewRequest(http.MethodGet, c.url, nil)
		if err != nil {
			t.Fatal(err)
		}
		applyDataSourceCredentials(req, bearer)
		if got := req.Header.Get("Authorization") != ""; got != c.sent {
			t.Errorf("%s: credentials sent = %v, want %v", c.url, got, c.sent)
		}
	}

	cm := newTestConfigManager(t)
	if err := cm.UpdateDataSource("public", models.DataSourceConfig{Type: models.TraefikAPI, URL: "http://traefik.example.com", BearerToken: "tok"}); !errors.Is(err, util.ErrCredentialsOverHTTP) {
		t.Errorf("saving credentials for plain http to a public host = %v, want it refused", err)
	}
	if err := cm.UpdateDataSource("public", models.DataSourceConfig{Type: models.TraefikAPI, URL: "https://traefik.example.com", BearerToken: "tok"}); err != nil {
		t.Errorf("saving credentials for https = %v, want it saved", err)
	}
	// A blank token keeps the saved one, so the move to plain http is refused...
	if err := cm.UpdateDataSource("public", models.DataSourceConfig{Type: models.TraefikAPI, URL: "http://traefik.example.com"}); !errors.Is(err, util.ErrCredentialsOverHTTP) {
		t.Errorf("a blank token over plain http = %v, want the saved token kept and refused", err)
	}
	// ...until the token is removed.
	if err := cm.UpdateDataSource("public", models.DataSourceConfig{Type: models.TraefikAPI, URL: "http://traefik.example.com", ClearBearerToken: true}); err != nil {
		t.Fatalf("removing the token = %v, want it saved", err)
	}
	saved := cm.GetDataSources()["public"]
	if saved.BearerToken != "" || saved.ClearBearerToken {
		t.Errorf("saved source = %+v, want no token and no clear flag", saved)
	}
}

// mergedSecurityConfig serves one upstream router for app.example.com, runs
// the statements against a fresh database holding one resource for it, and
// returns the merged configuration as the JSON Traefik would read.
func mergedSecurityConfig(t *testing.T, statements ...string) map[string]interface{} {
	t.Helper()
	return mergedConfigFrom(t, `{"http":{"routers":{"router-1":{"rule":"Host(`+"`app.example.com`"+`)","service":"pangolin-svc","entryPoints":["websecure"],"middlewares":["upstream-mw"],"tls":{"certResolver":"letsencrypt"}}},"services":{"pangolin-svc":{"loadBalancer":{"servers":[{"url":"http://10.0.0.1:80"}]}}}}}`, statements...)
}

// mergedConfigFrom is mergedSecurityConfig with the upstream document given.
func mergedConfigFrom(t *testing.T, upstream string, statements ...string) map[string]interface{} {
	t.Helper()
	doc, _ := mergedWithWarnings(t, upstream, statements...)
	return doc
}

// mergedWithWarnings is mergedConfigFrom with the warnings the merge raised.
func mergedWithWarnings(t *testing.T, upstream string, statements ...string) (map[string]interface{}, []ProxyWarning) {
	t.Helper()
	doc, cp := mergedWithResource(t, upstream, statements...)
	return doc, cp.Warnings()
}

// mergedWithResource merges upstream with res-1 stored for router-1 and the
// statements run, and returns the proxy beside the document.
func mergedWithResource(t *testing.T, upstream string, statements ...string) (map[string]interface{}, *ConfigProxy) {
	t.Helper()
	return mergedProxy(t, upstream, append([]string{
		`INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints)
		 VALUES ('res-1', 'router-1', 'app.example.com', 'pangolin-svc', 'org', 'site', 'active', 'websecure')`,
	}, statements...)...)
}

// at walks a decoded JSON document along keys and returns what it finds there,
// or nil when any step is missing.
func at(doc interface{}, keys ...string) interface{} {
	for _, key := range keys {
		m, ok := doc.(map[string]interface{})
		if !ok {
			return nil
		}
		doc = m[key]
	}
	return doc
}

func jsonOf(t *testing.T, v interface{}) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(raw)
}

// TestConfigProxyAppliesResourceSecurity covers the security settings a
// resource can carry into the served configuration: client certificates,
// hardened TLS and secure response headers. Each one is a TLS option or a
// middleware the router must name and the configuration must also declare,
// because a router that names an option or middleware Traefik cannot find
// is dropped.
func TestConfigProxyAppliesResourceSecurity(t *testing.T) {
	const globalMTLS = `UPDATE mtls_config SET enabled = 1, ca_cert_path = '/certs/ca.crt',
		middleware_rules = '[{"allowedCN":"ops"}]', middleware_request_headers = '{"X-Client-CN":"[[.Cert.Subject.CommonName]]"}',
		middleware_reject_message = 'Certificate required', middleware_refresh_interval = 60 WHERE id = 1`

	tests := []struct {
		name            string
		statements      []string
		wantTLSOption   string
		wantMiddlewares string
		wantDeclared    map[string]string
		wantOptions     []string
	}{
		{
			name:            "nothing enabled leaves the router as the upstream sent it",
			wantMiddlewares: `["upstream-mw"]`,
		},
		{
			name: "client certificates with the global settings",
			statements: []string{globalMTLS,
				`UPDATE resources SET mtls_enabled = 1, mtls_reject_code = NULL WHERE id = 'res-1'`},
			wantTLSOption:   mtlsVerifyOption,
			wantMiddlewares: `["res-1-mtlsauth","upstream-mw"]`,
			wantDeclared: map[string]string{
				"res-1-mtlsauth": `{"plugin":{"mtlswhitelist":{"caFiles":["/certs/ca.crt"],"refreshInterval":"60s","rejectMessage":{"code":403,"message":"Certificate required"},"requestHeaders":{"X-Client-CN":"[[.Cert.Subject.CommonName]]"},"rules":[{"allowedCN":"ops"}]}}}`,
			},
			wantOptions: []string{mtlsVerifyOption},
		},
		{
			name: "client certificates with the resource's own settings",
			statements: []string{globalMTLS,
				`UPDATE resources SET mtls_enabled = 1, mtls_rules = '[{"allowedCN":"dev"}]',
					mtls_request_headers = '{"X-Dev":"1"}', mtls_reject_message = 'Go away',
					mtls_reject_code = 401, mtls_refresh_interval = '30s',
					mtls_external_data = '{"url":"https://ca.example.com/list"}' WHERE id = 'res-1'`},
			wantTLSOption:   mtlsVerifyOption,
			wantMiddlewares: `["res-1-mtlsauth","upstream-mw"]`,
			wantDeclared: map[string]string{
				"res-1-mtlsauth": `{"plugin":{"mtlswhitelist":{"caFiles":["/certs/ca.crt"],"externalData":{"url":"https://ca.example.com/list"},"refreshInterval":"30s","rejectMessage":{"code":401,"message":"Go away"},"requestHeaders":{"X-Dev":"1"},"rules":[{"allowedCN":"dev"}]}}}`,
			},
			wantOptions: []string{mtlsVerifyOption},
		},
		{
			name:            "client certificates while mTLS is off globally change nothing",
			statements:      []string{`UPDATE resources SET mtls_enabled = 1 WHERE id = 'res-1'`},
			wantMiddlewares: `["upstream-mw"]`,
		},
		{
			name:            "hardened TLS",
			statements:      []string{`UPDATE resources SET tls_hardening_enabled = 1 WHERE id = 'res-1'`},
			wantTLSOption:   tlsHardenedOption,
			wantMiddlewares: `["upstream-mw"]`,
			wantOptions:     []string{tlsHardenedOption},
		},
		{
			name: "client certificates take the place of hardened TLS",
			statements: []string{globalMTLS,
				`UPDATE resources SET mtls_enabled = 1, tls_hardening_enabled = 1 WHERE id = 'res-1'`},
			wantTLSOption:   mtlsVerifyOption,
			wantMiddlewares: `["res-1-mtlsauth","upstream-mw"]`,
			wantOptions:     []string{mtlsVerifyOption},
		},
		{
			name: "secure headers",
			statements: []string{
				`UPDATE security_config SET secure_headers_enabled = 1, secure_headers_csp = 'default-src ''self''' WHERE id = 1`,
				`UPDATE resources SET secure_headers_enabled = 1 WHERE id = 'res-1'`},
			wantMiddlewares: `["res-1-secureheaders","upstream-mw"]`,
			wantDeclared: map[string]string{
				"res-1-secureheaders": `{"headers":{"customResponseHeaders":{"Content-Security-Policy":"default-src 'self'","Referrer-Policy":"strict-origin-when-cross-origin","Strict-Transport-Security":"max-age=31536000; includeSubDomains","X-Content-Type-Options":"nosniff","X-Frame-Options":"SAMEORIGIN","X-XSS-Protection":"1; mode=block"}}}`,
			},
		},
		{
			name: "secure headers with every header blank add nothing",
			statements: []string{
				`UPDATE security_config SET secure_headers_enabled = 1, secure_headers_x_content_type_options = '',
					secure_headers_x_frame_options = '', secure_headers_x_xss_protection = '', secure_headers_hsts = '',
					secure_headers_referrer_policy = '' WHERE id = 1`,
				`UPDATE resources SET secure_headers_enabled = 1 WHERE id = 'res-1'`},
			wantMiddlewares: `["upstream-mw"]`,
		},
		{
			name:            "secure headers while they are off globally change nothing",
			statements:      []string{`UPDATE resources SET secure_headers_enabled = 1 WHERE id = 'res-1'`},
			wantMiddlewares: `["upstream-mw"]`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := mergedSecurityConfig(t, tt.statements...)
			router := at(doc, "http", "routers", "router-1")

			if got, _ := at(router, "tls", "options").(string); got != tt.wantTLSOption {
				t.Errorf("router TLS option = %q, want %q", got, tt.wantTLSOption)
			}
			if got := jsonOf(t, at(router, "middlewares")); got != tt.wantMiddlewares {
				t.Errorf("router middlewares = %s, want %s", got, tt.wantMiddlewares)
			}
			for name, want := range tt.wantDeclared {
				if got := jsonOf(t, at(doc, "http", "middlewares", name)); got != want {
					t.Errorf("middleware %s =\n%s\nwant\n%s", name, got, want)
				}
			}
			options, _ := at(doc, "tls", "options").(map[string]interface{})
			var gotOptions []string
			for name := range options {
				gotOptions = append(gotOptions, name)
			}
			sort.Strings(gotOptions)
			if jsonOf(t, gotOptions) != jsonOf(t, tt.wantOptions) {
				t.Errorf("declared TLS options = %v, want %v", gotOptions, tt.wantOptions)
			}
			if tt.wantTLSOption == mtlsVerifyOption {
				if got := jsonOf(t, at(doc, "tls", "options", mtlsVerifyOption, "clientAuth")); got != `{"caFiles":["/certs/ca.crt"],"clientAuthType":"VerifyClientCertIfGiven"}` {
					t.Errorf("mtls-verify clientAuth = %s", got)
				}
			}
		})
	}
}

// TestConfigProxyAppliesResourcesInIDOrder checks that when several resources
// point at one upstream router, they are applied in resource id order, so the
// last id decides the router's priority on every merge.
func TestConfigProxyAppliesResourcesInIDOrder(t *testing.T) {
	statements := []string{`UPDATE resources SET router_priority = 200, router_priority_manual = 1 WHERE id = 'res-1'`}
	for i, id := range []string{"res-7", "res-3", "res-9", "res-5", "res-2"} {
		statements = append(statements, fmt.Sprintf(
			`INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints, router_priority, router_priority_manual)
			 VALUES ('%s', 'router-1', 'app.example.com', 'pangolin-svc', 'org', 'site', 'active', 'websecure', %d, 1)`,
			id, 300+i))
	}

	tests := []struct {
		name string
		want float64
	}{
		{name: "the resource with the last id sets the priority", want: 302},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for merge := range 10 {
				got := at(mergedSecurityConfig(t, statements...), "http", "routers", "router-1", "priority")
				if got != tt.want {
					t.Fatalf("merge %d: priority = %v, want %v", merge, got, tt.want)
				}
			}
		})
	}
}

// TestFindRouterByPangolinID checks which router a resource's Pangolin router
// id is matched to: the HTTPS router where there is one, and the redirect
// router only when nothing else is there.
func TestFindRouterByPangolinID(t *testing.T) {
	router := func(name string) map[string]interface{} { return map[string]interface{}{"service": name} }
	tests := []struct {
		name    string
		routers map[string]interface{}
		id      string
		want    string
	}{
		{"no id", map[string]interface{}{"r": router("r")}, "", ""},
		{"exact", map[string]interface{}{"r": router("r"), "r-redirect": router("r-redirect")}, "r", "r"},
		{"redirect id with its main router", map[string]interface{}{"r": router("r"), "r-redirect": router("r-redirect")}, "r-redirect", "r"},
		{"only the redirect router", map[string]interface{}{"r-redirect": router("r-redirect")}, "r", "r-redirect"},
		{"redirect id with nothing else", map[string]interface{}{"r-redirect": router("r-redirect")}, "r-redirect", "r-redirect"},
		{"an entry that is not a router", map[string]interface{}{"r": "not a router"}, "r", ""},
		{"no such router", map[string]interface{}{"other": router("other")}, "r", ""},
		{"normalized id finds the router Pangolin names", map[string]interface{}{"5-x-router": router("5-x-router"), "5-x-router-redirect": router("5-x-router-redirect")}, "5-x-router-auth", "5-x-router"},
		{"a router really named -router-auth wins", map[string]interface{}{"5-x-router-auth": router("5-x-router-auth"), "5-x-router": router("5-x-router")}, "5-x-router-auth", "5-x-router-auth"},
	}
	cp := &ConfigProxy{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, found := cp.findRouterByPangolinID(tt.routers, tt.id)
			if got != tt.want {
				t.Fatalf("findRouterByPangolinID() = %q, want %q", got, tt.want)
			}
			if (found != nil) != (tt.want != "") {
				t.Errorf("router = %v, want one only when a name is found", found)
			}
			if tt.want != "" && found["service"] != tt.want {
				t.Errorf("router = %v, want the one named %q", found, tt.want)
			}
		})
	}
}

// TestDetermineServiceProtocol checks the section a service is served in.
func TestDetermineServiceProtocol(t *testing.T) {
	servers := func(entries ...interface{}) map[string]interface{} {
		return map[string]interface{}{"servers": entries}
	}
	tests := []struct {
		name   string
		typ    string
		config map[string]interface{}
		want   string
	}{
		{"address servers", "loadBalancer", servers(map[string]interface{}{"address": "10.0.0.1:5432"}), "tcp"},
		{"url servers", "loadBalancer", servers(map[string]interface{}{"url": "http://10.0.0.1"}), "http"},
		{"servers that are not objects", "loadBalancer", servers("10.0.0.1"), "http"},
		{"servers with neither", "loadBalancer", servers(map[string]interface{}{"weight": 1.0}), "http"},
		{"no servers", "loadBalancer", map[string]interface{}{}, "http"},
		{"another type", "weighted", servers(map[string]interface{}{"address": "10.0.0.1:5432"}), "http"},
	}
	cp := &ConfigProxy{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cp.determineServiceProtocol(tt.typ, tt.config); got != tt.want {
				t.Errorf("determineServiceProtocol() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestSanitizeMTLSWhitelist checks that the request headers of an
// mtlswhitelist plugin this service added are served only as a non-empty
// object, the one shape the plugin reads, and that every other middleware,
// the upstream's above all, is left alone.
func TestSanitizeMTLSWhitelist(t *testing.T) {
	t.Setenv("LOG_LEVEL", "debug")
	whitelist := func(headers interface{}) interface{} {
		return map[string]interface{}{"plugin": map[string]interface{}{"mtlswhitelist": map[string]interface{}{"requestHeaders": headers}}}
	}
	tests := []struct {
		name string
		mw   interface{}
		want interface{}
	}{
		{"an object", whitelist(map[string]interface{}{"X-Cert": "{{.CN}}"}), map[string]interface{}{"X-Cert": "{{.CN}}"}},
		{"an empty object", whitelist(map[string]interface{}{}), nil},
		{"a string map", whitelist(map[string]string{"X-Cert": "{{.CN}}"}), map[string]string{"X-Cert": "{{.CN}}"}},
		{"an empty string map", whitelist(map[string]string{}), nil},
		{"a string", whitelist("X-Cert"), nil},
		{"a list", whitelist([]interface{}{"X-Cert"}), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := &ProxiedTraefikConfig{HTTP: &HTTPConfig{Middlewares: map[string]interface{}{"mtls": tt.mw}}}
			(&ConfigProxy{}).sanitizeMTLSWhitelist(config, map[string]struct{}{"mtls": {}})
			plugin := at(config.HTTP.Middlewares["mtls"], "plugin", "mtlswhitelist").(map[string]interface{})
			got, present := plugin["requestHeaders"]
			if tt.want == nil {
				if present {
					t.Errorf("requestHeaders = %v, want it removed", got)
				}
				return
			}
			if jsonOf(t, got) != jsonOf(t, tt.want) {
				t.Errorf("requestHeaders = %v, want %v", got, tt.want)
			}
		})
	}

	t.Run("external data that is empty or not an object is dropped", func(t *testing.T) {
		for name, external := range map[string]interface{}{
			"an empty object": map[string]interface{}{},
			"an empty string": "",
			"a string":        "https://allow.example.com",
			"null":            nil,
			"a list":          []interface{}{"x"},
		} {
			mw := map[string]interface{}{"plugin": map[string]interface{}{"mtlswhitelist": map[string]interface{}{
				"caFiles": []interface{}{"/certs/ca.crt"}, "externalData": external}}}
			config := &ProxiedTraefikConfig{HTTP: &HTTPConfig{Middlewares: map[string]interface{}{"mtls": mw}}}
			(&ConfigProxy{}).sanitizeMTLSWhitelist(config, map[string]struct{}{"mtls": {}})
			if got := jsonOf(t, at(mw, "plugin", "mtlswhitelist")); got != `{"caFiles":["/certs/ca.crt"]}` {
				t.Errorf("%s: mtlswhitelist = %s, want only caFiles", name, got)
			}
		}
	})

	t.Run("external data that is an object is kept without its empty parts", func(t *testing.T) {
		mw := map[string]interface{}{"plugin": map[string]interface{}{"mtlswhitelist": map[string]interface{}{
			"externalData": map[string]interface{}{"url": "https://allow.example.com", "headers": map[string]interface{}{}},
			"rules":        []interface{}{map[string]interface{}{"type": "header", "headers": map[string]interface{}{}}},
		}}}
		config := &ProxiedTraefikConfig{HTTP: &HTTPConfig{Middlewares: map[string]interface{}{"mtls": mw}}}
		(&ConfigProxy{}).sanitizeMTLSWhitelist(config, map[string]struct{}{"mtls": {}})
		want := `{"externalData":{"url":"https://allow.example.com"},"rules":[{"type":"header"}]}`
		if got := jsonOf(t, at(mw, "plugin", "mtlswhitelist")); got != want {
			t.Errorf("mtlswhitelist = %s, want %s", got, want)
		}
	})

	t.Run("other middlewares", func(t *testing.T) {
		others := map[string]interface{}{
			"text":       "not a middleware",
			"no-plugin":  map[string]interface{}{"headers": map[string]interface{}{}},
			"other-plug": map[string]interface{}{"plugin": map[string]interface{}{"badger": map[string]interface{}{"requestHeaders": "kept"}}},
			"no-headers": map[string]interface{}{"plugin": map[string]interface{}{"mtlswhitelist": map[string]interface{}{"rules": "x"}}},
			"upstream":   whitelist("X-Cert"),
		}
		ours := map[string]struct{}{"text": {}, "no-plugin": {}, "other-plug": {}, "no-headers": {}, "missing": {}}
		before := jsonOf(t, others)
		(&ConfigProxy{}).sanitizeMTLSWhitelist(&ProxiedTraefikConfig{HTTP: &HTTPConfig{Middlewares: others}}, ours)
		if after := jsonOf(t, others); after != before {
			t.Errorf("middlewares changed from %s to %s", before, after)
		}
		(&ConfigProxy{}).sanitizeMTLSWhitelist(nil, ours)
		(&ConfigProxy{}).sanitizeMTLSWhitelist(&ProxiedTraefikConfig{}, ours)
	})
}

// TestFetchPangolinConfigFailures checks how each way of failing to read
// Pangolin's configuration is reported.
func TestFetchPangolinConfigFailures(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		url     func(t *testing.T, served string) string
		wantErr string
	}{
		{name: "a body that is not JSON", body: `not json`, wantErr: "failed to decode Pangolin response"},
		{name: "an address that is not one", url: func(*testing.T, string) string { return "http://bad host" }, wantErr: "failed to build the upstream request"},
		{name: "a Pangolin that cannot be reached", url: func(t *testing.T, _ string) string { return unreachableURL(t) }, wantErr: "HTTP request failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()
			url := server.URL
			if tt.url != nil {
				url = tt.url(t, server.URL)
			}
			_, err := NewConfigProxy(newTestDB(t), nil, url).fetchPangolinConfig(context.Background())
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("fetchPangolinConfig() error = %v, want one naming %q", err, tt.wantErr)
			}
		})
	}
}

// TestFetchPangolinConfigAddress checks the address Pangolin's configuration
// is read from: the configured one, with or without its /api/v1 part, or
// PANGOLIN_URL when none is configured.
func TestFetchPangolinConfigAddress(t *testing.T) {
	var path atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path.Store(r.URL.Path)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()

	tests := []struct {
		name       string
		configured string
		env        string
	}{
		{"a base address", server.URL, ""},
		{"an address with a trailing slash", server.URL + "/", ""},
		{"an address with /api/v1", server.URL + "/api/v1", ""},
		{"from PANGOLIN_URL", "", server.URL},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("PANGOLIN_URL", tt.env)
			t.Setenv("LOG_LEVEL", "info")
			path.Store("")
			config, err := NewConfigProxy(newTestDB(t), nil, tt.configured).fetchPangolinConfig(context.Background())
			if err != nil {
				t.Fatalf("fetchPangolinConfig() error = %v", err)
			}
			if path.Load() != "/api/v1/traefik-config" {
				t.Errorf("path = %v, want /api/v1/traefik-config", path.Load())
			}
			if config.HTTP == nil || config.HTTP.Routers == nil {
				t.Error("the configuration's maps were not made")
			}
		})
	}
}

// TestGetMergedConfigServesTheLastConfigWhenPangolinFails checks that a
// configuration already built is served again when Pangolin stops answering,
// rather than taking every router offline.
func TestGetMergedConfigServesTheLastConfigWhenPangolinFails(t *testing.T) {
	var down atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(`{"http":{"routers":{"r":{"rule":"Host(` + "`a.example.com`" + `)","service":"s"}}}}`))
	}))
	defer server.Close()

	cp := NewConfigProxy(newTestDB(t), nil, server.URL)
	first, err := cp.GetMergedConfig(context.Background())
	if err != nil {
		t.Fatalf("first GetMergedConfig() error = %v", err)
	}
	down.Store(true)
	// Time-based expiry is not a policy invalidation.
	cp.cacheExpiry = time.Now().Add(-time.Second)
	second, err := cp.GetMergedConfig(context.Background())
	if err != nil {
		t.Fatalf("GetMergedConfig() with Pangolin down error = %v", err)
	}
	if second != first {
		t.Error("the configuration served with Pangolin down is not the last one built")
	}
	cp.InvalidateCache()
	if config, err := cp.GetMergedConfig(context.Background()); err == nil || config != nil {
		t.Fatalf("poll after a policy invalidation = %v, %v; want an error rather than the superseded policy", config, err)
	}

	fresh := NewConfigProxy(newTestDB(t), nil, server.URL)
	if _, err := fresh.GetMergedConfig(context.Background()); err == nil || !strings.Contains(err.Error(), "status 502") {
		t.Errorf("GetMergedConfig() with nothing built error = %v, want the upstream status", err)
	}
}

// TestMapToOrderedRouterKeepsWhatItCannotRead checks that router fields of a
// shape the ordered form does not name are served as they arrived.
func TestMapToOrderedRouterKeepsWhatItCannotRead(t *testing.T) {
	router := map[string]interface{}{
		"entryPoints": []interface{}{},
		"middlewares": "auth",
		"service":     "",
		"rule":        42.0,
		"priority":    "high",
		"tls": map[string]interface{}{
			"certResolver": 7.0,
			"domains":      []string{"a.example.com"},
			"options":      "",
		},
	}
	ordered := (&ConfigProxy{}).mapToOrderedRouter(router)
	for _, field := range []string{"entryPoints", "middlewares", "service", "rule", "priority"} {
		if jsonOf(t, ordered.Raw[field]) != jsonOf(t, router[field]) {
			t.Errorf("%s = %v, want %v kept", field, ordered.Raw[field], router[field])
		}
	}
	if ordered.TLS == nil {
		t.Fatal("tls was not read as an object")
	}
	if ordered.TLS.Raw["certResolver"] != 7.0 || ordered.TLS.Raw["options"] != "" {
		t.Errorf("tls raw = %v, want certResolver and options kept", ordered.TLS.Raw)
	}
	if jsonOf(t, ordered.TLS.Domains) != `["a.example.com"]` {
		t.Errorf("tls domains = %v, want the one domain", ordered.TLS.Domains)
	}

	flag := (&ConfigProxy{}).mapToOrderedRouter(map[string]interface{}{"tls": true})
	if flag.Raw["tls"] != true || flag.TLS != nil {
		t.Errorf("tls true = %v / %v, want it kept as it is", flag.Raw, flag.TLS)
	}
}

// TestRouterListsOfEachShape checks the entry points and middlewares read
// from a router whatever list type holds them.
func TestRouterListsOfEachShape(t *testing.T) {
	tests := []struct {
		name  string
		value interface{}
		want  []string
	}{
		{"absent", nil, nil},
		{"decoded JSON", []interface{}{"a", 1.0, "b"}, []string{"a", "b"}},
		{"strings", []string{"a", "b"}, []string{"a", "b"}},
		{"another type", "a", nil},
	}
	cp := &ConfigProxy{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router := map[string]interface{}{}
			if tt.value != nil {
				router["entryPoints"] = tt.value
				router["middlewares"] = tt.value
			}
			if got := cp.getRouterEntryPoints(router); !slices.Equal(got, tt.want) {
				t.Errorf("entry points = %v, want %v", got, tt.want)
			}
			if got := cp.getRouterMiddlewares(router); !slices.Equal(got, tt.want) {
				t.Errorf("middlewares = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestMapToOrderedTLSKeepsEveryDomainShape checks that TLS domains reach the
// served config whole whatever shape the upstream decoded them into, so a
// wildcard certificate's main and sans entries are never dropped (#112).
func TestMapToOrderedTLSKeepsEveryDomainShape(t *testing.T) {
	tests := []struct {
		name    string
		domains interface{}
		want    string
	}{
		{
			name: "objects in a generic list",
			domains: []interface{}{
				map[string]interface{}{"main": "example.com", "sans": []interface{}{"*.example.com"}},
				map[string]interface{}{"main": "example.org"},
			},
			want: `{"domains":[{"main":"example.com","sans":["*.example.com"]},{"main":"example.org"}]}`,
		},
		{
			name: "strings and objects mixed",
			domains: []interface{}{
				"plain.example.com",
				map[string]interface{}{"main": "example.com", "sans": []interface{}{"*.example.com"}},
			},
			want: `{"domains":["plain.example.com",{"main":"example.com","sans":["*.example.com"]}]}`,
		},
		{
			name:    "plain strings",
			domains: []string{"a.example.com", "b.example.com"},
			want:    `{"domains":["a.example.com","b.example.com"]}`,
		},
		{
			name: "typed list of objects",
			domains: []map[string]interface{}{
				{"main": "example.net", "sans": []string{"www.example.net"}},
			},
			want: `{"domains":[{"main":"example.net","sans":["www.example.net"]}]}`,
		},
		{
			name:    "empty list",
			domains: []interface{}{},
			want:    `{"domains":[]}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ordered := (&ConfigProxy{}).mapToOrderedTLS(map[string]interface{}{"domains": tt.domains})
			if got := jsonOf(t, ordered); got != tt.want {
				t.Errorf("tls = %s, want %s", got, tt.want)
			}
		})
	}
}

// TestASupersededBuildIsNotServed checks both invalidation and overlapping polls.
func TestASupersededBuildIsNotServed(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)

	var hits atomic.Int32
	entered := make(chan int32, 4)
	release := map[int32]chan struct{}{1: make(chan struct{}), 2: make(chan struct{})}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		entered <- n
		if ch, ok := release[n]; ok {
			<-ch
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"http":{"routers":{"r%d":{"rule":"Host(`+"`a.example.test`"+`)","service":"s"}},"services":{"s":{"loadBalancer":{"servers":[{"url":"http://10.0.0.1"}]}}}}}`, n)
	}))
	defer server.Close()
	cp := newProxyAt(t, db, cm, server.URL)
	cp.httpClient = server.Client()
	cp.cacheDuration = time.Hour

	// A change lands while the first build is running.
	done := make(chan error, 1)
	go func() {
		config, err := cp.GetMergedConfig(context.Background())
		if config != nil {
			err = fmt.Errorf("the first caller got superseded config: %v", config.HTTP.Routers)
		}
		done <- err
	}()
	<-entered
	cp.InvalidateCache()
	close(release[1])
	if err := <-done; err == nil || !strings.Contains(err.Error(), "configuration changed during the build") {
		t.Fatalf("the first caller got %v, want an invalidated build error", err)
	}

	// Two builds overlap; the later one finishes first.
	first := make(chan *ProxiedTraefikConfig)
	go func() {
		config, _ := cp.GetMergedConfig(context.Background())
		first <- config
	}()
	select {
	case n := <-entered:
		if n != 2 {
			t.Fatalf("build %d started, want build 2", n)
		}
	case config := <-first:
		t.Fatalf("the cache answered with %v; the build overtaken by the change was cached", config.HTTP.Routers)
	case <-time.After(10 * time.Second):
		t.Fatal("no build started after the change")
	}
	second, err := cp.GetMergedConfig(context.Background())
	if err != nil || second.HTTP.Routers["r3"] == nil {
		t.Fatalf("the second build = %v, %v; want upstream answer 3", second, err)
	}
	<-entered
	close(release[2])
	if config := <-first; config == nil || config.HTTP.Routers["r3"] == nil {
		t.Fatalf("the slower caller got %v, want the current result", config)
	}

	cached, err := cp.GetMergedConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 3 || cached.HTTP.Routers["r3"] == nil {
		t.Errorf("after both builds: %d upstream reads and routers %v; want 3 reads and the later build cached", hits.Load(), cached.HTTP.Routers)
	}
}

func TestCredentialsAreNotFollowedToPlainHTTP(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("the credentials reached a plain http address through a redirect")
		}
	}))
	defer plain.Close()
	// The address the redirect names: a public host over plain http.
	target := "http://203.0.113.7/next"

	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer tok")
	if err := credentialRedirectPolicy(req, []*http.Request{{}}); err == nil {
		t.Error("a redirect carrying credentials to plain http on a public host was followed")
	}
	req.Header.Del("Authorization")
	if err := credentialRedirectPolicy(req, []*http.Request{{}}); err != nil {
		t.Errorf("a redirect with no credentials was refused: %v", err)
	}
	if err := credentialRedirectPolicy(req, make([]*http.Request, maxRedirects)); err == nil {
		t.Error("more redirects than Go allows were followed")
	}

	// Both pooled clients use the policy.
	if GetHTTPClient().CheckRedirect == nil || HTTPClientWithTimeout(time.Second).CheckRedirect == nil {
		t.Error("a pooled client has no redirect policy")
	}

	// A redirect to a private address over http keeps working.
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL, http.StatusFound)
	}))
	defer redirect.Close()
	req, _ = http.NewRequest(http.MethodGet, redirect.URL, nil)
	resp, err := GetHTTPClient().Do(req)
	if err != nil {
		t.Fatalf("a redirect with no credentials failed: %v", err)
	}
	resp.Body.Close()
}
