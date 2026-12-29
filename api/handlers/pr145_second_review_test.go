package handlers

import (
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/hhftechnology/middleware-manager/internal/testutil"
	"github.com/hhftechnology/middleware-manager/services"
)

// CodeRabbit's second review of PR 145: a router that already has the
// middleware is skipped as already assigned even when its entry point also
// adds it. The panel counts only a router's own assignments as covered, so an
// entry point skip on such a router read as the gateway having changed.
func TestGatewayPreviewCallsAnAssignedRouterAlreadyAssigned(t *testing.T) {
	db := seedGateway(t)
	testutil.MustExec(t, db, `UPDATE resources SET entrypoints = 'web' WHERE id IN ('gw-assets', 'gw-ssh')`)
	testutil.MustExec(t, db, `UPDATE resources SET entrypoints = 'websecure' WHERE id = 'gw-ui'`)
	testutil.MustExec(t, db, `INSERT INTO resource_external_middlewares (resource_id, middleware_name, priority, provider) VALUES ('gw-ui', 'crowdsec@file', 150, 'file')`)
	h := NewResourceHandler(db.DB)
	h.Entrypoints = func() *services.EntrypointSnapshot {
		return &services.EntrypointSnapshot{Source: services.EntrypointSourceTraefikAPI, ReadAt: time.Now(), Entrypoints: []services.EntrypointInfo{
			{Name: "websecure", Middlewares: []services.EntrypointMiddleware{{Ref: "crowdsec@file", Status: "enabled"}}},
		}}
	}
	code, answer, body := gatewayExternalCall(t, h, http.MethodPost, "17", "", `{"middleware_name":"crowdsec@file"}`, "?dry_run=true")
	if code != http.StatusOK {
		t.Fatalf("preview: %d %s", code, body)
	}
	if got := routerIDsOf(answer.Skipped); !reflect.DeepEqual(got, []string{"gw-ui:ui:already_assigned"}) {
		t.Fatalf("skipped = %v, want the assigned router as already assigned", got)
	}
}
