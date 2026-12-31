package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	apierrors "github.com/hhftechnology/middleware-manager/api/errors"
	"github.com/hhftechnology/middleware-manager/internal/testutil"
)

// route is one method and path pair the server answers.
type route struct {
	method string
	path   string
}

// wantRoutes is the whole route table, written out rather than derived, so
// that a route added, removed or renamed shows up here as a diff to read
// instead of passing silently. Two of these are the frozen contract Traefik
// polls — GET /api/v1/traefik-config and GET /api/traefik-config — and must
// not change path whatever else does.
var wantRoutes = []route{
	{"GET", "/api/auth/session"},
	{"POST", "/api/auth/login"},
	{"POST", "/api/auth/logout"},
	{"DELETE", "/api/middlewares/{id}"},
	{"DELETE", "/api/mtls/ca"},
	{"DELETE", "/api/mtls/clients/{id}"},
	{"DELETE", "/api/plugins/remove"},
	{"DELETE", "/api/resources/{id}"},
	{"DELETE", "/api/resources/{id}/external-middlewares/{name}"},
	{"DELETE", "/api/resources/{id}/middlewares/{middlewareId}"},
	{"DELETE", "/api/browser-gateways/{gatewayId}/middlewares/{middlewareId}"},
	{"DELETE", "/api/browser-gateways/{gatewayId}/external-middlewares/{name}"},
	{"DELETE", "/api/resources/{id}/service"},
	{"DELETE", "/api/services/{id}"},
	{"GET", "/api/datasource"},
	{"GET", "/api/datasource/active"},
	{"GET", "/api/middlewares"},
	{"GET", "/api/middlewares/{id}"},
	{"GET", "/api/mtls/clients"},
	{"GET", "/api/mtls/clients/{id}"},
	{"GET", "/api/mtls/crl"},
	{"GET", "/api/mtls/revocation"},
	{"POST", "/api/mtls/ca/rollover"},
	{"POST", "/api/mtls/ca/end-overlap"},
	{"POST", "/api/mtls/ca/cleanup"},
	{"GET", "/api/mtls/clients/{id}/download"},
	{"GET", "/api/mtls/config"},
	{"GET", "/api/mtls/middleware/config"},
	{"GET", "/api/mtls/plugin/check"},
	{"GET", "/api/plugins"},
	{"GET", "/api/plugins/{name}/usage"},
	{"GET", "/api/plugins/catalogue"},
	{"GET", "/api/plugins/updates"},
	{"GET", "/api/plugins/configpath"},
	{"GET", "/api/resources"},
	{"GET", "/api/resources/{id}"},
	{"GET", "/api/resources/{id}/external-middlewares"},
	{"GET", "/api/resources/{id}/service"},
	{"GET", "/api/security/config"},
	{"GET", "/api/services"},
	{"GET", "/api/services/{id}"},
	{"GET", "/api/traefik-config"},
	{"GET", "/api/traefik-config/status"},
	{"GET", "/api/traefik/data"},
	{"GET", "/api/traefik/entrypoints"},
	{"GET", "/api/traefik/middlewares"},
	{"GET", "/api/traefik/overview"},
	{"GET", "/api/traefik/routers"},
	{"GET", "/api/traefik/services"},
	{"GET", "/api/traefik/version"},
	{"GET", "/api/v1/traefik-config"},
	{"GET", "/api/v1/traefik-config/status"},
	{"GET", "/api/version"},
	{"GET", "/health"},
	{"GET", "/ready"},
	{"POST", "/api/datasource/{name}/test"},
	{"POST", "/api/middlewares"},
	{"POST", "/api/mtls/ca"},
	{"POST", "/api/mtls/clients"},
	{"POST", "/api/plugins/install"},
	{"POST", "/api/resources/{id}/external-middlewares"},
	{"POST", "/api/resources/{id}/middlewares"},
	{"POST", "/api/browser-gateways/{gatewayId}/middlewares"},
	{"POST", "/api/browser-gateways/{gatewayId}/external-middlewares"},
	{"POST", "/api/resources/{id}/middlewares/bulk"},
	{"POST", "/api/resources/{id}/service"},
	{"POST", "/api/resources/bulk-delete-disabled"},
	{"POST", "/api/security/check-duplicates"},
	{"POST", "/api/services"},
	{"POST", "/api/traefik-config/invalidate"},
	{"POST", "/api/v1/traefik-config/invalidate"},
	{"PUT", "/api/datasource/{name}"},
	{"PUT", "/api/browser-gateways/{gatewayId}/mtls"},
	{"PUT", "/api/datasource/active"},
	{"PUT", "/api/middlewares/{id}"},
	{"PUT", "/api/mtls/clients/{id}/revoke"},
	{"PUT", "/api/mtls/config/path"},
	{"PUT", "/api/mtls/disable"},
	{"PUT", "/api/mtls/enable"},
	{"PUT", "/api/mtls/middleware/config"},
	{"PUT", "/api/plugins/configpath"},
	{"PUT", "/api/resources/{id}/config/headers"},
	{"PUT", "/api/resources/{id}/config/http"},
	{"PUT", "/api/resources/{id}/config/mtls"},
	{"PUT", "/api/resources/{id}/config/mtlswhitelist"},
	{"PUT", "/api/resources/{id}/config/priority"},
	{"PUT", "/api/resources/{id}/config/secure-headers"},
	{"PUT", "/api/resources/{id}/config/tcp"},
	{"PUT", "/api/resources/{id}/config/tls"},
	{"PUT", "/api/resources/{id}/config/tls-hardening"},
	{"PUT", "/api/security/post-quantum-only/disable"},
	{"PUT", "/api/security/post-quantum-only/enable"},
	{"PUT", "/api/security/secure-headers/config"},
	{"PUT", "/api/security/secure-headers/disable"},
	{"PUT", "/api/security/secure-headers/enable"},
	{"PUT", "/api/security/tls-hardening/disable"},
	{"PUT", "/api/security/tls-hardening/enable"},
	{"PUT", "/api/services/{id}"},
}

func newTestServer(t *testing.T) *Server {
	t.Helper()
	db := testutil.NewTempDB(t)
	cm := testutil.NewTestConfigManager(t)
	return NewServer(db, ServerConfig{Port: "0"}, cm, filepath.Join(t.TempDir(), "traefik.yml"))
}

func TestRouteTable(t *testing.T) {
	srv := newTestServer(t)

	registered := map[route]bool{}
	for _, r := range srv.routes {
		registered[route{r.Method, r.Path}] = true
	}

	wanted := map[route]bool{}
	for _, r := range wantRoutes {
		if wanted[r] {
			t.Errorf("%s %s is listed twice in wantRoutes", r.method, r.path)
		}
		wanted[r] = true
	}

	var missing, unexpected []string
	for r := range wanted {
		if !registered[r] {
			missing = append(missing, r.method+" "+r.path)
		}
	}
	for r := range registered {
		if !wanted[r] {
			unexpected = append(unexpected, r.method+" "+r.path)
		}
	}
	sort.Strings(missing)
	sort.Strings(unexpected)

	for _, r := range missing {
		t.Errorf("route %s is expected but not registered", r)
	}
	for _, r := range unexpected {
		t.Errorf("route %s is registered but not expected; add it to wantRoutes", r)
	}
}

// TestFrozenContractRoutesAreRegistered states the two paths separately from
// the table above, because they are the ones another system polls: Traefik's
// HTTP provider is pointed at them by an operator's static configuration, and
// renaming either breaks every installation at once.
func TestFrozenContractRoutesAreRegistered(t *testing.T) {
	srv := newTestServer(t)

	registered := map[route]bool{}
	for _, r := range srv.routes {
		registered[route{r.Method, r.Path}] = true
	}

	for _, r := range []route{
		{http.MethodGet, "/api/v1/traefik-config"},
		{http.MethodGet, "/api/traefik-config"},
	} {
		if !registered[r] {
			t.Errorf("%s %s is not registered; this is the contract Traefik polls", r.method, r.path)
		}
	}
}

// TestErrorEnvelope covers what a caller gets when a request fails. Every
// failure carries the same four fields, the status in the body matches the
// status on the response, and the request id matches the header, so a report
// of a failure can be found in the log.
func TestErrorEnvelope(t *testing.T) {
	srv := newTestServer(t)

	tests := []struct {
		name       string
		method     string
		path       string
		body       string
		wantStatus int
		wantCode   apierrors.Code
	}{
		{
			name:       "unknown api path",
			method:     http.MethodGet,
			path:       "/api/does-not-exist",
			wantStatus: http.StatusNotFound,
			wantCode:   apierrors.CodeNotFound,
		},
		{
			name:       "unknown api v1 path",
			method:     http.MethodGet,
			path:       "/api/v1/does-not-exist",
			wantStatus: http.StatusNotFound,
			wantCode:   apierrors.CodeNotFound,
		},
		{
			name:       "body that is not json",
			method:     http.MethodPost,
			path:       "/api/middlewares",
			body:       "{not json",
			wantStatus: http.StatusBadRequest,
			wantCode:   apierrors.CodeInvalidRequest,
		},
		{
			name:       "body missing required fields",
			method:     http.MethodPost,
			path:       "/api/middlewares",
			body:       `{}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   apierrors.CodeInvalidRequest,
		},
		{
			name:       "body over the cap",
			method:     http.MethodPost,
			path:       "/api/middlewares",
			body:       oversizedJSON(),
			wantStatus: http.StatusRequestEntityTooLarge,
			wantCode:   apierrors.CodePayloadTooLarge,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
			req.Header.Set("Content-Type", "application/json")
			srv.router.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("%s %s status = %d, want %d; body: %s",
					tc.method, tc.path, rec.Code, tc.wantStatus, rec.Body.String())
			}

			var resp apierrors.APIError
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("body %q is not the error envelope: %v", rec.Body.String(), err)
			}
			if resp.Code != tc.wantCode {
				t.Errorf("code = %q, want %q", resp.Code, tc.wantCode)
			}
			if resp.Status != tc.wantStatus {
				t.Errorf("status in body = %d, want %d", resp.Status, tc.wantStatus)
			}
			if resp.Message == "" {
				t.Error("the envelope carries no message")
			}
			if id := rec.Header().Get(requestIDHeader); resp.RequestID != id {
				t.Errorf("request_id in body = %q, header = %q; they must match", resp.RequestID, id)
			}
		})
	}
}

// TestErrorEnvelopeNamesNoInternals holds the line that the envelope exists
// for: no response to an anonymous caller may carry Go error text. The
// fragments below are what the old bodies contained.
func TestErrorEnvelopeNamesNoInternals(t *testing.T) {
	srv := newTestServer(t)

	for _, tc := range []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"bad json", http.MethodPost, "/api/middlewares", "{not json"},
		{"bad json on a service", http.MethodPost, "/api/services", "{not json"},
		{"bad json on a resource config", http.MethodPut, "/api/resources/abc/config/http", "{not json"},
		{"oversized body", http.MethodPost, "/api/middlewares", oversizedJSON()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
			req.Header.Set("Content-Type", "application/json")
			srv.router.ServeHTTP(rec, req)

			body := rec.Body.String()
			for _, fragment := range []string{
				"json:",
				"invalid character",
				"unmarshal",
				"cannot be reached",
				"*models.",
				"*handlers.",
				"Error:Field",
				"http: request body too large",
			} {
				if strings.Contains(body, fragment) {
					t.Errorf("response leaks %q: %s", fragment, body)
				}
			}
		})
	}
}

// oversizedJSON returns a syntactically valid document larger than the body
// cap for an ordinary route, so the read is stopped part-way.
func oversizedJSON() string {
	return fmt.Sprintf(`{"name":%q}`, strings.Repeat("a", int(bodyLimitDefault)+1024))
}
