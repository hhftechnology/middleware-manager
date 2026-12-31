package handlers

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/hhftechnology/middleware-manager/internal/testutil"
)

func TestGatewayMTLSPreview(t *testing.T) {
	db := seedGateway(t)
	h := NewConfigHandler(db.DB)
	testutil.MustExec(t, db, "UPDATE mtls_config SET enabled=1")
	const path = "/api/browser-gateways/17/mtls"
	preview := call(t, h.UpdateGatewayMTLS, http.MethodPut, path+"?dry_run=true", `{"mtls_enabled":true}`, params("gatewayId", "17"))
	var answer gatewayChange
	if err := json.Unmarshal(preview.Body.Bytes(), &answer); err != nil || len(answer.Changed) != 4 || !answer.DryRun || answer.Revision == "" {
		t.Fatalf("preview: %d %s", preview.Code, preview.Body)
	}
	if resourceColumn(t, db, "gw-ui", "mtls_enabled") != "0" {
		t.Fatal("preview changed gateway")
	}
	apply := func(status int) {
		t.Helper()
		got := call(t, h.UpdateGatewayMTLS, http.MethodPut, path, `{"mtls_enabled":true,"revision":"`+answer.Revision+`"}`, params("gatewayId", "17"))
		if got.Code != status {
			t.Fatalf("got %d want %d: %s", got.Code, status, got.Body)
		}
	}
	testutil.MustExec(t, db, "UPDATE resources SET status='disabled' WHERE id='gw-ssh'")
	apply(409)
	if resourceColumn(t, db, "gw-ui", "mtls_enabled") != "0" {
		t.Fatal("stale preview changed gateway")
	}
	testutil.MustExec(t, db, "UPDATE resources SET status='active' WHERE id='gw-ssh'")
	testutil.MustExec(t, db, "UPDATE mtls_config SET enabled=0")
	apply(400)
	testutil.MustExec(t, db, "UPDATE mtls_config SET enabled=1")
	apply(200)
	if resourceColumn(t, db, "gw-ssh", "mtls_enabled") != "1" {
		t.Fatal("gateway toggle missed session")
	}
}

func TestGatewayMTLSChildToggle(t *testing.T) {
	db := seedGateway(t)
	testutil.MustExec(t, db, "UPDATE mtls_config SET enabled=1")
	testutil.MustExec(t, db, "UPDATE resources SET tls_hardening_enabled=1")
	handler := NewConfigHandler(db.DB)
	change := func(id, enabled string, status int) {
		t.Helper()
		rec := call(t, handler.UpdateMTLSConfig, http.MethodPut, "/api/resources/"+id+"/config/mtls",
			`{"mtls_enabled":`+enabled+`}`, params("id", id))
		if rec.Code != status {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body)
		}
	}
	members := []string{"gw-ui", "gw-ssh", "gw-assets", "gw-old"}
	check := func(want string) {
		t.Helper()
		for _, id := range members {
			if got := resourceColumn(t, db, id, "mtls_enabled"); got != want {
				t.Errorf("%s mtls_enabled=%s, want %s", id, got, want)
			}
		}
	}
	change("gw-ui", "true", 200)
	check("1")
	for _, id := range members {
		if resourceColumn(t, db, id, "tls_hardening_enabled") != "0" {
			t.Errorf("hardening still on for %s", id)
		}
	}
	for _, id := range []string{"app", "other-gw", "standalone"} {
		if resourceColumn(t, db, id, "mtls_enabled") != "0" {
			t.Errorf("unrelated router %s changed", id)
		}
	}
	change("gw-ssh", "false", 200)
	check("0")
	testutil.MustExec(t, db, `CREATE TRIGGER block_ui BEFORE UPDATE ON resources WHEN OLD.id='gw-ui' BEGIN SELECT RAISE(ABORT, 'disk error'); END`)
	change("gw-assets", "true", 500)
	check("0")
}

func TestGatewayMTLSRefusals(t *testing.T) {
	db := seedGateway(t)
	h := NewConfigHandler(db.DB)
	testutil.MustExec(t, db, "UPDATE mtls_config SET enabled=1")
	put := func(gateway, body string, status int) gatewayChange {
		t.Helper()
		rec := call(t, h.UpdateGatewayMTLS, http.MethodPut, "/api/browser-gateways/"+gateway+"/mtls", body, params("gatewayId", gateway))
		if rec.Code != status {
			t.Fatalf("gateway %s %s: status %d, want %d: %s", gateway, body, rec.Code, status, rec.Body)
		}
		var answer gatewayChange
		_ = json.Unmarshal(rec.Body.Bytes(), &answer)
		return answer
	}
	put("x", `{"mtls_enabled":true}`, http.StatusBadRequest)
	put("17", `{}`, http.StatusBadRequest) // A missing value is not "off".
	put("99", `{"mtls_enabled":true}`, http.StatusNotFound)

	put("17", `{"mtls_enabled":true}`, http.StatusOK)
	if again := put("17", `{"mtls_enabled":true}`, http.StatusOK); len(again.Changed) != 0 || len(again.Skipped) != 4 || again.Skipped[0].Reason != "unchanged" {
		t.Errorf("a second enable = %+v, want every router reported unchanged", again)
	}
	testutil.MustExec(t, db, "ALTER TABLE mtls_config RENAME TO unreadable")
	put("17", `{"mtls_enabled":true}`, http.StatusInternalServerError)
	testutil.MustExec(t, db, "ALTER TABLE resources RENAME TO gone")
	put("17", `{"mtls_enabled":false}`, http.StatusInternalServerError)
}

func TestGatewayMTLSTurnOff(t *testing.T) {
	db := seedGateway(t)
	h := NewConfigHandler(db.DB)
	put := func(body string, status int) gatewayChange {
		t.Helper()
		rec := call(t, h.UpdateGatewayMTLS, http.MethodPut, "/api/browser-gateways/17/mtls", body, params("gatewayId", "17"))
		if rec.Code != status {
			t.Fatalf("%s: status %d, want %d: %s", body, rec.Code, status, rec.Body)
		}
		var answer gatewayChange
		_ = json.Unmarshal(rec.Body.Bytes(), &answer)
		return answer
	}
	testutil.MustExec(t, db, "UPDATE mtls_config SET enabled=1")
	put(`{"mtls_enabled":true}`, http.StatusOK)

	// Hardening left on beside mutual TLS is cleared, though mutual TLS stays as it was.
	testutil.MustExec(t, db, "UPDATE resources SET tls_hardening_enabled=1 WHERE id='gw-ui'")
	again := put(`{"mtls_enabled":true}`, http.StatusOK)
	if len(again.Changed) != 1 || again.Changed[0].ResourceID != "gw-ui" || resourceColumn(t, db, "gw-ui", "tls_hardening_enabled") != "0" {
		t.Errorf("leftover hardening: %+v", again)
	}

	put(`{"mtls_enabled":`, http.StatusBadRequest)
	// A paused global switch must not trap a gateway in mutual TLS, and a
	// router that is away must not come back with it.
	testutil.MustExec(t, db, "UPDATE mtls_config SET enabled=0")
	testutil.MustExec(t, db, "UPDATE resources SET mtls_enabled=1 WHERE id='gw-old'")
	put(`{"mtls_enabled":false}`, http.StatusOK)
	for _, id := range []string{"gw-ui", "gw-assets", "gw-ssh", "gw-old"} {
		if resourceColumn(t, db, id, "mtls_enabled") != "0" {
			t.Errorf("%s still has mutual TLS", id)
		}
	}

	testutil.MustExec(t, db, "UPDATE resources SET status='disabled'")
	put(`{"mtls_enabled":false}`, http.StatusNotFound)
}
