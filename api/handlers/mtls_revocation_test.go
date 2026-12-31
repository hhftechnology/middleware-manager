package handlers

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/internal/testutil"
	"github.com/hhftechnology/middleware-manager/services"
)

// TestMTLSHandler_RevocationAndRollover walks the endpoints this release
// adds: the CRL, a revocation Traefik enforces, a rollover and the end of
// its overlap, and the answers when the CA key cannot be opened.
func TestMTLSHandler_RevocationAndRollover(t *testing.T) {
	root := t.TempDir()
	handler, db := newMTLSHandlerIn(t, root)
	testutil.MustExec(t, db, `UPDATE mtls_config SET certs_base_path = ? WHERE id = 1`, root)

	// Before there is a CA there is no CRL, and nothing to roll over.
	wantError(t, call(t, handler.GetCRL, http.MethodGet, "/api/mtls/crl", "", nil), http.StatusNotFound, "not_found")
	wantError(t, call(t, handler.RolloverCA, http.MethodPost, "/api/mtls/ca/rollover", `{"common_name":"Next"}`, nil), http.StatusBadRequest, "invalid_request")

	wantStatus(t, call(t, handler.CreateCA, http.MethodPost, "/api/mtls/ca", `{"common_name":"Test CA","validity_days":2}`, nil), http.StatusCreated)
	client := wantStatus(t, call(t, handler.CreateClient, http.MethodPost, "/api/mtls/clients", `{"name":"laptop","p12_password":"secret-passphrase","validity_days":1}`, nil), http.StatusCreated)
	id, _ := client["id"].(string)

	// Traefik's static configuration names HHF Technology's build.
	static := filepath.Join(root, "traefik.yml")
	if err := os.WriteFile(static, []byte("experimental:\n  plugins:\n    mtlswhitelist:\n      moduleName: "+services.RevocationPluginModule+"\n      version: v0.5.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	handler.SetTraefikConfigPath(static)

	plugin := wantStatus(t, call(t, handler.CheckPlugin, http.MethodGet, "/api/mtls/plugin/check", "", nil), http.StatusOK)
	if plugin["supports_revocation"] != true || plugin["module"] != services.RevocationPluginModule {
		t.Errorf("plugin check = %v, want HHF Technology's module reported as enforcing", plugin)
	}

	revoked := wantStatus(t, call(t, handler.RevokeClient, http.MethodPut, "/api/mtls/clients/"+id+"/revoke", "", params("id", id)), http.StatusOK)
	if revoked["supported"] != true || !strings.HasPrefix(revoked["message"].(string), RevokedUnconfirmed) {
		t.Errorf("revoke = %v, want support without confirmation from Traefik", revoked)
	}
	// No Traefik answered, so nothing confirms the revocation is loaded.
	if revoked["enforced"] != false || revoked["state"] == services.RevocationEnforced {
		t.Errorf("revoke = %v, want it not reported as enforced before Traefik confirms it", revoked)
	}

	rec := call(t, handler.GetCRL, http.MethodGet, "/api/mtls/crl", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "BEGIN X509 CRL") {
		t.Fatalf("GetCRL = %d %q, want a PEM CRL", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Disposition"); !strings.Contains(got, "crl.pem") {
		t.Errorf("Content-Disposition = %q", got)
	}

	wantError(t, call(t, handler.RolloverCA, http.MethodPost, "/api/mtls/ca/rollover", `{`, nil), http.StatusBadRequest, "invalid_request")
	wantError(t, call(t, handler.RolloverCA, http.MethodPost, "/api/mtls/ca/rollover", `{"common_name":"  "}`, nil), http.StatusBadRequest, "invalid_request")
	wantError(t, call(t, handler.RolloverCA, http.MethodPost, "/api/mtls/ca/rollover", `{"common_name":"Next","overlap_days":5000}`, nil), http.StatusBadRequest, "invalid_request")

	// A generator without the passphrase cannot open a sealed key.
	locked := NewMTLSHandler(db.DB)
	locked.CertGenerator.SetCertsRoot(root)
	handler.CertGenerator.SetKeyPassphrase([]byte("correct horse"))
	if n, err := handler.CertGenerator.SealStoredKeys(); err != nil || n == 0 {
		t.Fatalf("SealStoredKeys() = %d, %v", n, err)
	}
	wantError(t, call(t, locked.RolloverCA, http.MethodPost, "/api/mtls/ca/rollover", `{"common_name":"Next"}`, nil), http.StatusConflict, "conflict")
	wantError(t, call(t, locked.CreateClient, http.MethodPost, "/api/mtls/clients", `{"name":"phone","p12_password":"secret-passphrase","validity_days":1}`, nil), http.StatusConflict, "conflict")

	config := wantStatus(t, call(t, handler.RolloverCA, http.MethodPost, "/api/mtls/ca/rollover", `{"common_name":"Next","validity_days":2,"overlap_days":3}`, nil), http.StatusOK)
	if config["previous_ca_until"] == nil || config["ca_cert"] != nil {
		t.Errorf("rollover = %v, want the overlap reported and no certificate", config)
	}
	wantError(t, call(t, handler.RolloverCA, http.MethodPost, "/api/mtls/ca/rollover", `{"common_name":"Again"}`, nil), http.StatusConflict, "conflict")

	fingerprint, _ := config["previous_ca_fingerprint"].(string)
	if fingerprint == "" {
		t.Fatalf("rollover = %v, want the replaced CA's fingerprint", config)
	}
	end := `{"previous_ca_fingerprint":"` + fingerprint + `"}`

	// The request must say which CA it means.
	wantError(t, call(t, handler.EndCAOverlap, http.MethodPost, "/api/mtls/ca/end-overlap", "", nil), http.StatusBadRequest, "invalid_request")
	wantError(t, call(t, handler.EndCAOverlap, http.MethodPost, "/api/mtls/ca/end-overlap", `{}`, nil), http.StatusBadRequest, "invalid_request")
	// A confirmation shown for another CA changes nothing.
	wantError(t, call(t, handler.EndCAOverlap, http.MethodPost, "/api/mtls/ca/end-overlap", `{"previous_ca_fingerprint":"00"}`, nil), http.StatusConflict, "conflict")

	// Another change to the CAs got there first: nothing is changed.
	testutil.MustExec(t, db, `CREATE TRIGGER skip_end BEFORE UPDATE ON mtls_config WHEN NEW.previous_ca_cert = '' BEGIN SELECT RAISE(IGNORE); END`)
	wantError(t, call(t, handler.EndCAOverlap, http.MethodPost, "/api/mtls/ca/end-overlap", end, nil), http.StatusConflict, "conflict")
	testutil.MustExec(t, db, `DROP TRIGGER skip_end`)

	wantStatus(t, call(t, handler.EndCAOverlap, http.MethodPost, "/api/mtls/ca/end-overlap", end, nil), http.StatusOK)
	after, err := handler.CertGenerator.GetConfig()
	if err != nil {
		t.Fatal(err)
	}
	if after.PreviousCAUntil != nil {
		t.Errorf("the overlap is still reported after it was ended: %+v", after)
	}
}
