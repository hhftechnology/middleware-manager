package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	apierrors "github.com/hhftechnology/middleware-manager/api/errors"
	"github.com/hhftechnology/middleware-manager/internal/testutil"
	"github.com/hhftechnology/middleware-manager/models"
	"github.com/hhftechnology/middleware-manager/services"
)

// mockConfigProxy creates a minimal config proxy for testing
func newTestConfigProxy(t *testing.T) *services.ConfigProxy {
	t.Helper()
	db := testutil.NewTempDB(t)
	cm := testutil.NewTestConfigManager(t)
	return services.NewConfigProxy(db, cm, "")
}

// TestNewProxyHandler tests proxy handler creation
func TestNewProxyHandler(t *testing.T) {
	configProxy := newTestConfigProxy(t)
	handler := NewProxyHandler(configProxy)

	if handler == nil {
		t.Fatal("NewProxyHandler() returned nil")
	}
	if handler.ConfigProxy == nil {
		t.Error("handler.ConfigProxy is nil")
	}
}

// TestProxyHandler_InvalidateCache tests cache invalidation
func TestProxyHandler_InvalidateCache(t *testing.T) {
	configProxy := newTestConfigProxy(t)
	handler := NewProxyHandler(configProxy)

	c, rec := testutil.NewRequest(t, http.MethodPost, "/api/traefik-config/invalidate", nil)
	handler.InvalidateCache(rec, c)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var response map[string]interface{}
	json.Unmarshal(rec.Body.Bytes(), &response)

	if response["message"] == nil {
		t.Error("expected message in response")
	}
}

// TestProxyHandler_GetProxyStatus tests proxy status endpoint
func TestProxyHandler_GetProxyStatus(t *testing.T) {
	configProxy := newTestConfigProxy(t)
	handler := NewProxyHandler(configProxy)

	c, rec := testutil.NewRequest(t, http.MethodGet, "/api/traefik-config/status", nil)
	handler.GetProxyStatus(rec, c)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var response map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("body %q is not JSON: %v", rec.Body.String(), err)
	}

	if response["status"] == nil {
		t.Error("expected status in response")
	}
	if response["message"] == nil {
		t.Error("expected message in response")
	}
	// The upstream is unreachable in this test, so this is the unhealthy path.
	// It must say so without naming what it failed to reach: anything that can
	// open a connection to this port can read it.
	if response["status"] != "unhealthy" {
		t.Errorf("status = %v, want unhealthy with no upstream to reach", response["status"])
	}
	if _, ok := response["error"]; ok {
		t.Errorf("status response carries an error field: %s", rec.Body.String())
	}
	assertNoUpstreamDetail(t, rec.Body.String())
}

// TestProxyHandler_GetTraefikConfig covers the failure this endpoint actually
// has in the field: the upstream cannot be reached. Traefik polls it
// unauthenticated, so the answer is the standard envelope and the reason stays
// in the log.
func TestProxyHandler_GetTraefikConfig(t *testing.T) {
	configProxy := newTestConfigProxy(t)
	handler := NewProxyHandler(configProxy)

	c, rec := testutil.NewRequest(t, http.MethodGet, "/api/traefik-config", nil)
	handler.GetTraefikConfig(rec, c)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusBadGateway, rec.Body.String())
	}

	var resp apierrors.APIError
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("body %q is not the error envelope: %v", rec.Body.String(), err)
	}
	if resp.Code != apierrors.CodeUpstreamUnavailable {
		t.Errorf("code = %q, want %q", resp.Code, apierrors.CodeUpstreamUnavailable)
	}
	if resp.Status != http.StatusBadGateway {
		t.Errorf("status in body = %d, want %d", resp.Status, http.StatusBadGateway)
	}
	if resp.Message == "" {
		t.Error("the envelope carries no message")
	}
	assertNoUpstreamDetail(t, rec.Body.String())
}

// assertNoUpstreamDetail fails if a response body names the upstream or the
// transport failure behind it. These fragments are what the old bodies carried:
// the issue report for #107 quotes a response containing the Pangolin URL and
// the DNS failure verbatim.
func assertNoUpstreamDetail(t *testing.T, body string) {
	t.Helper()
	for _, fragment := range []string{
		"http://",
		"dial tcp",
		"lookup",
		"no such host",
		"unsupported protocol",
		"connection refused",
		"pangolin",
		"3001",
		"failed to fetch",
	} {
		if strings.Contains(strings.ToLower(body), fragment) {
			t.Errorf("response names %q, which the caller must not see: %s", fragment, body)
		}
	}
}

// TestProxyHandlerStandaloneTraefik covers a deployment with no Pangolin: the
// Traefik source is active and no Pangolin address is set. Both endpoints must
// still answer, because Traefik polls the config endpoint and the UI polls the
// status one.
func TestProxyHandlerStandaloneTraefik(t *testing.T) {
	traefik := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/version" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"Version": "3.6.12"})
	}))
	defer traefik.Close()

	cm := testutil.NewTestConfigManager(t)
	if err := cm.UpdateDataSource("traefik", models.DataSourceConfig{Type: models.TraefikAPI, URL: traefik.URL}); err != nil {
		t.Fatalf("UpdateDataSource(traefik): %v", err)
	}
	if err := cm.SetActiveDataSource("traefik"); err != nil {
		t.Fatalf("SetActiveDataSource(traefik): %v", err)
	}
	handler := NewProxyHandler(services.NewConfigProxy(testutil.NewTempDB(t), cm, ""))

	tests := []struct {
		name  string
		path  string
		serve func(*ProxyHandler) http.HandlerFunc
		check func(t *testing.T, body map[string]interface{})
	}{
		{
			name:  "status is healthy",
			path:  "/api/traefik-config/status",
			serve: func(h *ProxyHandler) http.HandlerFunc { return h.GetProxyStatus },
			check: func(t *testing.T, body map[string]interface{}) {
				if body["status"] != "healthy" {
					t.Errorf("status = %#v, want healthy", body["status"])
				}
			},
		},
		{
			name:  "config with nothing to serve has no empty http section",
			path:  "/api/traefik-config",
			serve: func(h *ProxyHandler) http.HandlerFunc { return h.GetTraefikConfig },
			check: func(t *testing.T, body map[string]interface{}) {
				// Traefik refuses an http section that is present but
				// empty ("http cannot be a standalone element").
				if section, present := body["http"]; present {
					t.Errorf("the config carries an http section with nothing in it: %#v", section)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, rec := testutil.NewRequest(t, http.MethodGet, tt.path, nil)
			tt.serve(handler)(rec, c)
			if rec.Code != http.StatusOK {
				t.Fatalf("code = %d, want 200: %s", rec.Code, rec.Body.String())
			}
			var body map[string]interface{}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			tt.check(t, body)
		})
	}
}

// TestProxyHandlerReportsSkippedOverrides covers the warnings on the status
// endpoint: an override the merge left out is listed with its reason, and a
// merge that left nothing out answers an empty list rather than null.
func TestProxyHandlerReportsSkippedOverrides(t *testing.T) {
	const upstream = `{"http":{"routers":{"router-1":{"rule":"Host(` + "`app.example.com`" + `)","service":"svc",` +
		`"tls":{"options":"resource-1-mtls"}}},"services":{"svc":{"loadBalancer":{"servers":[{"url":"http://10.0.0.1:80"}]}}}},` +
		`"tls":{"options":{"resource-1-mtls":{"clientAuth":{"clientAuthType":"RequireAndVerifyClientCert"}}}}}`
	pangolin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(upstream))
	}))
	defer pangolin.Close()

	tests := []struct {
		name      string
		hardening int
		wantCodes []interface{}
	}{
		{name: "no override", wantCodes: []interface{}{}},
		{name: "hardened TLS on a router with Pangolin's mTLS", hardening: 1, wantCodes: []interface{}{"pangolin_mtls"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := testutil.NewTempDB(t)
			if _, err := db.Exec(`INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints, tls_hardening_enabled)
				VALUES ('res-1', 'router-1', 'app.example.com', 'svc', 'org', 'site', 'active', 'websecure', ?)`, tt.hardening); err != nil {
				t.Fatalf("insert resource: %v", err)
			}
			handler := NewProxyHandler(services.NewConfigProxy(db, testutil.NewTestConfigManager(t), pangolin.URL))

			c, rec := testutil.NewRequest(t, http.MethodGet, "/api/traefik-config/status", nil)
			handler.GetProxyStatus(rec, c)
			var body struct {
				Status       string                   `json:"status"`
				Warnings     []map[string]interface{} `json:"warnings"`
				PangolinMTLS []string                 `json:"pangolin_mtls"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode %s: %v", rec.Body.String(), err)
			}
			if body.Status != "healthy" || body.Warnings == nil {
				t.Fatalf("status = %q, warnings = %v, want healthy with a list: %s", body.Status, body.Warnings, rec.Body.String())
			}
			codes := []interface{}{}
			for _, w := range body.Warnings {
				codes = append(codes, w["code"])
				if w["resource_id"] != "res-1" || w["router"] != "router-1" || w["message"] == "" {
					t.Errorf("warning does not name the resource, router and reason: %v", w)
				}
			}
			if !reflect.DeepEqual(codes, tt.wantCodes) {
				t.Errorf("warning codes = %v, want %v", codes, tt.wantCodes)
			}
			// The resource is named either way, so the screen can lock its
			// TLS settings before anyone tries one.
			if !reflect.DeepEqual(body.PangolinMTLS, []string{"res-1"}) {
				t.Errorf("pangolin_mtls = %v, want [res-1]: %s", body.PangolinMTLS, rec.Body.String())
			}
		})
	}
}
