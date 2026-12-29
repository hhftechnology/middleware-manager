package handlers

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/internal/testutil"
)

// seedGateway stores browser gateway 17 the way the watcher does (page,
// assets and SSH routers), plus routers that must never be taken for it.
func seedGateway(t *testing.T) *database.DB {
	t.Helper()
	db := testutil.NewTempDB(t)
	for _, row := range [][4]string{
		{"gw-ui", "bg-r17-ui-router-auth", "active", "pangolin"},
		{"gw-assets", "bg-r17-assets-router-auth", "active", "pangolin"},
		{"gw-ssh", "bg-r17-ssh-router-auth", "active", "pangolin"},
		{"gw-old", "bg-r17-maintenance-router-auth", "disabled", "pangolin"}, // not served now
		{"other-gw", "bg-r170-ui-router-auth", "active", "pangolin"},         // another gateway
		{"standalone", "bg-r17-rdp-router-auth", "active", "traefik"},        // not Pangolin's
		{"app", "17-ssh-router-auth", "active", "pangolin"},                  // an ordinary resource
	} {
		testutil.MustExec(t, db, `INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, source_type)
			VALUES (?, ?, 'gw17.lab.test', 'svc', 'org', 'site', ?, ?)`, row[0], row[1], row[2], row[3])
	}
	testutil.MustExec(t, db, `INSERT INTO middlewares (id, name, type, config) VALUES ('crowdsec', 'Crowdsec', 'plugin', '{}')`)
	return db
}

func assignments(t *testing.T, db *database.DB) map[string]int {
	t.Helper()
	rows, err := db.Query(`SELECT resource_id, priority FROM resource_middlewares WHERE middleware_id = 'crowdsec'`)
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

func gatewayCall(t *testing.T, db *database.DB, method, path, gateway, middleware, body string) (int, gatewayChange) {
	t.Helper()
	h := NewResourceHandler(db.DB)
	req, rec := testutil.NewRequest(t, method, path, strings.NewReader(body))
	req.SetPathValue("gatewayId", gateway)
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
		h.AssignGatewayMiddleware(rec, req)
	} else {
		req.SetPathValue("middlewareId", middleware)
		h.RemoveGatewayMiddleware(rec, req)
	}
	var answer gatewayChange
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
			t.Fatal(err)
		}
	}
	return rec.Code, answer
}

func routerIDsOf(routers []gatewayRouter) []string {
	ids := []string{}
	for _, r := range routers {
		ids = append(ids, r.ResourceID+":"+r.Role+":"+r.Reason)
	}
	return ids
}

func TestAssignGatewayMiddlewareReachesEveryActiveRouterOnly(t *testing.T) {
	db := seedGateway(t)
	// The SSH router already has it, at its own priority.
	testutil.MustExec(t, db, `INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES ('gw-ssh', 'crowdsec', 300)`)

	code, answer := gatewayCall(t, db, http.MethodPost, "/api/browser-gateways/17/middlewares", "17", "",
		`{"middleware_id":"crowdsec","priority":150}`)
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if got, want := routerIDsOf(answer.Changed), []string{"gw-assets:assets:", "gw-ui:ui:"}; !reflect.DeepEqual(got, want) {
		t.Errorf("changed = %v, want %v", got, want)
	}
	if got, want := routerIDsOf(answer.Skipped), []string{"gw-ssh:ssh:already_assigned"}; !reflect.DeepEqual(got, want) {
		t.Errorf("skipped = %v, want %v", got, want)
	}
	want := map[string]int{"gw-ui": 150, "gw-assets": 150, "gw-ssh": 300}
	if got := assignments(t, db); !reflect.DeepEqual(got, want) {
		t.Fatalf("assignments = %v, want %v (no other router touched, existing priority kept)", got, want)
	}

	// Applying again changes nothing and adds nothing twice.
	_, again := gatewayCall(t, db, http.MethodPost, "/api/browser-gateways/17/middlewares", "17", "",
		`{"middleware_id":"crowdsec","priority":150}`)
	if len(again.Changed) != 0 || len(again.Skipped) != 3 {
		t.Errorf("second apply changed %d, skipped %d; want 0 and 3", len(again.Changed), len(again.Skipped))
	}
	if got := assignments(t, db); !reflect.DeepEqual(got, want) {
		t.Fatalf("after the second apply: %v", got)
	}
}

func TestGatewayMiddlewareDryRunChangesNothing(t *testing.T) {
	db := seedGateway(t)
	code, answer := gatewayCall(t, db, http.MethodPost, "/api/browser-gateways/17/middlewares?dry_run=true", "17", "",
		`{"middleware_id":"crowdsec"}`)
	if code != http.StatusOK || !answer.DryRun || len(answer.Changed) != 3 {
		t.Fatalf("dry run: %d %+v", code, answer)
	}
	if got := assignments(t, db); len(got) != 0 {
		t.Fatalf("a dry run stored %v", got)
	}
}

func TestRemoveGatewayMiddlewareTakesItOffEveryRouter(t *testing.T) {
	db := seedGateway(t)
	for _, id := range []string{"gw-ui", "gw-ssh", "other-gw", "app", "gw-old"} {
		testutil.MustExec(t, db, `INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES (?, 'crowdsec', 100)`, id)
	}
	code, answer := gatewayCall(t, db, http.MethodDelete, "/api/browser-gateways/17/middlewares/crowdsec", "17", "crowdsec", "")
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if got, want := routerIDsOf(answer.Changed), []string{"gw-ssh:ssh:", "gw-ui:ui:"}; !reflect.DeepEqual(got, want) {
		t.Errorf("changed = %v, want %v", got, want)
	}
	if got, want := routerIDsOf(answer.Skipped), []string{"gw-assets:assets:not_assigned"}; !reflect.DeepEqual(got, want) {
		t.Errorf("skipped = %v, want %v", got, want)
	}
	want := map[string]int{"other-gw": 100, "app": 100, "gw-old": 100}
	if got := assignments(t, db); !reflect.DeepEqual(got, want) {
		t.Fatalf("assignments = %v, want %v", got, want)
	}
}

// One router refusing the write leaves every router as it was.
func TestAssignGatewayMiddlewareIsAllOrNothing(t *testing.T) {
	db := seedGateway(t)
	testutil.MustExec(t, db, `CREATE TRIGGER refuse_ssh BEFORE INSERT ON resource_middlewares
		WHEN NEW.resource_id = 'gw-ssh' BEGIN SELECT RAISE(ABORT, 'injected'); END`)
	code, _ := gatewayCall(t, db, http.MethodPost, "/api/browser-gateways/17/middlewares", "17", "", `{"middleware_id":"crowdsec"}`)
	if code != http.StatusInternalServerError {
		t.Fatalf("status %d, want 500", code)
	}
	if got := assignments(t, db); len(got) != 0 {
		t.Fatalf("a failed apply left %v", got)
	}
}

func TestGatewayMiddlewareRefusals(t *testing.T) {
	db := seedGateway(t)
	for _, tc := range []struct {
		name, gateway, body string
		want                int
	}{
		{"leading zero", "017", `{"middleware_id":"crowdsec"}`, http.StatusBadRequest},
		{"zero", "0", `{"middleware_id":"crowdsec"}`, http.StatusBadRequest},
		{"not a number", "ssh", `{"middleware_id":"crowdsec"}`, http.StatusBadRequest},
		{"no such gateway", "18", `{"middleware_id":"crowdsec"}`, http.StatusNotFound},
		{"no such middleware", "17", `{"middleware_id":"missing"}`, http.StatusNotFound},
		{"no middleware", "17", `{}`, http.StatusBadRequest},
		{"bad body", "17", `{`, http.StatusBadRequest},
	} {
		code, _ := gatewayCall(t, db, http.MethodPost, "/api/browser-gateways/x/middlewares", tc.gateway, "", tc.body)
		if code != tc.want {
			t.Errorf("%s: status %d, want %d", tc.name, code, tc.want)
		}
	}
	if code, _ := gatewayCall(t, db, http.MethodDelete, "/x", "17", "missing", ""); code != http.StatusNotFound {
		t.Errorf("remove unknown middleware: %d, want 404", code)
	}
	if got := assignments(t, db); len(got) != 0 {
		t.Fatalf("a refused call stored %v", got)
	}
}
