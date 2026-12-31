package handlers

import (
	"encoding/json"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/internal/testutil"
	"github.com/hhftechnology/middleware-manager/models"
)

// newMTLSHandlerIn returns a handler whose certificate files must stay inside
// root, and the database behind it.
func newMTLSHandlerIn(t *testing.T, root string) (*MTLSHandler, *database.DB) {
	t.Helper()
	db := testutil.NewTempDB(t)
	handler := NewMTLSHandler(db.DB)
	handler.CertGenerator.SetCertsRoot(root)
	return handler, db
}

func TestMTLSHandler_ProtectedResourceKeepsItsCA(t *testing.T) {
	root := t.TempDir()
	handler, db := newMTLSHandlerIn(t, root)
	testutil.MustExec(t, db, `UPDATE mtls_config SET certs_base_path = ? WHERE id = 1`, root)
	const create = `{"common_name":"Test CA","validity_days":30}`
	wantStatus(t, call(t, handler.CreateCA, http.MethodPost, "/api/mtls/ca", create, nil), http.StatusCreated)
	wantStatus(t, call(t, handler.EnableMTLS, http.MethodPut, "/api/mtls/enable", "", nil), http.StatusOK)
	testutil.MustExec(t, db, `INSERT INTO resources (id,host,service_id,org_id,site_id,mtls_enabled)
		VALUES ('private','private.test','service','org','site',1)`)

	wantError(t, call(t, handler.DeleteCA, http.MethodDelete, "/api/mtls/ca", "", nil), http.StatusConflict, "conflict")
	wantError(t, call(t, handler.CreateCA, http.MethodPost, "/api/mtls/ca", create, nil), http.StatusConflict, "conflict")

	// A router can return with its policy intact, even after an explicit global pause.
	testutil.MustExec(t, db, `UPDATE resources SET status = 'disabled'`)
	wantStatus(t, call(t, handler.DisableMTLS, http.MethodPut, "/api/mtls/disable", "", nil), http.StatusOK)
	wantError(t, call(t, handler.DeleteCA, http.MethodDelete, "/api/mtls/ca", "", nil), http.StatusConflict, "conflict")
	testutil.MustExec(t, db, `UPDATE resources SET mtls_enabled = 0`)
	wantStatus(t, call(t, handler.DeleteCA, http.MethodDelete, "/api/mtls/ca", "", nil), http.StatusOK)
	// An installation affected by an earlier deletion can still create its missing CA.
	testutil.MustExec(t, db, `UPDATE resources SET mtls_enabled = 1`)
	wantStatus(t, call(t, handler.CreateCA, http.MethodPost, "/api/mtls/ca", create, nil), http.StatusCreated)
}

func TestMTLSHandler_UpdateCertsBasePath(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()

	tests := []struct {
		name       string
		body       string
		wantStatus int
		wantCode   string
		wantStored string
	}{
		{name: "a path inside the root", body: `{"certs_base_path":"` + filepath.Join(root, "certs") + `"}`, wantStatus: http.StatusOK, wantStored: filepath.Join(root, "certs")},
		{name: "a relative path lands inside the root", body: `{"certs_base_path":"certs"}`, wantStatus: http.StatusOK, wantStored: filepath.Join(root, "certs")},
		{name: "a path elsewhere", body: `{"certs_base_path":"` + outside + `"}`, wantStatus: http.StatusBadRequest, wantCode: "invalid_request"},
		{name: "a path that climbs out", body: `{"certs_base_path":"../../etc"}`, wantStatus: http.StatusBadRequest, wantCode: "invalid_request"},
		{name: "no path", body: `{}`, wantStatus: http.StatusBadRequest, wantCode: "invalid_request"},
		{name: "a body that is not json", body: `{`, wantStatus: http.StatusBadRequest, wantCode: "invalid_request"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler, _ := newMTLSHandlerIn(t, root)
			rec := call(t, handler.UpdateCertsBasePath, http.MethodPut, "/api/mtls/config/path", tt.body, nil)

			if tt.wantCode != "" {
				wantError(t, rec, tt.wantStatus, tt.wantCode)
				if strings.Contains(rec.Body.String(), outside) {
					t.Errorf("the refused path was echoed back: %s", rec.Body.String())
				}
				return
			}
			body := wantStatus(t, rec, tt.wantStatus)
			if body["certs_base_path"] != tt.wantStored {
				t.Errorf("certs_base_path = %v, want %q", body["certs_base_path"], tt.wantStored)
			}
			config, err := handler.CertGenerator.GetConfig()
			if err != nil {
				t.Fatalf("GetConfig() error = %v", err)
			}
			if config.CertsBasePath != tt.wantStored {
				t.Errorf("stored %q, want %q", config.CertsBasePath, tt.wantStored)
			}
		})
	}
}

func TestMTLSHandler_CreateCAWithAStoredPathOutsideTheRoot(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	handler, db := newMTLSHandlerIn(t, root)
	// A path saved before the guard existed is still refused at the write.
	testutil.MustExec(t, db, `UPDATE mtls_config SET certs_base_path = ? WHERE id = 1`, outside)

	rec := call(t, handler.CreateCA, http.MethodPost, "/api/mtls/ca", `{"common_name":"Test CA","validity_days":1}`, nil)

	wantError(t, rec, http.StatusBadRequest, "invalid_request")
	entries, err := os.ReadDir(outside)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("something was written outside the root: %v", entries)
	}
}

// TestMTLSHandler_ClientLifecycle runs one CA through creating a client,
// downloading its bundle and deleting the CA, because generating a CA key is
// the slow part and each step needs the one before it.
func TestMTLSHandler_ClientLifecycle(t *testing.T) {
	root := t.TempDir()
	handler, db := newMTLSHandlerIn(t, root)
	testutil.MustExec(t, db, `UPDATE mtls_config SET certs_base_path = ? WHERE id = 1`, root)

	rec := call(t, handler.CreateCA, http.MethodPost, "/api/mtls/ca", `{"common_name":"Test CA","validity_days":1}`, nil)
	created := wantStatus(t, rec, http.StatusCreated)
	if cert, _ := created["ca_cert"].(string); cert != "" {
		t.Error("the CA certificate was returned in the response")
	}
	if _, err := os.Stat(filepath.Join(root, "ca", "ca.crt")); err != nil {
		t.Fatalf("the CA certificate was not written inside the root: %v", err)
	}

	// A name with a quote and a semicolon is what would rewrite an unquoted
	// Content-Disposition header. Such a name is refused when the client is
	// made, so it never reaches the header.
	unsafe, err := json.Marshal(map[string]interface{}{"name": `laptop"; filename=evil.sh`, "p12_password": "secret-passphrase", "validity_days": 1})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	wantError(t, call(t, handler.CreateClient, http.MethodPost, "/api/mtls/clients", string(unsafe), nil), http.StatusBadRequest, "invalid_request")

	name := "laptop.home@example_1"
	request, err := json.Marshal(map[string]interface{}{"name": name, "p12_password": "secret-passphrase", "validity_days": 1})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	rec = call(t, handler.CreateClient, http.MethodPost, "/api/mtls/clients", string(request), nil)
	client := wantStatus(t, rec, http.StatusCreated)
	id, _ := client["id"].(string)
	if id == "" {
		t.Fatalf("the created client has no id: %v", client)
	}

	t.Run("the bundle downloads under the client's own name", func(t *testing.T) {
		rec := call(t, handler.DownloadClientP12, http.MethodGet, "/api/mtls/clients/"+id+"/p12", "", params("id", id))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Content-Type"); got != "application/x-pkcs12" {
			t.Errorf("Content-Type = %q", got)
		}
		header := rec.Header().Get("Content-Disposition")
		disposition, fields, err := mime.ParseMediaType(header)
		if err != nil {
			t.Fatalf("Content-Disposition %q does not parse: %v", header, err)
		}
		if disposition != "attachment" || fields["filename"] != name+".p12" {
			t.Errorf("Content-Disposition %q reads as %q %v, want attachment with filename %q", header, disposition, fields, name+".p12")
		}
		if rec.Body.Len() == 0 {
			t.Error("the bundle is empty")
		}
	})

	t.Run("the bundle downloads only once", func(t *testing.T) {
		again := call(t, handler.DownloadClientP12, http.MethodGet, "/api/mtls/clients/"+id+"/p12", "", params("id", id))
		wantError(t, again, http.StatusConflict, "conflict")
		if strings.Contains(again.Header().Get("Content-Type"), "pkcs12") {
			t.Error("a downloaded bundle was offered a second time")
		}
		if !strings.Contains(again.Body.String(), "only once") {
			t.Errorf("the refusal does not say why: %s", again.Body.String())
		}
		detail := wantStatus(t, call(t, handler.GetClient, http.MethodGet, "/api/mtls/clients/"+id, "", params("id", id)), http.StatusOK)
		if detail["downloaded"] != true {
			t.Errorf("client after the download = %v, want downloaded", detail)
		}
	})

	t.Run("an unknown client has no bundle", func(t *testing.T) {
		rec := call(t, handler.DownloadClientP12, http.MethodGet, "/api/mtls/clients/missing/p12", "", params("id", "missing"))
		wantError(t, rec, http.StatusNotFound, "not_found")
	})

	t.Run("an id with a path in it is refused", func(t *testing.T) {
		rec := call(t, handler.DownloadClientP12, http.MethodGet, "/api/mtls/clients/x/p12", "", params("id", "../ca"))
		wantError(t, rec, http.StatusBadRequest, "invalid_request")
	})

	t.Run("the client is listed and read back", func(t *testing.T) {
		rec := call(t, handler.GetClients, http.MethodGet, "/api/mtls/clients", "", nil)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), id) {
			t.Fatalf("clients = %d %s, want the new client", rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "BEGIN CERTIFICATE") {
			t.Errorf("the list carries a client certificate: %s", rec.Body.String())
		}
		detail := call(t, handler.GetClient, http.MethodGet, "/api/mtls/clients/"+id, "", params("id", id))
		got := wantStatus(t, detail, http.StatusOK)
		if got["id"] != id || got["name"] != name {
			t.Errorf("client = %v, want id %s named %q", got, id, name)
		}
		if _, has := got["cert"]; has || strings.Contains(detail.Body.String(), "BEGIN") {
			t.Errorf("the detail carries certificate material: %s", detail.Body.String())
		}
	})

	t.Run("an id with a path in it is refused by every client endpoint", func(t *testing.T) {
		for _, endpoint := range []http.HandlerFunc{handler.GetClient, handler.RevokeClient, handler.DeleteClient} {
			wantError(t, call(t, endpoint, http.MethodGet, "/api/mtls/clients/x", "", params("id", "../ca")), http.StatusBadRequest, "invalid_request")
		}
	})

	t.Run("mtls turns on once there is a certificate authority", func(t *testing.T) {
		got := wantStatus(t, call(t, handler.EnableMTLS, http.MethodPut, "/api/mtls/enable", "", nil), http.StatusOK)
		if got["enabled"] != true {
			t.Errorf("enable = %v", got)
		}
	})

	t.Run("a client is revoked and then deleted", func(t *testing.T) {
		got := wantStatus(t, call(t, handler.RevokeClient, http.MethodPost, "/api/mtls/clients/"+id+"/revoke", "", params("id", id)), http.StatusOK)
		if got["id"] != id || got["enforced"] != false || got["message"] != RevokedNotEnforced {
			t.Errorf("revoke = %v, want the answer that says Traefik still accepts it", got)
		}
		if n := countRows(t, db, "SELECT COUNT(*) FROM mtls_clients WHERE id = ? AND revoked = 1", id); n != 1 {
			t.Errorf("revoked clients with id %s = %d, want 1", id, n)
		}
		download := call(t, handler.DownloadClientP12, http.MethodGet, "/api/mtls/clients/"+id+"/p12", "", params("id", id))
		wantError(t, download, http.StatusConflict, "conflict")
		if strings.Contains(download.Header().Get("Content-Type"), "pkcs12") {
			t.Error("a revoked certificate was still offered for download")
		}
		got = wantStatus(t, call(t, handler.DeleteClient, http.MethodDelete, "/api/mtls/clients/"+id, "", params("id", id)), http.StatusOK)
		if got["id"] != id {
			t.Errorf("delete = %v", got)
		}
		if n := countRows(t, db, "SELECT COUNT(*) FROM mtls_clients WHERE id = ?", id); n != 0 {
			t.Errorf("clients with id %s after the delete = %d, want 0", id, n)
		}
	})

	t.Run("deleting the CA takes its clients with it", func(t *testing.T) {
		rec := call(t, handler.DeleteCA, http.MethodDelete, "/api/mtls/ca", "", nil)
		wantStatus(t, rec, http.StatusOK)
		if n := countRows(t, db, "SELECT COUNT(*) FROM mtls_clients"); n != 0 {
			t.Errorf("%d clients remain after the CA was deleted", n)
		}
		config, err := handler.CertGenerator.GetConfig()
		if err != nil {
			t.Fatalf("GetConfig() error = %v", err)
		}
		if config.HasCA {
			t.Error("the CA is still reported after it was deleted")
		}
	})
}

// TestMTLSHandler_DeleteCAThatLeavesFiles checks that a delete whose files
// could not all be removed still succeeds and says which folders to clear.
func TestMTLSHandler_DeleteCAThatLeavesFiles(t *testing.T) {
	root := t.TempDir()
	handler, db := newMTLSHandlerIn(t, root)
	testutil.MustExec(t, db, `UPDATE mtls_config SET certs_base_path = ? WHERE id = 1`, root)
	wantStatus(t, call(t, handler.CreateCA, http.MethodPost, "/api/mtls/ca", `{"common_name":"Test CA","validity_days":1}`, nil), http.StatusCreated)
	// The root changed after the CA was made, so its folder may not be
	// touched any more.
	handler.CertGenerator.SetCertsRoot(filepath.Join(root, "elsewhere"))

	got := wantStatus(t, call(t, handler.DeleteCA, http.MethodDelete, "/api/mtls/ca", "", nil), http.StatusOK)
	warning, _ := got["warning"].(string)
	if !strings.Contains(warning, root) {
		t.Errorf("warning = %q, want it to name %s", warning, root)
	}
	if folders, _ := got["folders_left"].([]interface{}); len(folders) != 1 || folders[0] != root {
		t.Errorf("folders_left = %v, want [%s]", got["folders_left"], root)
	}
	config, err := handler.CertGenerator.GetConfig()
	if err != nil || config.HasCA {
		t.Errorf("the CA is still stored: %v %v", config, err)
	}
}

func TestMTLSHandler_CleanupCAFiles(t *testing.T) {
	root := t.TempDir()
	handler, db := newMTLSHandlerIn(t, root)
	testutil.MustExec(t, db, `UPDATE mtls_config SET certs_base_path = ? WHERE id = 1`, root)
	wantStatus(t, call(t, handler.CreateCA, http.MethodPost, "/api/mtls/ca", `{"common_name":"Test CA","validity_days":1}`, nil), http.StatusCreated)
	// A ca folder that is a file cannot be read, so the delete leaves the
	// folder listed for a cleanup.
	caDir := filepath.Join(root, "ca")
	if err := os.RemoveAll(caDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(caDir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := wantStatus(t, call(t, handler.DeleteCA, http.MethodDelete, "/api/mtls/ca", "", nil), http.StatusOK)
	if warning, _ := got["warning"].(string); !strings.Contains(warning, "Remove leftover files") {
		t.Errorf("warning = %q, want it to point to the cleanup", warning)
	}
	got = wantStatus(t, call(t, handler.CleanupCAFiles, http.MethodPost, "/api/mtls/ca/cleanup", "", nil), http.StatusOK)
	if folders, _ := got["folders_left"].([]interface{}); len(folders) != 1 || folders[0] != root {
		t.Errorf("folders_left = %v, want [%s]", got["folders_left"], root)
	}
	if err := os.Remove(caDir); err != nil {
		t.Fatal(err)
	}
	got = wantStatus(t, call(t, handler.CleanupCAFiles, http.MethodPost, "/api/mtls/ca/cleanup", "", nil), http.StatusOK)
	if _, ok := got["warning"]; ok {
		t.Errorf("cleanup answer = %v, want no warning", got)
	}
	config, err := handler.CertGenerator.GetConfig()
	if err != nil || len(config.CAFilesLeft) != 0 {
		t.Errorf("folders left after the cleanup = %v, %v", config, err)
	}

	testutil.MustExec(t, db, `ALTER TABLE mtls_config RENAME COLUMN ca_files_left TO gone`)
	wantStatus(t, call(t, handler.CleanupCAFiles, http.MethodPost, "/api/mtls/ca/cleanup", "", nil), http.StatusInternalServerError)
}

func TestCleanupBookkeepingWarningDoesNotImplyFilesRemain(t *testing.T) {
	root := t.TempDir()
	handler, db := newMTLSHandlerIn(t, root)
	testutil.MustExec(t, db, `CREATE TRIGGER refuse_cleanup BEFORE UPDATE OF ca_files_left ON mtls_config BEGIN SELECT RAISE(FAIL, 'refused'); END`)
	got := wantStatus(t, call(t, handler.CleanupCAFiles, http.MethodPost, "/api/mtls/ca/cleanup", "", nil), http.StatusOK)
	warning, _ := got["warning"].(string)
	if !strings.Contains(warning, "Retry Remove leftover files") || strings.Contains(warning, "was deleted") || strings.Contains(warning, "from the ca folder") {
		t.Errorf("warning = %q, want only a retry to reconcile the record", warning)
	}
	if _, exists := got["folders_left"]; exists {
		t.Errorf("cleanup answer = %v, want no folders requiring cleanup", got)
	}
}

func TestMTLSHandler_CheckPlugin(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		return path
	}

	tests := []struct {
		name          string
		configPath    string
		wantInstalled bool
		wantVersion   string
	}{
		{
			name:          "the plugin is declared",
			configPath:    write("installed.yml", "experimental:\n  plugins:\n    MTLSWhitelist:\n      moduleName: example.com/mtlswhitelist\n      version: v0.0.4\n"),
			wantInstalled: true,
			wantVersion:   "v0.0.4",
		},
		{name: "another plugin only", configPath: write("other.yml", "experimental:\n  plugins:\n    other:\n      version: v1.0.0\n")},
		{name: "no experimental section", configPath: write("plain.yml", "entryPoints: {}\n")},
		{name: "a file that is not yaml", configPath: write("broken.yml", "experimental: [\n")},
		{name: "a file that does not exist", configPath: filepath.Join(dir, "missing.yml")},
		{name: "no path configured", configPath: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler, _ := newMTLSHandlerIn(t, dir)
			handler.SetTraefikConfigPath(tt.configPath)

			body := wantStatus(t, call(t, handler.CheckPlugin, http.MethodGet, "/api/mtls/plugin", "", nil), http.StatusOK)
			if body["installed"] != tt.wantInstalled || body["version"] != tt.wantVersion || body["plugin_name"] != "mtlswhitelist" {
				t.Errorf("got %v, want installed %v version %q", body, tt.wantInstalled, tt.wantVersion)
			}
		})
	}
}

func TestMTLSHandler_GetMiddlewareConfig(t *testing.T) {
	handler, db := newMTLSHandlerIn(t, t.TempDir())
	rec := call(t, handler.UpdateMiddlewareConfig, http.MethodPut, "/api/mtls/middleware", `{"rules":"[]","reject_message":"Denied","refresh_interval":60}`, nil)
	wantStatus(t, rec, http.StatusOK)

	rec = call(t, handler.GetMiddlewareConfig, http.MethodGet, "/api/mtls/middleware", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var stored models.MTLSMiddlewareConfig
	if err := json.Unmarshal(rec.Body.Bytes(), &stored); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if stored.RejectMessage != "Denied" || stored.RefreshInterval != 60 {
		t.Errorf("read back %+v, want the reject message and interval just saved", stored)
	}

	if err := db.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	rec = call(t, handler.GetMiddlewareConfig, http.MethodGet, "/api/mtls/middleware", "", nil)
	wantError(t, rec, http.StatusInternalServerError, "internal_error")
}
