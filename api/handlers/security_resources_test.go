package handlers

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/hhftechnology/middleware-manager/internal/testutil"
	"github.com/hhftechnology/middleware-manager/models"
)

func TestSecurityHandler_UpdateResourceTLSHardening(t *testing.T) {
	tests := []struct {
		name       string
		resourceID string
		mtlsOn     bool
		body       string
		wantStatus int
		wantCode   string
		wantStored string
	}{
		{"turning it on", "res-1", false, `{"enabled":true}`, http.StatusOK, "", "1"},
		{"turning it off", "res-1", false, `{"enabled":false}`, http.StatusOK, "", "0"},
		{"turning it off while mtls is on", "res-1", true, `{"enabled":false}`, http.StatusOK, "", "0"},
		{"turning it on while mtls is on is refused", "res-1", true, `{"enabled":true}`, http.StatusBadRequest, "invalid_request", "0"},
		{"a resource that does not exist", "res-missing", false, `{"enabled":true}`, http.StatusNotFound, "not_found", "0"},
		{"a body that is not json", "res-1", false, `{"enabled":`, http.StatusBadRequest, "invalid_request", "0"},
		{"an id the allowlist refuses", "res 1", false, `{"enabled":true}`, http.StatusBadRequest, "invalid_request", "0"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := testutil.NewTempDB(t)
			handler := NewSecurityHandler(db.DB, testutil.NewTestConfigManager(t))
			seedResource(t, db, "res-1", "active")
			if tt.mtlsOn {
				testutil.MustExec(t, db, "UPDATE resources SET mtls_enabled = 1 WHERE id = 'res-1'")
			}

			rec := call(t, handler.UpdateResourceTLSHardening, http.MethodPut,
				"/api/resources/"+url.PathEscape(tt.resourceID)+"/tls-hardening", tt.body, params("id", tt.resourceID))

			if tt.wantCode != "" {
				wantError(t, rec, tt.wantStatus, tt.wantCode)
			} else {
				body := wantStatus(t, rec, tt.wantStatus)
				if body["resource_id"] != tt.resourceID {
					t.Fatalf("expected resource_id %q, got %v", tt.resourceID, body["resource_id"])
				}
			}
			if got := resourceColumn(t, db, "res-1", "tls_hardening_enabled"); got != tt.wantStored {
				t.Fatalf("expected tls_hardening_enabled %s, got %s", tt.wantStored, got)
			}
		})
	}
}

func TestSecurityHandler_UpdateResourceSecureHeaders(t *testing.T) {
	tests := []struct {
		name       string
		resourceID string
		globalOn   bool
		body       string
		wantStatus int
		wantCode   string
		wantStored string
	}{
		{"turning it on with the global switch on", "res-1", true, `{"enabled":true}`, http.StatusOK, "", "1"},
		{"turning it off with the global switch off", "res-1", false, `{"enabled":false}`, http.StatusOK, "", "0"},
		{"turning it on with the global switch off is refused", "res-1", false, `{"enabled":true}`, http.StatusBadRequest, "invalid_request", "0"},
		// Regression: an unknown id answered 200 and changed nothing.
		{"a resource that does not exist", "res-missing", true, `{"enabled":true}`, http.StatusNotFound, "not_found", "0"},
		{"a body that is not json", "res-1", true, `[`, http.StatusBadRequest, "invalid_request", "0"},
		{"an id the allowlist refuses", "../res-1", true, `{"enabled":true}`, http.StatusBadRequest, "invalid_request", "0"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := testutil.NewTempDB(t)
			handler := NewSecurityHandler(db.DB, testutil.NewTestConfigManager(t))
			seedResource(t, db, "res-1", "active")
			testutil.MustExec(t, db, "UPDATE security_config SET secure_headers_enabled = ? WHERE id = 1", boolToInt(tt.globalOn))

			rec := call(t, handler.UpdateResourceSecureHeaders, http.MethodPut,
				"/api/resources/"+url.PathEscape(tt.resourceID)+"/secure-headers", tt.body, params("id", tt.resourceID))

			if tt.wantCode != "" {
				wantError(t, rec, tt.wantStatus, tt.wantCode)
			} else {
				body := wantStatus(t, rec, tt.wantStatus)
				if body["secure_headers_enabled"] != (tt.wantStored == "1") {
					t.Fatalf("unexpected body %v", body)
				}
			}
			if got := resourceColumn(t, db, "res-1", "secure_headers_enabled"); got != tt.wantStored {
				t.Fatalf("expected secure_headers_enabled %s, got %s", tt.wantStored, got)
			}
		})
	}
}

// With no Traefik configured the check still answers, saying it could not run.
func TestSecurityHandler_CheckMiddlewareDuplicates(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		wantStatus int
	}{
		{"a name to check", `{"name":"auth-headers"}`, http.StatusOK},
		{"no name", `{}`, http.StatusBadRequest},
		{"a body that is not json", `{"name":`, http.StatusBadRequest},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := testutil.NewTempDB(t)
			handler := NewSecurityHandler(db.DB, testutil.NewTestConfigManager(t))

			rec := call(t, handler.CheckMiddlewareDuplicates, http.MethodPost,
				"/api/security/check-duplicates", tt.body, nil)

			if tt.wantStatus != http.StatusOK {
				wantError(t, rec, tt.wantStatus, "invalid_request")
				return
			}
			body := wantStatus(t, rec, http.StatusOK)
			if body["has_duplicates"] != false {
				t.Fatalf("expected no duplicates without an api, got %v", body)
			}
		})
	}
}

// The four global switches share one writer; each must land in its column.
func TestSecurityHandler_GlobalSwitches(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewSecurityHandler(db.DB, testutil.NewTestConfigManager(t))

	read := func(column string) string {
		var value string
		if err := db.QueryRow("SELECT CAST(" + column + " AS TEXT) FROM security_config WHERE id = 1").Scan(&value); err != nil {
			t.Fatalf("reading %s failed: %v", column, err)
		}
		return value
	}

	wantStatus(t, call(t, handler.EnableTLSHardening, http.MethodPost, "/", "", nil), http.StatusOK)
	wantStatus(t, call(t, handler.EnableSecureHeaders, http.MethodPost, "/", "", nil), http.StatusOK)
	if read("tls_hardening_enabled") != "1" || read("secure_headers_enabled") != "1" {
		t.Fatal("enabling did not reach both columns")
	}
	wantStatus(t, call(t, handler.DisableTLSHardening, http.MethodPost, "/", "", nil), http.StatusOK)
	if read("tls_hardening_enabled") != "0" || read("secure_headers_enabled") != "1" {
		t.Fatal("disabling tls hardening touched the wrong column")
	}
	wantStatus(t, call(t, handler.DisableSecureHeaders, http.MethodPost, "/", "", nil), http.StatusOK)
	if read("secure_headers_enabled") != "0" {
		t.Fatal("disabling secure headers did not reach its column")
	}

	if err := db.Close(); err != nil {
		t.Fatalf("closing the database failed: %v", err)
	}
	wantError(t, call(t, handler.EnableTLSHardening, http.MethodPost, "/", "", nil),
		http.StatusInternalServerError, "internal_error")
}

// A per-resource switch the database turns down is the service's fault and
// leaves the resource as it was.
func TestSecurityHandler_ResourceSwitchesRefused(t *testing.T) {
	tests := []struct {
		name   string
		pick   func(*SecurityHandler) func(*gin.Context)
		column string
	}{
		{"tls hardening", func(h *SecurityHandler) func(*gin.Context) { return h.UpdateResourceTLSHardening }, "tls_hardening_enabled"},
		{"secure headers", func(h *SecurityHandler) func(*gin.Context) { return h.UpdateResourceSecureHeaders }, "secure_headers_enabled"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := testutil.NewTempDB(t)
			seedResource(t, db, "res-1", "active")
			testutil.MustExec(t, db, `UPDATE security_config SET secure_headers_enabled = 1 WHERE id = 1`)
			refuse(t, db, "UPDATE", "resources")
			handler := NewSecurityHandler(db.DB, testutil.NewTestConfigManager(t))

			rec := call(t, tt.pick(handler), http.MethodPut, "/api/security/resources/res-1", `{"enabled":true}`, params("id", "res-1"))

			wantError(t, rec, http.StatusInternalServerError, "internal_error")
			if got := resourceColumn(t, db, "res-1", tt.column); got != "0" {
				t.Errorf("%s = %q after a refused update, want 0", tt.column, got)
			}
		})
	}
}

// With no stored settings row the global configuration reads as the
// defaults: both switches off and the default secure headers.
func TestSecurityHandler_GetConfigWithoutARow(t *testing.T) {
	db := testutil.NewTempDB(t)
	testutil.MustExec(t, db, `DELETE FROM security_config`)
	handler := NewSecurityHandler(db.DB, testutil.NewTestConfigManager(t))

	got := wantStatus(t, call(t, handler.GetConfig, http.MethodGet, "/api/security/config", "", nil), http.StatusOK)
	if got["tls_hardening_enabled"] != false || got["secure_headers_enabled"] != false {
		t.Errorf("switches = %v / %v, want both off", got["tls_hardening_enabled"], got["secure_headers_enabled"])
	}
	headers, ok := got["secure_headers"].(map[string]interface{})
	if !ok || headers["x_frame_options"] != models.DefaultSecureHeaders().XFrameOptions {
		t.Errorf("secure headers = %v, want the defaults", got["secure_headers"])
	}
}
