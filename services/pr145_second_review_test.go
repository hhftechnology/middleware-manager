package services

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

// CodeRabbit's second review of PR 145 (major): resource discovery reads every
// page of Traefik's routers, but the reader the standalone copies are built
// from read only the first, so a middleware on a router past the first 100
// never reached Traefik.
func TestRunningHTTPRoutersReadsEveryPage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var page []map[string]any
		switch r.URL.Query().Get("page") {
		case "", "1":
			for i := range 100 {
				page = append(page, map[string]any{"name": fmt.Sprintf("r%03d@docker", i), "rule": "Host(`a.test`)", "ruleSyntax": "v3"})
			}
			w.Header().Set("X-Next-Page", "2")
		case "2":
			page = []map[string]any{{"name": "last@docker", "rule": "Host(`last.test`)", "ruleSyntax": "v3"}}
			w.Header().Set("X-Next-Page", "1")
		}
		_ = json.NewEncoder(w).Encode(page)
	}))
	t.Cleanup(server.Close)
	routers, err := newTraefikFetcherForTest(t, server).RunningHTTPRouters(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(routers) != 101 {
		t.Fatalf("%d routers read, want 101 over two pages", len(routers))
	}
	last := routers[100]
	if last["name"] != "last@docker" || last["ruleSyntax"] != "v3" {
		t.Fatalf("last router = %v, want it as Traefik reported it", last)
	}
}

// CodeRabbit's second review of PR 145: the Traefik read a build left a
// middleware out on can stop counting while the build runs. That build is
// not answered with; it is made again, and the router keeps its own copy.
func TestABuildIsNotAnsweredWithAnOmissionThatExpiredWhileItRan(t *testing.T) {
	var fail atomic.Bool
	cp := omissionSetup(t, &fail)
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
		}
	}
	t.Cleanup(func() { afterMerge = nil })
	config, err := cp.GetMergedConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got := serveConfig(t, config).routerMiddlewares(t, "router-1"); !slices.Contains(got, "crowdsec@file") {
		t.Fatalf("router-1 = %v, want its own crowdsec@file: the read it was left out on stopped counting before the answer", got)
	}
}
