package handlers

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/internal/testutil"
	"github.com/hhftechnology/middleware-manager/services"
)

// crowdsecOnWebsecure is what Traefik's API says Pangolin's stock CrowdSec
// setup adds: crowdsec@file on websecure, nothing on web.
func crowdsecOnWebsecure() *services.EntrypointSnapshot {
	return &services.EntrypointSnapshot{
		Source: services.EntrypointSourceTraefikAPI,
		Entrypoints: []services.EntrypointInfo{
			{Name: "websecure", Middlewares: []services.EntrypointMiddleware{{Ref: "crowdsec@file", Kind: "crowdsec", Status: "enabled"}}},
			{Name: "web", Middlewares: []services.EntrypointMiddleware{{Ref: "mm-only@http", Status: "enabled"}}},
		},
	}
}

func TestAssignRefusesWhatTheEntrypointAlreadyAdds(t *testing.T) {
	db := testutil.NewTempDB(t)
	testutil.MustExec(t, db, `INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints)
		VALUES ('secure', 'r1', 'a.example.test', 's', 'o', 'x', 'active', 'websecure'),
		       ('plain', 'r2', 'b.example.test', 's', 'o', 'x', 'active', 'web')`)
	testutil.MustExec(t, db, `INSERT INTO middlewares (id, name, type, config) VALUES ('mm-only', 'Only', 'headers', '{}')`)
	h := NewResourceHandler(db.DB)
	h.Entrypoints = crowdsecOnWebsecure

	external := func(resource, name string) (int, string) {
		req, rec := testutil.NewRequest(t, http.MethodPost, "/x", strings.NewReader(`{"middleware_name":"`+name+`"}`))
		req.SetPathValue("id", resource)
		h.AssignExternalMiddleware(rec, req)
		return rec.Code, rec.Body.String()
	}
	code, body := external("secure", "crowdsec@file")
	if code != http.StatusConflict || !strings.Contains(body, "websecure entry point already adds crowdsec@file") {
		t.Fatalf("repeat on websecure: %d %s", code, body)
	}
	if code, body := external("plain", "crowdsec@file"); code != http.StatusOK {
		t.Fatalf("same middleware on another entry point: %d %s", code, body)
	}

	managed := func(resource string) int {
		req, rec := testutil.NewRequest(t, http.MethodPost, "/x", strings.NewReader(`{"middleware_id":"mm-only"}`))
		req.SetPathValue("id", resource)
		h.AssignMiddleware(rec, req)
		return rec.Code
	}
	if code := managed("plain"); code != http.StatusConflict {
		t.Errorf("Middleware Manager's own middleware already on the web entry point: %d, want 409", code)
	}
	if code := managed("secure"); code != http.StatusOK {
		t.Errorf("Middleware Manager's own middleware on websecure: %d, want 200", code)
	}
	bulk := func(resource string) int {
		req, rec := testutil.NewRequest(t, http.MethodPost, "/x", strings.NewReader(`{"middlewares":[{"middleware_id":"mm-only"}]}`))
		req.SetPathValue("id", resource)
		h.AssignMultipleMiddlewares(rec, req)
		return rec.Code
	}
	if code := bulk("plain"); code != http.StatusConflict {
		t.Errorf("bulk repeat: %d, want 409", code)
	}

	var stored []string
	rows, err := db.Query(`SELECT resource_id || ' ' || middleware_name FROM resource_external_middlewares
		UNION ALL SELECT resource_id || ' ' || middleware_id FROM resource_middlewares ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var s string
		_ = rows.Scan(&s)
		stored = append(stored, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if want := []string{"plain crowdsec@file", "secure mm-only"}; !reflect.DeepEqual(stored, want) {
		t.Fatalf("stored = %v, want %v", stored, want)
	}
}

func TestGatewayApplySkipsRoutersWhoseEntrypointAddsIt(t *testing.T) {
	db := seedGateway(t)
	testutil.MustExec(t, db, `UPDATE resources SET entrypoints = 'websecure' WHERE id IN ('gw-ui', 'gw-assets')`)
	testutil.MustExec(t, db, `UPDATE resources SET entrypoints = 'web' WHERE id = 'gw-ssh'`)
	h := NewResourceHandler(db.DB)
	h.Entrypoints = func() *services.EntrypointSnapshot {
		return &services.EntrypointSnapshot{Entrypoints: []services.EntrypointInfo{
			{Name: "websecure", Middlewares: []services.EntrypointMiddleware{{Ref: "crowdsec@http"}}},
		}}
	}
	req, rec := testutil.NewRequest(t, http.MethodPost, "/x", strings.NewReader(`{"middleware_id":"crowdsec"}`))
	req.SetPathValue("gatewayId", "17")
	h.AssignGatewayMiddleware(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if got := assignments(t, db); !reflect.DeepEqual(got, map[string]int{"gw-ssh": 200}) {
		t.Fatalf("assignments = %v, want only the router on web", got)
	}
	if !strings.Contains(rec.Body.String(), `"reason":"entrypoint"`) {
		t.Errorf("answer does not say why routers were skipped: %s", rec.Body.String())
	}
}

func TestEntrypointStatusIsAlwaysLists(t *testing.T) {
	empty := entrypointStatus(nil)
	if empty["source"] != services.EntrypointSourceNone || empty["entrypoints"] == nil || empty["problems"] == nil {
		t.Fatalf("empty status = %v", empty)
	}
	if _, ok := empty["read_at"]; ok {
		t.Error("read_at given for a snapshot never read")
	}
	full := entrypointStatus(crowdsecOnWebsecure)
	if got := full["entrypoints"].([]services.EntrypointInfo); len(got) != 2 {
		t.Fatalf("entrypoints = %v", got)
	}
}
