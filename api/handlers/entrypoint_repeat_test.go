package handlers

import (
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hhftechnology/middleware-manager/internal/testutil"
	"github.com/hhftechnology/middleware-manager/services"
)

// crowdsecOnWebsecure is what Traefik's API says Pangolin's stock CrowdSec
// setup adds: crowdsec@file on websecure, nothing on web.
func crowdsecOnWebsecure() *services.EntrypointSnapshot {
	return &services.EntrypointSnapshot{
		Source: services.EntrypointSourceTraefikAPI,
		ReadAt: time.Now(),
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
		return &services.EntrypointSnapshot{Source: services.EntrypointSourceTraefikAPI, ReadAt: time.Now(), Entrypoints: []services.EntrypointInfo{
			{Name: "websecure", Middlewares: []services.EntrypointMiddleware{{Ref: "crowdsec@http", Status: "enabled"}}},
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

// Assigning is refused only when Traefik confirmed, recently, that every entry
// point of the resource adds the middleware. A resource also on another entry
// point, a snapshot from the static file, an old read or a middleware Traefik
// reports as not working all let the assignment through.
func TestAssignRefusesOnlyWhatEveryEntrypointConfirmedAdds(t *testing.T) {
	db := testutil.NewTempDB(t)
	testutil.MustExec(t, db, `INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints)
		VALUES ('both', 'r1', 'a.example.test', 's', 'o', 'x', 'active', 'web,websecure'),
		       ('secure', 'r2', 'b.example.test', 's', 'o', 'x', 'active', 'websecure')`)
	h := NewResourceHandler(db.DB)
	assign := func(resource string) int {
		req, rec := testutil.NewRequest(t, http.MethodPost, "/x", strings.NewReader(`{"middleware_name":"crowdsec@file"}`))
		req.SetPathValue("id", resource)
		h.AssignExternalMiddleware(rec, req)
		testutil.MustExec(t, db, `DELETE FROM resource_external_middlewares`)
		return rec.Code
	}

	h.Entrypoints = crowdsecOnWebsecure
	if code := assign("both"); code != http.StatusOK {
		t.Errorf("resource on web and websecure, only websecure adds it: %d, want 200", code)
	}
	for name, snapshot := range map[string]func() *services.EntrypointSnapshot{
		"static file": func() *services.EntrypointSnapshot {
			s := crowdsecOnWebsecure()
			s.Source = services.EntrypointSourceStaticFile
			s.Entrypoints[0].Middlewares[0].Status = "unknown"
			return s
		},
		"old read": func() *services.EntrypointSnapshot {
			s := crowdsecOnWebsecure()
			s.ReadAt = time.Now().Add(-time.Hour)
			return s
		},
		"not working": func() *services.EntrypointSnapshot {
			s := crowdsecOnWebsecure()
			s.Entrypoints[0].Middlewares[0].Status = "missing"
			return s
		},
	} {
		h.Entrypoints = snapshot
		if code := assign("secure"); code != http.StatusOK {
			t.Errorf("%s: %d, want 200", name, code)
		}
	}
	h.Entrypoints = crowdsecOnWebsecure
	if code := assign("secure"); code != http.StatusConflict {
		t.Errorf("confirmed on its only entry point: %d, want 409", code)
	}
}

// TestARepeatRefusalSaysWhenTheEntryPointsWereRead covers a router whose
// entry points were just changed upstream: the refusal says it goes by the
// last read and to try again once the change is read.
func TestARepeatRefusalSaysWhenTheEntryPointsWereRead(t *testing.T) {
	db := testutil.NewTempDB(t)
	testutil.MustExec(t, db, `INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints)
		VALUES ('secure', 'r1', 'a.example.test', 's', 'o', 'x', 'active', 'websecure')`)
	h := NewResourceHandler(db.DB)
	h.Entrypoints = crowdsecOnWebsecure
	req, rec := testutil.NewRequest(t, http.MethodPost, "/x", strings.NewReader(`{"middleware_name":"crowdsec@file"}`))
	req.SetPathValue("id", "secure")
	h.AssignExternalMiddleware(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("repeat on websecure = %d: %s", rec.Code, rec.Body)
	}
	if body := rec.Body.String(); !strings.Contains(body, "as last read") || !strings.Contains(body, "try again") {
		t.Errorf("the refusal does not say it goes by the last read: %s", body)
	}
	// The read interval is CHECK_INTERVAL_SECONDS, which can be set, so the
	// refusal names no fixed time.
	if body := rec.Body.String(); strings.Contains(body, "seconds") {
		t.Errorf("the refusal names a fixed read interval: %s", body)
	}
}
