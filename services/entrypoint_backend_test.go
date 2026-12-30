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

// TestAPluginKeyedLikeABuiltInIsStillAPlugin covers a plugin whose key is a
// built-in's name, such as headers: Traefik reports its plugin settings, so
// its backend is not checked, and a Tap, which can refuse requests when its
// record service is down, is not taken for working either. The settings are
// not kept from the read.
func TestAPluginKeyedLikeABuiltInIsStillAPlugin(t *testing.T) {
	entrypoints := []map[string]any{{"name": "websecure", "http": map[string]any{
		"middlewares": []string{"shady@file", "tap@file", "plain@file"},
	}}}
	middlewares := []map[string]any{
		{"name": "shady@file", "provider": "file", "type": "headers", "status": "enabled",
			"plugin": map[string]any{"headers": map[string]any{"apiKey": "secret-plugin-key"}}},
		{"name": "tap@file", "provider": "file", "type": "tap", "status": "enabled"},
		{"name": "plain@file", "provider": "file", "type": "headers", "status": "enabled"},
	}
	fetcher := traefikAPI(t, entrypoints, middlewares)
	r := NewEntrypointReader(func() *TraefikFetcher { return fetcher }, nil, nil)
	r.Refresh(context.Background())
	want := []EntrypointMiddleware{
		{Ref: "shady@file", Kind: "headers", Status: "enabled", Backend: BackendUnchecked},
		{Ref: "tap@file", Kind: "tap", Status: "enabled", Backend: BackendUnchecked},
		{Ref: "plain@file", Kind: "headers", Status: "enabled"},
	}
	if got := r.Snapshot().Middlewares([]string{"websecure"}); !reflect.DeepEqual(got, want) {
		t.Fatalf("websecure middlewares = %+v, want %+v", got, want)
	}
	full, err := fetcher.FetchFullData(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, mw := range full.HTTPMiddlewares {
		if mw.Name == "shady@file" && (!mw.IsPlugin || mw.Config != nil) {
			t.Errorf("shady@file = %+v, want marked a plugin with no settings kept", mw)
		}
	}
}

// TestEveryBuiltInMiddlewareIsKnown covers Traefik v3.8's own middlewares,
// encodedCharacters among them, which call no backend of their own, apart
// from ForwardAuth and Tap, which do.
func TestEveryBuiltInMiddlewareIsKnown(t *testing.T) {
	for _, kind := range []string{"encodedcharacters", "headers", "ratelimit"} {
		if callsOwnBackend(kind, false) {
			t.Errorf("callsOwnBackend(%q) = true, want a built-in", kind)
		}
	}
	for _, kind := range []string{"forwardauth", "tap", "crowdsec"} {
		if !callsOwnBackend(kind, false) {
			t.Errorf("callsOwnBackend(%q) = false, want its backend unchecked", kind)
		}
	}
}
