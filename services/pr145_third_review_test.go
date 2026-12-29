package services

import (
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

// expireDuringFirstBuild sets the proxy's clock just inside a Traefik read's
// two minutes, has the entry point add crowdsec@file, and moves the clock
// past them, and then calls fail, once the first build has merged.
func expireDuringFirstBuild(t *testing.T, cp *ConfigProxy, fail func()) {
	t.Helper()
	readAt := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	clock := readAt.Add(EntrypointFreshFor - time.Millisecond)
	cp.now = func() time.Time { return clock }
	cp.SetEntrypointSource(func() *EntrypointSnapshot {
		s := entrypointSnapshot()
		s.ReadAt = readAt
		return s
	})
	ran := false
	afterMerge = func() {
		if !ran {
			ran = true
			clock = readAt.Add(EntrypointFreshFor + time.Millisecond)
			fail()
		}
	}
	t.Cleanup(func() { afterMerge = nil })
}

// CodeRabbit's third review of PR 145: the build made again because its
// Traefik read stopped counting fetched Pangolin a second time, so a failed
// second fetch threw away the first one's good answer. It now merges the
// first answer again.
func TestARebuildReusesPangolinsFirstAnswer(t *testing.T) {
	var fail atomic.Bool
	var hits atomic.Int32
	cp := countedOmissionSetup(t, &fail, &hits)
	expireDuringFirstBuild(t, cp, func() { fail.Store(true) })

	config, err := cp.GetMergedConfig(t.Context())
	if err != nil {
		t.Fatalf("GetMergedConfig() error = %v, want the first answer merged again", err)
	}
	if got := serveConfig(t, config).routerMiddlewares(t, "router-1"); !slices.Contains(got, "crowdsec@file") {
		t.Fatalf("router-1 = %v, want its own crowdsec@file", got)
	}
	if n := hits.Load(); n != 1 {
		t.Fatalf("Pangolin was asked %d times, want once", n)
	}
}

// The same in standalone mode: the running routers read for the first build
// are copied again, without asking Traefik a second time.
func TestAStandaloneRebuildReusesTheFirstRead(t *testing.T) {
	f := newStandaloneFixture(t, runningRoutersJSON)
	f.addResource(t, "whoami", "whoami", "app.example.com", 0)
	mustExec(t, f.db, `INSERT INTO resource_external_middlewares (resource_id, middleware_name, priority) VALUES ('whoami', 'crowdsec@file', 150)`)
	expireDuringFirstBuild(t, f.cp, func() { f.traefikFails.Store(true) })

	config, err := f.cp.GetMergedConfig(t.Context())
	if err != nil {
		t.Fatalf("GetMergedConfig() error = %v, want the first read copied again", err)
	}
	served := serveConfig(t, config)
	var found bool
	for name := range served.routers {
		found = found || slices.Contains(served.routerMiddlewares(t, name), "crowdsec@file")
	}
	if !found {
		t.Fatal("no copy has its own crowdsec@file")
	}
	if n := f.traefikHits.Load(); n != 1 {
		t.Fatalf("Traefik was asked %d times, want once", n)
	}
}
