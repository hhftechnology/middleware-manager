package handlers

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/internal/testutil"
)

// Every per-resource configuration update shares one prologue: an allowlisted
// id, a JSON body, a resource that exists and is not disabled, and one epilogue:
// a write the database turns down is the service's fault. These cases run both
// against each handler, so a handler that skips a step fails here.
func TestConfigHandler_UpdatesShareTheirRefusals(t *testing.T) {
	handlers := []struct {
		name    string
		pick    func(*ConfigHandler) http.HandlerFunc
		valid   string
		subpath string
	}{
		{"router priority", func(h *ConfigHandler) http.HandlerFunc { return h.UpdateRouterPriority }, `{"router_priority":5}`, "priority"},
		{"http", func(h *ConfigHandler) http.HandlerFunc { return h.UpdateHTTPConfig }, `{"entrypoints":"web"}`, "config/http"},
		{"tls", func(h *ConfigHandler) http.HandlerFunc { return h.UpdateTLSConfig }, `{"tls_domains":"a.example.com"}`, "config/tls"},
		{"tcp", func(h *ConfigHandler) http.HandlerFunc { return h.UpdateTCPConfig }, `{"tcp_enabled":true}`, "config/tcp"},
		{"mtls", func(h *ConfigHandler) http.HandlerFunc { return h.UpdateMTLSConfig }, `{"mtls_enabled":false}`, "config/mtls"},
		{"mtls whitelist", func(h *ConfigHandler) http.HandlerFunc { return h.UpdateMTLSWhitelistConfig }, `{"reject_message":"no"}`, "config/mtlswhitelist"},
		{"headers", func(h *ConfigHandler) http.HandlerFunc { return h.UpdateHeadersConfig }, `{"custom_headers":{"X-A":"1"}}`, "config/headers"},
	}
	refusals := []struct {
		name       string
		resourceID string
		body       string // empty means the handler's valid body
		wantStatus int
		wantCode   string
		refused    bool // the database turns down the update itself
	}{
		{"an id the allowlist refuses", "res active", "", http.StatusBadRequest, "invalid_request", false},
		{"a body that is not json", "res-active", `{"broken`, http.StatusBadRequest, "invalid_request", false},
		{"a resource that does not exist", "res-missing", "", http.StatusNotFound, "not_found", false},
		{"a disabled resource", "res-disabled", "", http.StatusBadRequest, "invalid_request", false},
		{"an update the database turns down", "res-active", "", http.StatusInternalServerError, "internal_error", true},
	}

	for _, hh := range handlers {
		for _, tt := range refusals {
			t.Run(hh.name+"/"+tt.name, func(t *testing.T) {
				db := testutil.NewTempDB(t)
				handler := NewConfigHandler(db.DB)
				seedResource(t, db, "res-active", "active")
				seedResource(t, db, "res-disabled", "disabled")
				if tt.refused {
					refuse(t, db, "UPDATE", "resources")
				}

				body := tt.body
				if body == "" {
					body = hh.valid
				}
				rec := call(t, hh.pick(handler), http.MethodPut,
					"/api/resources/"+url.PathEscape(tt.resourceID)+"/"+hh.subpath, body,
					params("id", tt.resourceID))
				wantError(t, rec, tt.wantStatus, tt.wantCode)
			})
		}
	}
}

// resourceColumn reads one column of one resource as text.
func resourceColumn(t *testing.T, db *database.DB, id, column string) string {
	t.Helper()

	var value string
	if err := db.QueryRow("SELECT COALESCE(CAST("+column+" AS TEXT), '') FROM resources WHERE id = ?", id).Scan(&value); err != nil {
		t.Fatalf("reading %s failed: %v", column, err)
	}
	return value
}

func TestConfigHandler_UpdateTLSConfig(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewConfigHandler(db.DB)
	seedResource(t, db, "res-1", "active")

	rec := call(t, handler.UpdateTLSConfig, http.MethodPut, "/api/resources/res-1/config/tls",
		`{"tls_domains":"a.example.com,b.example.com"}`, params("id", "res-1"))

	body := wantStatus(t, rec, http.StatusOK)
	if body["id"] != "res-1" || body["tls_domains"] != "a.example.com,b.example.com" {
		t.Fatalf("unexpected body %v", body)
	}
	if got := resourceColumn(t, db, "res-1", "tls_domains"); got != "a.example.com,b.example.com" {
		t.Fatalf("expected the domains stored, got %q", got)
	}
}

func TestConfigHandler_UpdateTCPConfig(t *testing.T) {
	tests := []struct {
		name            string
		body            string
		wantEnabled     string
		wantEntrypoints string
		wantRule        string
	}{
		{
			name:            "every field given",
			body:            `{"tcp_enabled":true,"tcp_entrypoints":"tcp-alt","tcp_sni_rule":"HostSNI(` + "`a.example.com`" + `)"}`,
			wantEnabled:     "1",
			wantEntrypoints: "tcp-alt",
			wantRule:        "HostSNI(`a.example.com`)",
		},
		{
			name:            "no entrypoints falls back to tcp",
			body:            `{"tcp_enabled":false}`,
			wantEnabled:     "0",
			wantEntrypoints: "tcp",
			wantRule:        "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := testutil.NewTempDB(t)
			handler := NewConfigHandler(db.DB)
			seedResource(t, db, "res-1", "active")

			rec := call(t, handler.UpdateTCPConfig, http.MethodPut, "/api/resources/res-1/config/tcp",
				tt.body, params("id", "res-1"))

			body := wantStatus(t, rec, http.StatusOK)
			if body["tcp_entrypoints"] != tt.wantEntrypoints {
				t.Fatalf("expected entrypoints %q in the body, got %v", tt.wantEntrypoints, body["tcp_entrypoints"])
			}
			if got := resourceColumn(t, db, "res-1", "tcp_enabled"); got != tt.wantEnabled {
				t.Fatalf("expected tcp_enabled %s, got %s", tt.wantEnabled, got)
			}
			if got := resourceColumn(t, db, "res-1", "tcp_entrypoints"); got != tt.wantEntrypoints {
				t.Fatalf("expected tcp_entrypoints %q, got %q", tt.wantEntrypoints, got)
			}
			if got := resourceColumn(t, db, "res-1", "tcp_sni_rule"); got != tt.wantRule {
				t.Fatalf("expected tcp_sni_rule %q, got %q", tt.wantRule, got)
			}
		})
	}
}

func TestConfigHandler_UpdateMTLSConfig(t *testing.T) {
	tests := []struct {
		name              string
		globalEnabled     int
		body              string
		wantStatus        int
		wantMTLS          string
		wantTLSHardening  string
		wantHardeningNote bool
	}{
		{
			name:              "enabling turns tls hardening off",
			globalEnabled:     1,
			body:              `{"mtls_enabled":true}`,
			wantStatus:        http.StatusOK,
			wantMTLS:          "1",
			wantTLSHardening:  "0",
			wantHardeningNote: true,
		},
		{
			name:             "disabling leaves tls hardening alone",
			globalEnabled:    1,
			body:             `{"mtls_enabled":false}`,
			wantStatus:       http.StatusOK,
			wantMTLS:         "0",
			wantTLSHardening: "1",
		},
		{
			name:             "disabling needs no global mtls",
			globalEnabled:    0,
			body:             `{"mtls_enabled":false}`,
			wantStatus:       http.StatusOK,
			wantMTLS:         "0",
			wantTLSHardening: "1",
		},
		{
			name:             "enabling without global mtls is refused",
			globalEnabled:    0,
			body:             `{"mtls_enabled":true}`,
			wantStatus:       http.StatusBadRequest,
			wantMTLS:         "0",
			wantTLSHardening: "1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := testutil.NewTempDB(t)
			handler := NewConfigHandler(db.DB)
			seedResource(t, db, "res-1", "active")
			testutil.MustExec(t, db, "UPDATE resources SET tls_hardening_enabled = 1 WHERE id = 'res-1'")
			testutil.MustExec(t, db, "UPDATE mtls_config SET enabled = ? WHERE id = 1", tt.globalEnabled)

			rec := call(t, handler.UpdateMTLSConfig, http.MethodPut, "/api/resources/res-1/config/mtls",
				tt.body, params("id", "res-1"))

			if tt.wantStatus != http.StatusOK {
				wantError(t, rec, tt.wantStatus, "invalid_request")
			} else {
				body := wantStatus(t, rec, http.StatusOK)
				_, noted := body["tls_hardening_enabled"]
				if noted != tt.wantHardeningNote {
					t.Fatalf("expected the hardening note present=%v, body %v", tt.wantHardeningNote, body)
				}
			}
			if got := resourceColumn(t, db, "res-1", "mtls_enabled"); got != tt.wantMTLS {
				t.Fatalf("expected mtls_enabled %s, got %s", tt.wantMTLS, got)
			}
			if got := resourceColumn(t, db, "res-1", "tls_hardening_enabled"); got != tt.wantTLSHardening {
				t.Fatalf("expected tls_hardening_enabled %s, got %s", tt.wantTLSHardening, got)
			}
		})
	}
}

func TestConfigHandler_UpdateMTLSWhitelistConfig(t *testing.T) {
	tests := []struct {
		name         string
		body         string
		wantRules    string
		wantHeaders  string
		wantCode     string
		wantExternal string
		wantMessage  string
		wantInterval string
	}{
		{
			name:         "an empty body stores the defaults",
			body:         `{}`,
			wantRules:    "[]",
			wantHeaders:  "{}",
			wantCode:     "403",
			wantExternal: "",
		},
		{
			name:         "external data left blank on the screen, sent as an empty object, is stored as nothing",
			body:         `{"rules":[],"request_headers":{},"reject_code":403,"external_data":{}}`,
			wantRules:    "[]",
			wantHeaders:  "{}",
			wantCode:     "403",
			wantExternal: "",
		},
		{
			name:         "external data sent as null is stored as nothing",
			body:         `{"external_data":null}`,
			wantRules:    "[]",
			wantHeaders:  "{}",
			wantCode:     "403",
			wantExternal: "",
		},
		{
			name:         "empty nested external headers are also blank",
			body:         `{"external_data":{"headers":{}}}`,
			wantRules:    "[]",
			wantHeaders:  "{}",
			wantCode:     "403",
			wantExternal: "",
		},
		{
			name: "every field given",
			body: `{"rules":[{"type":"header","headers":{"X-A":"1"}}],"request_headers":{"X-Cert":"[[.Cert.Subject.CommonName]]"},` +
				`"reject_message":"go away","reject_code":401,"refresh_interval":"30s","external_data":{"url":"https://10.0.0.1","headers":{}}}`,
			wantRules:    `[{"headers":{"X-A":"1"},"type":"header"}]`,
			wantHeaders:  `{"X-Cert":"[[.Cert.Subject.CommonName]]"}`,
			wantCode:     "401",
			wantExternal: `{"url":"https://10.0.0.1"}`,
			wantMessage:  "go away",
			wantInterval: "30s",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := testutil.NewTempDB(t)
			handler := NewConfigHandler(db.DB)
			seedResource(t, db, "res-1", "active")

			rec := call(t, handler.UpdateMTLSWhitelistConfig, http.MethodPut,
				"/api/resources/res-1/config/mtlswhitelist", tt.body, params("id", "res-1"))

			body := wantStatus(t, rec, http.StatusOK)
			if body["mtls_rules"] != tt.wantRules {
				t.Fatalf("expected rules %q in the body, got %v", tt.wantRules, body["mtls_rules"])
			}
			for column, want := range map[string]string{
				"mtls_rules":            tt.wantRules,
				"mtls_request_headers":  tt.wantHeaders,
				"mtls_reject_code":      tt.wantCode,
				"mtls_external_data":    tt.wantExternal,
				"mtls_reject_message":   tt.wantMessage,
				"mtls_refresh_interval": tt.wantInterval,
			} {
				if got := resourceColumn(t, db, "res-1", column); got != want {
					t.Fatalf("expected %s %q, got %q", column, want, got)
				}
			}
		})
	}
}

func TestConfigHandler_UpdateHeadersConfig(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewConfigHandler(db.DB)
	seedResource(t, db, "res-1", "active")

	rec := call(t, handler.UpdateHeadersConfig, http.MethodPut, "/api/resources/res-1/config/headers",
		`{"custom_headers":{"X-Forwarded-Host":"a.example.com","X-Empty":""}}`, params("id", "res-1"))

	body := wantStatus(t, rec, http.StatusOK)
	headers, ok := body["custom_headers"].(map[string]interface{})
	if !ok || headers["X-Forwarded-Host"] != "a.example.com" {
		t.Fatalf("expected the headers echoed, got %v", body["custom_headers"])
	}
	if got := resourceColumn(t, db, "res-1", "custom_headers"); got != `{"X-Empty":"","X-Forwarded-Host":"a.example.com"}` {
		t.Fatalf("expected the headers stored as sorted JSON, got %q", got)
	}
}

// The headers field is required: a body without it changes nothing.
func TestConfigHandler_UpdateHeadersConfigNeedsTheField(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewConfigHandler(db.DB)
	seedResource(t, db, "res-1", "active")

	rec := call(t, handler.UpdateHeadersConfig, http.MethodPut, "/api/resources/res-1/config/headers",
		`{}`, params("id", "res-1"))

	wantError(t, rec, http.StatusBadRequest, "invalid_request")
	if got := resourceColumn(t, db, "res-1", "custom_headers"); got != "" {
		t.Fatalf("a refused update stored %q", got)
	}
}

// A database that cannot answer is reported as the service's fault, without
// the driver's text.
func TestConfigHandler_UpdateWithTheDatabaseGone(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewConfigHandler(db.DB)
	seedResource(t, db, "res-1", "active")
	if err := db.Close(); err != nil {
		t.Fatalf("closing the database failed: %v", err)
	}

	rec := call(t, handler.UpdateTLSConfig, http.MethodPut, "/api/resources/res-1/config/tls",
		`{"tls_domains":"a.example.com"}`, params("id", "res-1"))
	wantError(t, rec, http.StatusInternalServerError, "internal_error")
	if body := rec.Body.String(); strings.Contains(body, "sql") || strings.Contains(body, "closed") {
		t.Fatalf("the envelope named an internal: %s", body)
	}
}

// Turning mTLS on for a resource reads the global setting first and then
// writes. A failure at either step is the service's fault, and neither may
// leave the resource changed.
func TestConfigHandler_UpdateMTLSConfigFailures(t *testing.T) {
	tests := []struct {
		name    string
		prepare func(*testing.T, *database.DB)
	}{
		{"the global setting cannot be read", func(t *testing.T, db *database.DB) {
			testutil.MustExec(t, db, `ALTER TABLE mtls_config RENAME TO mtls_config_gone`)
		}},
		{"the update is turned down", func(t *testing.T, db *database.DB) {
			testutil.MustExec(t, db, `UPDATE mtls_config SET enabled = 1 WHERE id = 1`)
			refuse(t, db, "UPDATE", "resources")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := testutil.NewTempDB(t)
			seedResource(t, db, "res-1", "active")
			tt.prepare(t, db)

			rec := call(t, NewConfigHandler(db.DB).UpdateMTLSConfig, http.MethodPut,
				"/api/resources/res-1/config/mtls", `{"mtls_enabled":true}`, params("id", "res-1"))

			wantError(t, rec, http.StatusInternalServerError, "internal_error")
			if got := resourceColumn(t, db, "res-1", "mtls_enabled"); got != "0" {
				t.Errorf("mtls_enabled = %q after a failure, want 0", got)
			}
		})
	}
}
