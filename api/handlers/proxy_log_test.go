package handlers

import (
	"log/slog"
	"net/http"
	"testing"

	"github.com/hhftechnology/middleware-manager/internal/testutil"
)

// TestProxyHandlerLogsAFailedBuildOnce checks that Traefik polling a proxy
// that cannot build its configuration writes the failure once, not once per
// request. Both endpoints are asked twice; at info level the log holds one
// warning and nothing else.
func TestProxyHandlerLogsAFailedBuildOnce(t *testing.T) {
	handler := NewProxyHandler(newTestConfigProxy(t))
	read := captureLogs(t, slog.LevelInfo)

	for range 2 {
		c, rec := testutil.NewRequest(t, http.MethodGet, "/api/traefik-config", nil)
		handler.GetTraefikConfig(rec, c)
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("config status = %d, want %d", rec.Code, http.StatusBadGateway)
		}
		c, rec = testutil.NewRequest(t, http.MethodGet, "/api/traefik-config/status", nil)
		handler.GetProxyStatus(rec, c)
	}

	if got := levels(read()); len(got) != 1 || got[0] != "WARN" {
		t.Fatalf("levels at info = %v, want one warning", got)
	}
}
