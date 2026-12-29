package services

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hhftechnology/middleware-manager/database"
)

// coverageProxySetup serves one router, on the given entry points, with
// crowdsec@file assigned to it from another provider.
func coverageProxySetup(t *testing.T, entrypoints ...string) (*database.DB, *httptest.Server) {
	t.Helper()
	db := newTestDB(t)
	for _, statement := range []string{
		`INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints)
		 VALUES ('res-1', 'router-1', 'app.example.com', 'app-svc', 'org', 'site', 'active', '` + strings.Join(entrypoints, ",") + `')`,
		`INSERT INTO resource_external_middlewares (resource_id, middleware_name, priority) VALUES ('res-1', 'crowdsec@file', 150)`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"http": map[string]interface{}{
			"routers": map[string]interface{}{"router-1": map[string]interface{}{
				"rule": "Host(`app.example.com`)", "service": "app-svc", "entryPoints": entrypoints, "middlewares": []string{"badger"},
			}},
			"services": map[string]interface{}{"app-svc": map[string]interface{}{
				"loadBalancer": map[string]interface{}{"servers": []map[string]string{{"url": "http://10.0.0.1"}}},
			}},
		}})
	}))
	t.Cleanup(server.Close)
	return db, server
}

// servedWithSnapshot builds the configuration with the snapshot and returns
// router-1's middlewares and the entry point warnings.
func servedWithSnapshot(t *testing.T, snapshot *EntrypointSnapshot, entrypoints ...string) ([]string, []string) {
	t.Helper()
	db, server := coverageProxySetup(t, entrypoints...)
	cp := newProxyAt(t, db, newTestConfigManager(t), server.URL)
	cp.httpClient = server.Client()
	cp.SetEntrypointSource(func() *EntrypointSnapshot { return snapshot })
	config, err := cp.GetMergedConfig(context.Background())
	if err != nil {
		t.Fatalf("GetMergedConfig() error = %v", err)
	}
	var codes []string
	for _, w := range cp.Warnings() {
		if strings.HasPrefix(w.Code, "entrypoint_") {
			codes = append(codes, w.Code+" "+w.Middleware)
		}
	}
	return serveConfig(t, config).routerMiddlewares(t, "router-1"), codes
}

func crowdsecOn(source string, readAt time.Time, status string, entrypoints ...string) *EntrypointSnapshot {
	s := &EntrypointSnapshot{Source: source, ReadAt: readAt, kinds: map[string]string{"crowdsec@file": "crowdsec"}}
	for _, name := range entrypoints {
		s.Entrypoints = append(s.Entrypoints, EntrypointInfo{Name: name, Middlewares: []EntrypointMiddleware{
			{Ref: "crowdsec@file", Kind: "crowdsec", Status: status},
		}})
	}
	return s
}

// Traefik attaches an entry point's middlewares per entry point. A router on
// web and websecure keeps its own CrowdSec when only websecure adds it, or web
// would run without it.
func TestConfigProxyKeepsAMiddlewareOnlySomeEntrypointsAdd(t *testing.T) {
	snapshot := crowdsecOn(EntrypointSourceTraefikAPI, time.Now(), "enabled", "websecure")
	got, codes := servedWithSnapshot(t, snapshot, "web", "websecure")
	if want := []string{"crowdsec@file", "badger"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("router-1 middlewares = %v, want %v", got, want)
	}
	if want := []string{"entrypoint_partial crowdsec@file"}; !reflect.DeepEqual(codes, want) {
		t.Fatalf("warnings = %v, want %v", codes, want)
	}

	// Every entry point confirmed: left out, as before.
	got, codes = servedWithSnapshot(t, crowdsecOn(EntrypointSourceTraefikAPI, time.Now(), "enabled", "web", "websecure"), "web", "websecure")
	if want := []string{"badger"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("router-1 middlewares with both entry points adding it = %v, want %v", got, want)
	}
	if want := []string{"entrypoint_duplicate crowdsec@file"}; !reflect.DeepEqual(codes, want) {
		t.Fatalf("warnings = %v, want %v", codes, want)
	}
}

// What the static file says, what Traefik read long ago, and a middleware
// Traefik reports as not working are never reason enough to take an assigned
// middleware off a router. They only warn.
func TestConfigProxyNeverDropsOnAnUnconfirmedEntrypoint(t *testing.T) {
	for name, snapshot := range map[string]*EntrypointSnapshot{
		"static file":  crowdsecOn(EntrypointSourceStaticFile, time.Now(), "unknown", "websecure"),
		"stale read":   crowdsecOn(EntrypointSourceTraefikAPI, time.Now().Add(-10*time.Minute), "enabled", "websecure"),
		"missing":      crowdsecOn(EntrypointSourceTraefikAPI, time.Now(), "missing", "websecure"),
		"not working":  crowdsecOn(EntrypointSourceTraefikAPI, time.Now(), "error", "websecure"),
		"never read":   crowdsecOn(EntrypointSourceTraefikAPI, time.Time{}, "enabled", "websecure"),
		"future clock": crowdsecOn(EntrypointSourceTraefikAPI, time.Now().Add(10*time.Minute), "enabled", "websecure"),
	} {
		t.Run(name, func(t *testing.T) {
			got, codes := servedWithSnapshot(t, snapshot, "websecure")
			if want := []string{"crowdsec@file", "badger"}; !reflect.DeepEqual(got, want) {
				t.Fatalf("router-1 middlewares = %v, want %v", got, want)
			}
			if want := []string{"entrypoint_unconfirmed crowdsec@file"}; !reflect.DeepEqual(codes, want) {
				t.Fatalf("warnings = %v, want %v", codes, want)
			}
		})
	}
}

// A router with no entry points is put on Traefik's default ones, which are
// not known here, so nothing is left out.
func TestConfigProxyKeepsAMiddlewareOnARouterWithNoEntrypoints(t *testing.T) {
	got, codes := servedWithSnapshot(t, crowdsecOn(EntrypointSourceTraefikAPI, time.Now(), "enabled", "websecure"))
	if want := []string{"crowdsec@file", "badger"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("router-1 middlewares = %v, want %v", got, want)
	}
	if want := []string{"entrypoint_unconfirmed crowdsec@file"}; !reflect.DeepEqual(codes, want) {
		t.Fatalf("warnings = %v, want %v", codes, want)
	}
}

func TestEntrypointCoverage(t *testing.T) {
	now := time.Now()
	api := func(status string, eps ...string) *EntrypointSnapshot {
		return crowdsecOn(EntrypointSourceTraefikAPI, now, status, eps...)
	}
	for _, tc := range []struct {
		name     string
		snapshot *EntrypointSnapshot
		router   []string
		want     EntrypointCoverage
	}{
		{"nil", nil, []string{"websecure"}, CoverageNone},
		{"not added", api("enabled", "web"), []string{"websecure"}, CoverageNone},
		{"every entry point", api("enabled", "web", "websecure"), []string{"websecure", " web", "websecure"}, CoverageFull},
		{"one of two", api("enabled", "websecure"), []string{"web", "websecure"}, CoveragePartial},
		{"static", crowdsecOn(EntrypointSourceStaticFile, now, "unknown", "websecure"), []string{"websecure"}, CoverageUnconfirmed},
		{"stale", crowdsecOn(EntrypointSourceTraefikAPI, now.Add(-EntrypointFreshFor-time.Second), "enabled", "websecure"), []string{"websecure"}, CoverageUnconfirmed},
		{"missing", api("missing", "websecure"), []string{"websecure"}, CoverageUnconfirmed},
		{"no router entry points", api("enabled", "websecure"), nil, CoverageUnconfirmed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.snapshot.Coverage(tc.router, "crowdsec@file", now); got != tc.want {
				t.Fatalf("Coverage() = %v, want %v", got, tc.want)
			}
		})
	}
}

// Losing Traefik's API turns a confirmed snapshot into an unconfirmed one
// with the same middlewares. That changes what is served, so it ends the cache.
func TestEntrypointReaderEndsTheCacheWhenConfirmationIsLost(t *testing.T) {
	a := crowdsecOn(EntrypointSourceTraefikAPI, time.Now(), "enabled", "websecure")
	b := crowdsecOn(EntrypointSourceStaticFile, time.Now(), "unknown", "websecure")
	if sameSnapshot(a, b) {
		t.Fatal("a snapshot Traefik confirmed and one only the static file gives are the same")
	}
	c := crowdsecOn(EntrypointSourceTraefikAPI, time.Now(), "missing", "websecure")
	if sameSnapshot(a, c) {
		t.Fatal("an enabled and a missing entry point middleware are the same")
	}
	if !sameSnapshot(a, crowdsecOn(EntrypointSourceTraefikAPI, time.Now().Add(time.Second), "enabled", "websecure")) {
		t.Fatal("two reads with the same answer differ")
	}
}
