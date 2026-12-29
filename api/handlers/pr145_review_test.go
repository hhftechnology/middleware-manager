package handlers

import (
	"net/http"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/internal/testutil"
)

// CodeRabbit on PR 145: a name the removal routes refuse (longer than 128
// characters, or with a character no Traefik object name has) could be put
// on routers, and then not taken off.
func TestExternalNamesAreOnlyAcceptedIfTheyCanBeRemoved(t *testing.T) {
	db := seedGateway(t)
	h := NewResourceHandler(db.DB)
	for _, name := range []string{strings.Repeat("a", 124) + "@file", "auth/foo@file", "a%2Fb@file"} {
		code, _, body := gatewayExternalCall(t, h, http.MethodPost, "17", "", `{"middleware_name":"`+name+`"}`, "?dry_run=true")
		if code != http.StatusBadRequest {
			t.Errorf("gateway assign of %q: %d %s, want 400", name, code, body)
		}
		req, rec := testutil.NewRequest(t, http.MethodPost, "/x", strings.NewReader(`{"middleware_name":"`+name+`"}`))
		req.Header.Set("Content-Type", "application/json")
		req.SetPathValue("id", "gw-ui")
		h.AssignExternalMiddleware(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("router assign of %q: %d %s, want 400", name, rec.Code, rec.Body.String())
		}
	}
	// The longest name removal takes is still accepted.
	name := strings.Repeat("a", 123) + "@file"
	if code, _, body := gatewayExternalCall(t, h, http.MethodPost, "17", "", `{"middleware_name":"`+name+`"}`, "?dry_run=true"); code != http.StatusOK {
		t.Fatalf("gateway assign of a 128-character name: %d %s", code, body)
	}
}
