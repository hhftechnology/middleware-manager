package handlers

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/hhftechnology/middleware-manager/internal/testutil"
	"github.com/hhftechnology/middleware-manager/services"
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

// CodeRabbit on PR 145: a middleware id that does not exist is skipped by a
// bulk assignment, so it is not checked for a repeat first and cannot stop
// the others.
func TestBulkAssignSkipsMissingIDsBeforeTheRepeatCheck(t *testing.T) {
	db := testutil.NewTempDB(t)
	testutil.MustExec(t, db, `INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints)
		VALUES ('plain', 'r2', 'b.example.test', 's', 'o', 'x', 'active', 'web')`)
	testutil.MustExec(t, db, `INSERT INTO middlewares (id, name, type, config) VALUES ('mw-1', 'One', 'headers', '{}')`)
	h := NewResourceHandler(db.DB)
	h.Entrypoints = func() *services.EntrypointSnapshot {
		return &services.EntrypointSnapshot{Source: services.EntrypointSourceTraefikAPI, ReadAt: time.Now(), Entrypoints: []services.EntrypointInfo{
			{Name: "web", Middlewares: []services.EntrypointMiddleware{{Ref: "mw-missing@http", Status: "enabled"}}},
		}}
	}
	req, rec := testutil.NewRequest(t, http.MethodPost, "/x", strings.NewReader(`{"middlewares":[{"middleware_id":"mw-1"},{"middleware_id":"mw-missing"}]}`))
	req.SetPathValue("id", "plain")
	h.AssignMultipleMiddlewares(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("bulk assign: %d %s, want 200 with the missing id skipped", rec.Code, rec.Body.String())
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM resource_middlewares WHERE resource_id = 'plain' AND middleware_id = 'mw-1'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("mw-1 stored %d times, %v; want once", n, err)
	}
}
