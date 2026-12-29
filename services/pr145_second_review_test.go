package services

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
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
