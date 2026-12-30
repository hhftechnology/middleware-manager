package services

import (
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

// CodeRabbit's seventh review of PR 145: when the upstream could not be
// read, the fallback compared the last good build with the entry point
// reading counted before the fetch. A reading that changed during the fetch
// went unseen, so the build went out once without being merged against it.
// The fallback now goes by the reading counted after the fetch.
func TestAFallbackGoesByTheReadingAfterTheFetch(t *testing.T) {
	var cp *ConfigProxy
	var calls atomic.Int32
	var covered atomic.Bool
	covered.Store(true)
	cp = omissionSetupServing(t, func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			_, _ = w.Write([]byte(omissionAnswer))
			return
		}
		// Traefik's entry points are read again while Pangolin fails:
		// they no longer add crowdsec@file.
		covered.Store(false)
		cp.CoverageChanged()
		http.Error(w, "down", http.StatusBadGateway)
	})
	readAt := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	clock := readAt.Add(time.Second)
	cp.now = func() time.Time { return clock }
	cp.SetEntrypointSource(func() *EntrypointSnapshot {
		if !covered.Load() {
			return &EntrypointSnapshot{Source: EntrypointSourceNone}
		}
		s := entrypointSnapshot()
		s.ReadAt = readAt
		return s
	})

	config, err := cp.GetMergedConfig(t.Context())
	if err != nil {
		t.Fatalf("first GetMergedConfig() error = %v", err)
	}
	if got := serveConfig(t, config).routerMiddlewares(t, "router-1"); slices.Contains(got, "crowdsec@file") {
		t.Fatalf("router-1 = %v, want crowdsec@file left to the entry point", got)
	}

	// The cache ends, while the Traefik read still counts.
	clock = readAt.Add(10 * time.Second)
	config, err = cp.GetMergedConfig(t.Context())
	if err != nil {
		t.Fatalf("GetMergedConfig() error = %v, want the last good build", err)
	}
	if got := serveConfig(t, config).routerMiddlewares(t, "router-1"); !slices.Contains(got, "crowdsec@file") {
		t.Fatalf("router-1 = %v, want its own crowdsec@file once the entry point no longer adds it", got)
	}
}
