package services

import (
	"context"
	"reflect"
	"testing"
)

// TestEnabledSaysLoadedNotReachingItsBackend covers a CrowdSec bouncer whose
// LAPI cannot be reached: Traefik still reports it enabled, so the status
// says its backend is not checked rather than that it works. A built-in
// middleware Traefik enabled needs nothing else to work.
func TestEnabledSaysLoadedNotReachingItsBackend(t *testing.T) {
	entrypoints := []map[string]any{{"name": "websecure", "http": map[string]any{
		"middlewares": []string{"crowdsec@file", "auth@file", "secure@file", "broken@file", "ghost@file"},
	}}}
	middlewares := []map[string]any{
		{"name": "crowdsec@file", "provider": "file", "type": "crowdsec", "status": "enabled"},
		{"name": "auth@file", "provider": "file", "type": "forwardAuth", "status": "enabled"},
		{"name": "secure@file", "provider": "file", "type": "headers", "status": "enabled"},
		{"name": "broken@file", "provider": "file", "type": "bouncer", "status": "disabled"},
	}
	fetcher := traefikAPI(t, entrypoints, middlewares)
	r := NewEntrypointReader(func() *TraefikFetcher { return fetcher }, nil, nil)
	r.Refresh(context.Background())
	want := []EntrypointMiddleware{
		{Ref: "crowdsec@file", Kind: "crowdsec", Status: "enabled", Backend: BackendUnchecked},
		{Ref: "auth@file", Kind: "forwardauth", Status: "enabled", Backend: BackendUnchecked},
		{Ref: "secure@file", Kind: "headers", Status: "enabled"},
		{Ref: "broken@file", Kind: "bouncer", Status: "error"},
		{Ref: "ghost@file", Status: "missing"},
	}
	s := r.Snapshot()
	if got := s.Middlewares([]string{"websecure"}); !reflect.DeepEqual(got, want) {
		t.Fatalf("websecure middlewares = %+v, want %+v", got, want)
	}
	// What is left off a router does not change: the bouncer still loaded.
	if got := s.Coverage([]string{"websecure"}, "crowdsec@file", s.ReadAt); got != CoverageFull {
		t.Errorf("coverage of crowdsec@file = %v, want full", got)
	}
}
