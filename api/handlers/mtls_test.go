package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/hhftechnology/middleware-manager/internal/testutil"
	"github.com/hhftechnology/middleware-manager/models"
)

// TestNewMTLSHandler tests mTLS handler creation
func TestNewMTLSHandler(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewMTLSHandler(db.DB)

	if handler == nil {
		t.Fatal("NewMTLSHandler() returned nil")
	}
	if handler.DB == nil {
		t.Error("handler.DB is nil")
	}
	if handler.CertGenerator == nil {
		t.Error("handler.CertGenerator is nil")
	}
}

// TestMTLSHandler_SetTraefikConfigPath tests setting config path
func TestMTLSHandler_SetTraefikConfigPath(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewMTLSHandler(db.DB)

	testPath := "/etc/traefik/traefik.yml"
	handler.SetTraefikConfigPath(testPath)

	if handler.TraefikStaticConfigPath != testPath {
		t.Errorf("TraefikStaticConfigPath = %q, want %q", handler.TraefikStaticConfigPath, testPath)
	}
}

// TestMTLSHandler_GetConfig tests fetching mTLS config
func TestMTLSHandler_GetConfig(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewMTLSHandler(db.DB)

	c, rec := testutil.NewRequest(t, http.MethodGet, "/api/mtls/config", nil)
	handler.GetConfig(rec, c)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var config map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &config); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	// Should have mTLS config fields
	if config["enabled"] == nil {
		t.Error("expected 'enabled' in response")
	}
	if config["client_count"] == nil {
		t.Error("expected 'client_count' in response")
	}
}

// TestMTLSHandler_EnableMTLS_NoCA tests enabling mTLS without a CA
func TestMTLSHandler_EnableMTLS_NoCA(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewMTLSHandler(db.DB)

	c, rec := testutil.NewRequest(t, http.MethodPost, "/api/mtls/enable", nil)
	handler.EnableMTLS(rec, c)

	// Should fail without a CA configured
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400 (no CA), got %d: %s", rec.Code, rec.Body.String())
	}
}

// TestMTLSHandler_DisableMTLS tests disabling mTLS
func TestMTLSHandler_DisableMTLS(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewMTLSHandler(db.DB)

	c, rec := testutil.NewRequest(t, http.MethodPost, "/api/mtls/disable", nil)
	handler.DisableMTLS(rec, c)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var response map[string]interface{}
	json.Unmarshal(rec.Body.Bytes(), &response)

	if response["enabled"] != false {
		t.Errorf("expected enabled false, got %v", response["enabled"])
	}
}

// TestMTLSHandler_CreateCA_InvalidRequest tests invalid CA creation request
func TestMTLSHandler_CreateCA_InvalidRequest(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewMTLSHandler(db.DB)

	body := bytes.NewBufferString(`{invalid}`)
	c, rec := testutil.NewRequest(t, http.MethodPost, "/api/mtls/ca", body)
	handler.CreateCA(rec, c)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", rec.Code)
	}
}

// TestMTLSHandler_GetClients tests fetching client certificates
func TestMTLSHandler_GetClients(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewMTLSHandler(db.DB)

	c, rec := testutil.NewRequest(t, http.MethodGet, "/api/mtls/clients", nil)
	handler.GetClients(rec, c)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var clients []map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &clients); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	// Should return empty array
	if clients == nil {
		t.Error("expected empty array, got nil")
	}
}

// TestMTLSHandler_GetClient_NotFound tests fetching non-existent client
func TestMTLSHandler_GetClient_NotFound(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewMTLSHandler(db.DB)

	c, rec := testutil.NewRequest(t, http.MethodGet, "/api/mtls/clients/nonexistent", nil)
	c.SetPathValue("id", "nonexistent")
	handler.GetClient(rec, c)

	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d", rec.Code)
	}
}

// TestMTLSHandler_CreateClient_NoCA tests creating client without CA
func TestMTLSHandler_CreateClient_NoCA(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewMTLSHandler(db.DB)

	body := bytes.NewBufferString(`{"name": "test-client"}`)
	c, rec := testutil.NewRequest(t, http.MethodPost, "/api/mtls/clients", body)
	handler.CreateClient(rec, c)

	// Should fail without CA
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400 (no CA), got %d: %s", rec.Code, rec.Body.String())
	}
}

// TestMTLSHandler_CreateClient_InvalidRequest tests invalid client creation
func TestMTLSHandler_CreateClient_InvalidRequest(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewMTLSHandler(db.DB)

	body := bytes.NewBufferString(`{invalid}`)
	c, rec := testutil.NewRequest(t, http.MethodPost, "/api/mtls/clients", body)
	handler.CreateClient(rec, c)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", rec.Code)
	}
}

// TestMTLSHandler_DeleteClient_NotFound tests deleting non-existent client
func TestMTLSHandler_DeleteClient_NotFound(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewMTLSHandler(db.DB)

	c, rec := testutil.NewRequest(t, http.MethodDelete, "/api/mtls/clients/nonexistent", nil)
	c.SetPathValue("id", "nonexistent")
	handler.DeleteClient(rec, c)

	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d", rec.Code)
	}
}

// TestMTLSHandler_RevokeClient_NotFound tests revoking non-existent client
func TestMTLSHandler_RevokeClient_NotFound(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewMTLSHandler(db.DB)

	c, rec := testutil.NewRequest(t, http.MethodPost, "/api/mtls/clients/nonexistent/revoke", nil)
	c.SetPathValue("id", "nonexistent")
	handler.RevokeClient(rec, c)

	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d", rec.Code)
	}
}

// TestMTLSHandler_UpdateMiddlewareConfig tests updating middleware config
func TestMTLSHandler_UpdateMiddlewareConfig(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewMTLSHandler(db.DB)

	body := bytes.NewBufferString(`{
		"rules": "[{\"type\":\"header\",\"headers\":{\"X-A\":\"1\"}}]",
		"request_headers": "{\"X-Client-CN\":\"[[.Cert.Subject.CommonName]]\"}",
		"reject_message": "Access denied",
		"refresh_interval": 300
	}`)

	c, rec := testutil.NewRequest(t, http.MethodPut, "/api/mtls/middleware", body)
	handler.UpdateMiddlewareConfig(rec, c)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// Verify database was updated
	var rules string
	db.DB.QueryRow("SELECT middleware_rules FROM mtls_config WHERE id = 1").Scan(&rules)
	if rules != `[{"type":"header","headers":{"X-A":"1"}}]` {
		t.Errorf("stored rules = %q", rules)
	}
}

// TestMTLSHandler_UpdateMiddlewareConfig_InvalidJSON tests invalid request
func TestMTLSHandler_UpdateMiddlewareConfig_InvalidJSON(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewMTLSHandler(db.DB)

	body := bytes.NewBufferString(`{invalid}`)
	c, rec := testutil.NewRequest(t, http.MethodPut, "/api/mtls/middleware", body)
	handler.UpdateMiddlewareConfig(rec, c)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", rec.Code)
	}
}

// TestMTLSHandler_GetConfig_NoCA validates config response when CA is absent
func TestMTLSHandler_GetConfig_NoCA(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewMTLSHandler(db.DB)

	c, rec := testutil.NewRequest(t, http.MethodGet, "/api/mtls/config", nil)
	handler.GetConfig(rec, c)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var resp models.MTLSConfigResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	if resp.HasCA {
		t.Errorf("expected HasCA to be false when no CA exists")
	}
	if resp.CACert != "" {
		t.Errorf("expected CACert to be empty in config response")
	}
}

// TestMTLSPluginCheckTakesTheFirstMatchByName checks that when the static
// configuration lists the plugin under more than one spelling, the check reads
// the same entry every time: the first by name.
func TestMTLSPluginCheckTakesTheFirstMatchByName(t *testing.T) {
	spellings := []string{"mtlswhitelist", "MTLSWhitelist", "mTLSWhitelist", "MtlsWhitelist", "mtlsWhiteList", "MTLSWHITELIST"}
	yaml := "experimental:\n  plugins:\n"
	for _, s := range spellings {
		yaml += fmt.Sprintf("    %s:\n      moduleName: github.com/x/mtlswhitelist\n      version: v-%s\n", s, s)
	}
	configPath := filepath.Join(t.TempDir(), "traefik.yml")
	if err := os.WriteFile(configPath, []byte(yaml), 0o600); err != nil {
		t.Fatalf("write static config: %v", err)
	}
	handler := NewMTLSHandler(testutil.NewTempDB(t).DB)
	handler.TraefikStaticConfigPath = configPath

	tests := []struct {
		name        string
		wantVersion string
	}{
		{name: "the first spelling by name gives the version", wantVersion: "v-" + slices.Min(spellings)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for read := range 20 {
				installed, version, _ := handler.isPluginInstalled("mtlswhitelist")
				if !installed || version != tt.wantVersion {
					t.Fatalf("read %d: isPluginInstalled() = %v, %q; want true, %q", read, installed, version, tt.wantVersion)
				}
			}
		})
	}
}
