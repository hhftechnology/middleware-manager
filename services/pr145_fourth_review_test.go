package services

import (
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// CodeRabbit's fourth review of PR 145: the base kept for a rebuild was not
// tied to the setup it was read under. When the cache was invalidated during
// the build, as a data-source change does, the rebuild merged the old
// source's answer again and published it as current. It now reads the source
// configured now.
func TestARebuildAfterAnInvalidationReadsTheSourceAgain(t *testing.T) {
	var switched atomic.Bool
	var hits atomic.Int32
	cp := omissionSetupServing(t, func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		answer := omissionAnswer
		if switched.Load() {
			answer = strings.Replace(omissionAnswer, `"router-1":`, `"router-2":{"rule":"Host(`+"`new.example.com`"+`)","service":"app-svc"},"router-1":`, 1)
		}
		_, _ = w.Write([]byte(answer))
	})
	expireDuringFirstBuild(t, cp, func() {
		switched.Store(true)
		cp.InvalidateCache()
	})

	config, err := cp.GetMergedConfig(t.Context())
	if err != nil {
		t.Fatalf("GetMergedConfig() error = %v", err)
	}
	if _, ok := serveConfig(t, config).routers["router-2"]; !ok {
		t.Fatal("the answer is the old source's, want the one read after the invalidation")
	}
	if n := hits.Load(); n != 2 {
		t.Fatalf("Pangolin was asked %d times, want twice", n)
	}
}

// The rebuild itself was published without checking the Traefik read it left
// a middleware out on, so a read that stopped counting while the rebuild ran
// still left the middleware out of that answer. The check is now part of
// publishing a build: such an answer is not given.
func TestARebuildIsNotAnsweredWithAnOmissionThatExpiredWhileItRan(t *testing.T) {
	var fail atomic.Bool
	cp := omissionSetup(t, &fail)
	start := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	clock := start
	var readAt time.Time
	cp.now = func() time.Time { return clock }
	// Each build reads Traefik just inside its two minutes, and the read
	// stops counting once that build has merged.
	cp.SetEntrypointSource(func() *EntrypointSnapshot {
		s := entrypointSnapshot()
		readAt = clock.Add(time.Millisecond - EntrypointFreshFor)
		s.ReadAt = readAt
		return s
	})
	builds := 0
	afterMerge = func() {
		builds++
		clock = readAt.Add(EntrypointFreshFor + time.Millisecond)
	}
	t.Cleanup(func() { afterMerge = nil })

	config, err := cp.GetMergedConfig(t.Context())
	if builds != 2 {
		t.Fatalf("%d builds ran, want the first and its rebuild", builds)
	}
	if err == nil {
		if got := serveConfig(t, config).routerMiddlewares(t, "router-1"); !slices.Contains(got, "crowdsec@file") {
			t.Fatalf("router-1 = %v, answered without crowdsec@file on a read that no longer counts", got)
		}
	}
}
