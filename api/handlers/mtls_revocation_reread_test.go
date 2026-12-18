package handlers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/hhftechnology/middleware-manager/internal/testutil"
	"github.com/hhftechnology/middleware-manager/models"
	"github.com/hhftechnology/middleware-manager/services"
)

// swappingTraefik lists the serial, and the first time its middlewares are
// read it calls swap, as if its static configuration were replaced and it
// restarted while Middleware Manager was reading its API.
type swappingTraefik struct {
	mu      sync.Mutex
	serial  string
	started time.Time
	swap    func()
}

func (s *swappingTraefik) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.URL.Path == "/api/version" {
		_, _ = fmt.Fprintf(w, `{"Version":"3.6.12","startDate":%q}`, s.started.UTC().Format(time.RFC3339Nano))
		return
	}
	if s.swap != nil {
		s.swap()
		s.swap = nil
	}
	_, _ = fmt.Fprintf(w, `[{"name":"mtls-auth@http","status":"enabled","plugin":{"mtlswhitelist":{"revokedSerials":[%q]}}}]`, s.serial)
}

func TestAStaticConfigurationChangedDuringTheCheckIsNotTrusted(t *testing.T) {
	root := t.TempDir()
	handler, db := newMTLSHandlerIn(t, root)
	testutil.MustExec(t, db, `UPDATE mtls_config SET certs_base_path = ? WHERE id = 1`, root)
	wantStatus(t, call(t, handler.CreateCA, http.MethodPost, "/api/mtls/ca", `{"common_name":"Test CA","validity_days":2}`, nil), http.StatusCreated)
	client := wantStatus(t, call(t, handler.CreateClient, http.MethodPost, "/api/mtls/clients", `{"name":"laptop","p12_password":"secret-passphrase","validity_days":1}`, nil), http.StatusCreated)
	id, _ := client["id"].(string)
	serial, _ := client["serial"].(string)
	wantStatus(t, call(t, handler.RevokeClient, http.MethodPut, "/api/mtls/clients/"+id+"/revoke", "", params("id", id)), http.StatusOK)

	static := filepath.Join(root, "traefik.yml")
	write := func(module, version string) {
		t.Helper()
		if err := os.WriteFile(static, []byte("experimental:\n  plugins:\n    mtlswhitelist:\n      moduleName: "+module+"\n      version: "+version+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(services.RevocationPluginModule, "v0.5.0")
	handler.SetTraefikConfigPath(static)
	if info, err := os.Stat(static); err != nil {
		t.Fatal(err)
	} else if _, known := statusChangeTime(info); !known {
		t.Skip("this platform does not give a file's change time")
	}

	traefik := &swappingTraefik{serial: serial, started: time.Now().Add(time.Second)}
	server := httptest.NewServer(traefik)
	t.Cleanup(server.Close)
	handler.Client = server.Client()
	handler.Sources = fakeSources{
		active:  models.DataSourceConfig{Type: models.TraefikAPI, URL: server.URL},
		sources: map[string]models.DataSourceConfig{"traefik": {Type: models.TraefikAPI, URL: server.URL}},
	}
	status := func() map[string]interface{} {
		t.Helper()
		handler.forgetRevocationStatus()
		return wantStatus(t, call(t, handler.GetRevocationStatus, http.MethodGet, "/api/mtls/revocation", "", nil), http.StatusOK)
	}

	// The file is swapped for the original build while Traefik's API is read.
	traefik.swap = func() { write(services.OriginalMTLSPluginModule, "v0.4.0") }
	got := status()
	if got["state"] != services.RevocationPending || got["message"] != revocationConfigChangedMessage {
		t.Fatalf("status = %v, want it pending because the file changed", got)
	}

	// Without a change during the check, the same file is judged as usual.
	write(services.RevocationPluginModule, "v0.5.0")
	traefik.mu.Lock()
	traefik.started = time.Now().Add(time.Second)
	traefik.mu.Unlock()
	if got := status(); got["state"] != services.RevocationEnforced {
		t.Fatalf("status = %v, want enforced", got)
	}
}
