package handlers

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/hhftechnology/middleware-manager/internal/testutil"
	"github.com/hhftechnology/middleware-manager/services"
)

// TestMTLSHandler_PluginCheckNamesOneBuild covers the plugin check against
// the one build Middleware Manager supports: no plugin, the original build,
// an older HHF release and the supported one.
func TestMTLSHandler_PluginCheckNamesOneBuild(t *testing.T) {
	root := t.TempDir()
	handler, _ := newMTLSHandlerIn(t, root)
	static := filepath.Join(root, "traefik.yml")
	handler.SetTraefikConfigPath(static)

	for _, tc := range []struct {
		name, config, status string
	}{
		{"no plugin", "experimental: {}\n", services.MTLSPluginMissing},
		{"the original build", "experimental:\n  plugins:\n    mtlswhitelist:\n      moduleName: github.com/smerschjohann/mtlswhitelist\n      version: v0.4.2\n", services.MTLSPluginOtherBuild},
		{"an older HHF release", "experimental:\n  plugins:\n    mtlswhitelist:\n      moduleName: " + services.RevocationPluginModule + "\n      version: v0.4.9\n", services.MTLSPluginOutdated},
		{"a branch", "experimental:\n  plugins:\n    mtlswhitelist:\n      moduleName: " + services.RevocationPluginModule + "\n      version: main\n", services.MTLSPluginOutdated},
		{"the supported release", "experimental:\n  plugins:\n    mtlswhitelist:\n      moduleName: " + services.RevocationPluginModule + "\n      version: v0.5.0\n", services.MTLSPluginReady},
		{"a later release", "experimental:\n  plugins:\n    mtlswhitelist:\n      moduleName: " + services.RevocationPluginModule + "\n      version: v1.0.0\n", services.MTLSPluginReady},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(static, []byte(tc.config), 0o600); err != nil {
				t.Fatal(err)
			}
			got := wantStatus(t, call(t, handler.CheckPlugin, http.MethodGet, "/api/mtls/plugin/check", "", nil), http.StatusOK)
			if got["status"] != tc.status || got["supports_revocation"] != (tc.status == services.MTLSPluginReady) {
				t.Errorf("plugin check = %v, want status %s", got, tc.status)
			}
			if got["revocation_module"] != services.RevocationPluginModule || got["required_version"] != services.RevocationPluginVersion {
				t.Errorf("plugin check recommends %v %v", got["revocation_module"], got["required_version"])
			}
		})
	}
}

// TestMTLSHandler_AuditHardening covers the answers the audit asked for: no
// cached copy of a bundle or a CRL, no CA made while its key would be stored
// plain, and an overlap not reported as ended while Traefik still trusts it.
func TestMTLSHandler_AuditHardening(t *testing.T) {
	root := t.TempDir()
	handler, db := newMTLSHandlerIn(t, root)
	testutil.MustExec(t, db, `UPDATE mtls_config SET certs_base_path = ? WHERE id = 1`, root)

	required := NewMTLSHandler(db.DB)
	required.CertGenerator.SetCertsRoot(root)
	required.CertGenerator.RequireKeyPassphrase()
	wantError(t, call(t, required.CreateCA, http.MethodPost, "/api/mtls/ca", `{"common_name":"Test CA","validity_days":2}`, nil), http.StatusConflict, "conflict")

	wantStatus(t, call(t, handler.CreateCA, http.MethodPost, "/api/mtls/ca", `{"common_name":"Test CA","validity_days":2}`, nil), http.StatusCreated)
	wantError(t, call(t, required.RolloverCA, http.MethodPost, "/api/mtls/ca/rollover", `{"common_name":"Next"}`, nil), http.StatusConflict, "conflict")

	client := wantStatus(t, call(t, handler.CreateClient, http.MethodPost, "/api/mtls/clients", `{"name":"laptop","p12_password":"secret-passphrase","validity_days":1}`, nil), http.StatusCreated)
	id, _ := client["id"].(string)
	download := call(t, handler.DownloadClientP12, http.MethodGet, "/api/mtls/clients/"+id+"/p12", "", params("id", id))
	if download.Code != http.StatusOK || download.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("download = %d, Cache-Control %q; want no-store", download.Code, download.Header().Get("Cache-Control"))
	}
	crl := call(t, handler.GetCRL, http.MethodGet, "/api/mtls/crl", "", nil)
	if crl.Code != http.StatusOK || crl.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("CRL = %d, Cache-Control %q; want no-store", crl.Code, crl.Header().Get("Cache-Control"))
	}

	rolled := wantStatus(t, call(t, handler.RolloverCA, http.MethodPost, "/api/mtls/ca/rollover", `{"common_name":"Next","validity_days":2,"overlap_days":3}`, nil), http.StatusOK)
	end := `{"previous_ca_fingerprint":"` + rolled["previous_ca_fingerprint"].(string) + `"}`
	// The ca folder becomes a file, so the bundle cannot be written.
	if err := os.RemoveAll(filepath.Join(root, "ca")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "ca"), []byte("not a folder"), 0o600); err != nil {
		t.Fatal(err)
	}
	wantError(t, call(t, handler.EndCAOverlap, http.MethodPost, "/api/mtls/ca/end-overlap", end, nil), http.StatusInternalServerError, "internal_error")
	config, err := handler.CertGenerator.GetConfig()
	if err != nil {
		t.Fatal(err)
	}
	if config.PreviousCAUntil == nil {
		t.Error("the overlap was ended though its bundle could not be written")
	}
}
