package services

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/hhftechnology/middleware-manager/internal/testutil/fakeupstream"
)

// failingTraefikAPI is traefikAPI that answers 503 to everything while fail
// is set, as Traefik does while it restarts.
func failingTraefikAPI(t *testing.T, fail *atomic.Bool, entrypoints, middlewares any) *TraefikFetcher {
	t.Helper()
	handler, err := fakeupstream.Handler(fakeupstream.Options{})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case fail.Load():
			http.Error(w, "traefik is restarting", http.StatusServiceUnavailable)
		case r.URL.Path == "/api/entrypoints":
			_ = json.NewEncoder(w).Encode(entrypoints)
		case r.URL.Path == "/api/http/middlewares":
			_ = json.NewEncoder(w).Encode(middlewares)
		default:
			handler.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(server.Close)
	fetcher := newTraefikFetcherForTest(t, server)
	// Each refresh reads Traefik again, as the reader's own interval
	// outlasts the fetcher's.
	fetcher.minInterval = 0
	return fetcher
}

// CodeRabbit's sixth review of PR 145: the entry point reader ended the
// cache by invalidating it, which also dropped the last good build and its
// base. In standalone mode Traefik's routers and its entry points are read
// from the same API, so in an ordinary outage there was nothing left to fall
// back on and the poll got an error. The reader now only ends the cache, and
// the last good build is merged again against what it reads now.
func TestAStandaloneOutageGivesALeftOutMiddlewareBack(t *testing.T) {
	f := newStandaloneFixture(t, runningRoutersJSON)
	f.addResource(t, "whoami", "whoami", "app.example.com", 0)
	mustExec(t, f.db, `INSERT INTO resource_external_middlewares (resource_id, middleware_name, priority) VALUES ('whoami', 'crowdsec@file', 150)`)
	var readerFails atomic.Bool
	fetcher := failingTraefikAPI(t, &readerFails,
		[]map[string]any{{"name": "websecure", "http": map[string]any{"middlewares": []string{"crowdsec@file"}}}},
		[]map[string]any{{"name": "crowdsec@file", "provider": "file", "type": "crowdsec", "status": "enabled"}})
	reader := NewEntrypointReader(func() *TraefikFetcher { return fetcher }, nil, f.cp.CoverageChanged)
	reader.Refresh(t.Context())
	f.cp.SetEntrypointSource(reader.Snapshot)
	withCrowdsec := func(config *ProxiedTraefikConfig) bool {
		served := serveConfig(t, config)
		for name := range served.routers {
			if slices.Contains(served.routerMiddlewares(t, name), "crowdsec@file") {
				return true
			}
		}
		return false
	}

	config, err := f.cp.GetMergedConfig(t.Context())
	if err != nil {
		t.Fatalf("first GetMergedConfig() error = %v", err)
	}
	if withCrowdsec(config) {
		t.Fatal("crowdsec@file is on a copy while the entry point adds it")
	}

	// Traefik stops answering: the reader reads nothing from it, and the
	// running routers cannot be read either.
	readerFails.Store(true)
	f.traefikFails.Store(true)
	reader.Refresh(t.Context())
	config, err = f.cp.GetMergedConfig(t.Context())
	if err != nil {
		t.Fatalf("GetMergedConfig() error = %v, want the last good build merged again", err)
	}
	if !withCrowdsec(config) {
		t.Fatal("no copy has crowdsec@file once the entry point's middlewares could not be read")
	}
}

// What the entry points add changing while a build runs still keeps that
// build from being published, as the invalidation did.
func TestABuildMergedBeforeACoverageChangeIsNotPublished(t *testing.T) {
	var fail atomic.Bool
	cp := omissionSetup(t, &fail)
	cp.SetEntrypointSource(entrypointSnapshot)
	ran := false
	afterMerge = func() {
		if !ran {
			ran = true
			cp.CoverageChanged()
		}
	}
	t.Cleanup(func() { afterMerge = nil })

	if _, err := cp.GetMergedConfig(t.Context()); err == nil {
		t.Fatal("a build merged before what the entry points add changed was published")
	}
}
