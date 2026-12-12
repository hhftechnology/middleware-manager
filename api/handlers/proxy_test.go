package handlers

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	apierrors "github.com/hhftechnology/middleware-manager/api/errors"
	"github.com/hhftechnology/middleware-manager/internal/testutil"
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

	c, rec := testutil.NewContext(t, http.MethodPost, "/api/traefik-config/invalidate", nil)
	handler.InvalidateCache(c)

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

	c, rec := testutil.NewContext(t, http.MethodGet, "/api/traefik-config/status", nil)
	handler.GetProxyStatus(c)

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

	c, rec := testutil.NewContext(t, http.MethodGet, "/api/traefik-config", nil)
	handler.GetTraefikConfig(c)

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
