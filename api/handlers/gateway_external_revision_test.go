package handlers

import (
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/internal/testutil"
	"github.com/hhftechnology/middleware-manager/services"
)

func externalAssignments(t *testing.T, db *database.DB, name string) map[string]int {
	t.Helper()
	rows, err := db.Query(`SELECT resource_id, priority FROM resource_external_middlewares WHERE middleware_name = ?`, name)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string]int{}
	for rows.Next() {
		var id string
		var priority int
		if err := rows.Scan(&id, &priority); err != nil {
			t.Fatal(err)
		}
		got[id] = priority
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return got
}

// gatewayExternalCall calls the gateway routes for a middleware from another
// provider. query is added to the path as is.
func gatewayExternalCall(t *testing.T, h *ResourceHandler, method, gateway, name, body, query string) (int, gatewayChange, string) {
	t.Helper()
	req, rec := testutil.NewRequest(t, method, "/x"+query, strings.NewReader(body))
	req.SetPathValue("gatewayId", gateway)
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
		h.AssignGatewayExternalMiddleware(rec, req)
	} else {
		req.SetPathValue("name", name)
		h.RemoveGatewayExternalMiddleware(rec, req)
	}
	var answer gatewayChange
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
			t.Fatal(err)
		}
	}
	return rec.Code, answer, rec.Body.String()
}

// Review finding 7: crowdsec@file from Traefik's file provider can be put on,
// and taken off, every router of a gateway at once, so the session path and
// the assets are covered as well as the page.
func TestGatewayExternalMiddlewareReachesEveryRouter(t *testing.T) {
	db := seedGateway(t)
	testutil.MustExec(t, db, `INSERT INTO resource_external_middlewares (resource_id, middleware_name, priority, provider) VALUES ('gw-ui', 'crowdsec@file', 300, 'file')`)
	h := NewResourceHandler(db.DB)

	code, preview, body := gatewayExternalCall(t, h, http.MethodPost, "17", "", `{"middleware_name":"crowdsec@file","priority":150}`, "?dry_run=true")
	if code != http.StatusOK || preview.MiddlewareName != "crowdsec@file" || preview.Revision == "" {
		t.Fatalf("preview: %d %s", code, body)
	}
	if got, want := routerIDsOf(preview.Changed), []string{"gw-assets:assets:", "gw-ssh:ssh:"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("preview changed = %v, want %v", got, want)
	}
	if got := externalAssignments(t, db, "crowdsec@file"); len(got) != 1 {
		t.Fatalf("a dry run stored %v", got)
	}
	code, _, body = gatewayExternalCall(t, h, http.MethodPost, "17", "", `{"middleware_name":"crowdsec@file","priority":150,"revision":"`+preview.Revision+`"}`, "")
	if code != http.StatusOK {
		t.Fatalf("apply: %d %s", code, body)
	}
	if got, want := externalAssignments(t, db, "crowdsec@file"), map[string]int{"gw-ui": 300, "gw-assets": 150, "gw-ssh": 150}; !reflect.DeepEqual(got, want) {
		t.Fatalf("assignments = %v, want %v", got, want)
	}
	var provider string
	if err := db.QueryRow(`SELECT provider FROM resource_external_middlewares WHERE resource_id = 'gw-ssh'`).Scan(&provider); err != nil || provider != "file" {
		t.Fatalf("provider = %q, %v; want file", provider, err)
	}

	code, removed, body := gatewayExternalCall(t, h, http.MethodDelete, "17", "crowdsec@file", "", "?dry_run=true")
	if code != http.StatusOK || len(removed.Changed) != 3 {
		t.Fatalf("remove preview: %d %s", code, body)
	}
	code, _, body = gatewayExternalCall(t, h, http.MethodDelete, "17", "crowdsec@file", "", "?revision="+url.QueryEscape(removed.Revision))
	if code != http.StatusOK {
		t.Fatalf("remove: %d %s", code, body)
	}
	if got := externalAssignments(t, db, "crowdsec@file"); len(got) != 0 {
		t.Fatalf("left after remove: %v", got)
	}
}

// What Traefik confirms every entry point already adds is skipped, as for a
// middleware made here; a bad name is refused.
func TestGatewayExternalMiddlewareChecks(t *testing.T) {
	db := seedGateway(t)
	testutil.MustExec(t, db, `UPDATE resources SET entrypoints = 'web' WHERE id IN ('gw-assets', 'gw-ssh')`)
	testutil.MustExec(t, db, `UPDATE resources SET entrypoints = 'websecure' WHERE id = 'gw-ui'`)
	h := NewResourceHandler(db.DB)
	h.Entrypoints = func() *services.EntrypointSnapshot {
		return &services.EntrypointSnapshot{Source: services.EntrypointSourceTraefikAPI, ReadAt: time.Now(), Entrypoints: []services.EntrypointInfo{
			{Name: "websecure", Middlewares: []services.EntrypointMiddleware{{Ref: "crowdsec@file", Status: "enabled"}}},
		}}
	}
	_, answer, _ := gatewayExternalCall(t, h, http.MethodPost, "17", "", `{"middleware_name":"crowdsec@file"}`, "?dry_run=true")
	if got := routerIDsOf(answer.Skipped); !reflect.DeepEqual(got, []string{"gw-ui:ui:entrypoint"}) {
		t.Fatalf("skipped = %v", got)
	}
	for _, bad := range []string{`{}`, `{"middleware_name":"crowdsec"}`, `{"middleware_name":"a@b@c"}`, `{"middleware_name":"@file"}`,
		`{"middleware_name":"crowdsec@"}`, `{"middleware_name":"a b@file"}`, `{"middleware_name":"a,b@file"}`, `{"middleware_name":"a:1@file"}`} {
		if code, _, _ := gatewayExternalCall(t, h, http.MethodPost, "17", "", bad, ""); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", bad, code)
		}
	}
	if code, _, _ := gatewayExternalCall(t, h, http.MethodDelete, "17", "nope", "", ""); code != http.StatusBadRequest {
		t.Errorf("remove a name with no provider: %d, want 400", code)
	}
	if got := externalAssignments(t, db, "crowdsec@file"); len(got) != 0 {
		t.Fatalf("a refused or previewed call stored %v", got)
	}
}

// Review finding 5: an apply or a removal sent with a preview's revision is
// refused with 409, and changes nothing, when the gateway changed since: a
// router went away or came, a router got the middleware, or an entry point
// started adding it.
func TestGatewayChangeIsRefusedWhenTheGatewayChangedSinceThePreview(t *testing.T) {
	for name, change := range map[string]string{
		"a router went away":       `UPDATE resources SET status = 'disabled' WHERE id = 'gw-ssh'`,
		"a router came":            `UPDATE resources SET status = 'active' WHERE id = 'gw-old'`,
		"a router got it":          `INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES ('gw-assets', 'crowdsec', 100)`,
		"the protocol router left": `UPDATE resources SET pangolin_router_id = 'bg-r17-vnc-router-auth' WHERE id = 'gw-ssh'`,
	} {
		t.Run(name, func(t *testing.T) {
			db := seedGateway(t)
			code, preview := gatewayCall(t, db, http.MethodPost, "/api/browser-gateways/17/middlewares?dry_run=true", "17", "", `{"middleware_id":"crowdsec","priority":150}`)
			if code != http.StatusOK || preview.Revision == "" {
				t.Fatalf("preview: %d %+v", code, preview)
			}
			testutil.MustExec(t, db, change)
			before := assignments(t, db)
			code, _ = gatewayCall(t, db, http.MethodPost, "/api/browser-gateways/17/middlewares", "17", "",
				`{"middleware_id":"crowdsec","priority":150,"revision":"`+preview.Revision+`"}`)
			if code != http.StatusConflict {
				t.Fatalf("apply after the gateway changed: %d, want 409", code)
			}
			if got := assignments(t, db); !reflect.DeepEqual(got, before) {
				t.Fatalf("a refused apply changed %v to %v", before, got)
			}
		})
	}

	db := seedGateway(t)
	_, preview := gatewayCall(t, db, http.MethodPost, "/api/browser-gateways/17/middlewares?dry_run=true", "17", "", `{"middleware_id":"crowdsec","priority":150}`)
	// A different priority is a different change from the one previewed.
	if code, _ := gatewayCall(t, db, http.MethodPost, "/api/browser-gateways/17/middlewares", "17", "",
		`{"middleware_id":"crowdsec","priority":151,"revision":"`+preview.Revision+`"}`); code != http.StatusConflict {
		t.Fatalf("apply at another priority: %d, want 409", code)
	}
	if code, _ := gatewayCall(t, db, http.MethodPost, "/api/browser-gateways/17/middlewares", "17", "",
		`{"middleware_id":"crowdsec","priority":150,"revision":"`+preview.Revision+`"}`); code != http.StatusOK {
		t.Fatalf("apply as previewed: %d, want 200", code)
	}

	// A removal is bound the same way.
	_, removal := gatewayCall(t, db, http.MethodDelete, "/api/browser-gateways/17/middlewares/crowdsec?dry_run=true", "17", "crowdsec", "")
	testutil.MustExec(t, db, `DELETE FROM resource_middlewares WHERE resource_id = 'gw-ui'`)
	if code, _ := gatewayCall(t, db, http.MethodDelete, "/api/browser-gateways/17/middlewares/crowdsec?revision="+url.QueryEscape(removal.Revision),
		"17", "crowdsec", ""); code != http.StatusConflict {
		t.Fatalf("remove after the gateway changed: %d, want 409", code)
	}
	if got := assignments(t, db); len(got) != 2 {
		t.Fatalf("a refused removal changed the assignments: %v", got)
	}
}
