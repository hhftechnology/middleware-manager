package services

import (
	"slices"
	"testing"
	"time"
)

// CodeRabbit's fifth review of PR 145: while Pangolin cannot be read, the
// last good build's left-out middlewares come back once their Traefik read
// stops counting, from Pangolin's last answer. A standalone build kept no
// such answer, so while Traefik's routers could not be read, its routers
// stayed without their own middleware. The last router read is now kept
// with the build and merged again.
func TestAStandaloneLeftOutMiddlewareComesBackWhileTraefikCannotBeRead(t *testing.T) {
	f := newStandaloneFixture(t, runningRoutersJSON)
	f.addResource(t, "whoami", "whoami", "app.example.com", 0)
	mustExec(t, f.db, `INSERT INTO resource_external_middlewares (resource_id, middleware_name, priority) VALUES ('whoami', 'crowdsec@file', 150)`)
	readAt := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	clock := readAt.Add(time.Minute)
	f.cp.now = func() time.Time { return clock }
	f.cp.SetEntrypointSource(func() *EntrypointSnapshot {
		s := entrypointSnapshot()
		s.ReadAt = readAt
		return s
	})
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

	f.traefikFails.Store(true)
	clock = readAt.Add(EntrypointFreshFor + time.Millisecond)
	config, err = f.cp.GetMergedConfig(t.Context())
	if err != nil {
		t.Fatalf("GetMergedConfig() error = %v, want the last good build", err)
	}
	if !withCrowdsec(config) {
		t.Fatal("no copy has crowdsec@file once the Traefik read stopped counting")
	}
}
