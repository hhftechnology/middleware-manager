package handlers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hhftechnology/middleware-manager/internal/testutil"
	"github.com/hhftechnology/middleware-manager/models"
	"github.com/hhftechnology/middleware-manager/services"
)

// fakeSources is a configuration with fixed data sources.
type fakeSources struct {
	active  models.DataSourceConfig
	sources map[string]models.DataSourceConfig
}

func (f fakeSources) GetActiveDataSourceConfig() (models.DataSourceConfig, error) {
	return f.active, nil
}

func (f fakeSources) GetDataSources() map[string]models.DataSourceConfig { return f.sources }

// fakeTraefik serves /api/http/middlewares with whatever body is set.
type fakeTraefik struct {
	mu      sync.Mutex
	status  int
	body    string
	started time.Time
}

func (f *fakeTraefik) set(status int, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status, f.body = status, body
}

func (f *fakeTraefik) startAt(started time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.started = started
}

func (f *fakeTraefik) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.URL.Path == "/api/version" {
		// Traefik started when first asked unless the test says when, so it
		// has loaded whatever its static configuration names, and it gives
		// the same start each time until the test restarts it.
		if f.started.IsZero() {
			f.started = time.Now()
		}
		_, _ = fmt.Fprintf(w, `{"Version":"3.6.12","startDate":%q}`, f.started.UTC().Format(time.RFC3339Nano))
		return
	}
	if r.URL.Path != "/api/http/middlewares" {
		http.NotFound(w, r)
		return
	}
	w.WriteHeader(f.status)
	_, _ = w.Write([]byte(f.body))
}

// TestMTLSHandler_RevocationReadBackFromTraefik follows one revocation from
// the database to Traefik: it is shown as enforced only once every
// mtlswhitelist middleware Traefik runs is working and lists the serial.
func TestMTLSHandler_RevocationReadBackFromTraefik(t *testing.T) {
	root := t.TempDir()
	handler, db := newMTLSHandlerIn(t, root)
	testutil.MustExec(t, db, `UPDATE mtls_config SET certs_base_path = ? WHERE id = 1`, root)
	wantStatus(t, call(t, handler.CreateCA, http.MethodPost, "/api/mtls/ca", `{"common_name":"Test CA","validity_days":2}`, nil), http.StatusCreated)
	client := wantStatus(t, call(t, handler.CreateClient, http.MethodPost, "/api/mtls/clients", `{"name":"laptop","p12_password":"secret-passphrase","validity_days":1}`, nil), http.StatusCreated)
	id, _ := client["id"].(string)
	serial, _ := client["serial"].(string)
	if id == "" || serial == "" {
		t.Fatalf("client = %v, want an id and a serial", client)
	}

	status := func() map[string]interface{} {
		t.Helper()
		// Each step changes what Traefik answers, so the answer is worked out
		// afresh rather than reused for a few seconds.
		handler.forgetRevocationStatus()
		return wantStatus(t, call(t, handler.GetRevocationStatus, http.MethodGet, "/api/mtls/revocation", "", nil), http.StatusOK)
	}
	wantState := func(got map[string]interface{}, state, message string) {
		t.Helper()
		if got["state"] != state {
			t.Fatalf("state = %v, want %s (%v)", got["state"], state, got)
		}
		if message != "" && !strings.HasPrefix(got["message"].(string), message) {
			t.Fatalf("message = %q, want it to start %q", got["message"], message)
		}
	}

	wantState(status(), RevocationNone, revocationNoneMessage)

	// Traefik loads no HHF build: the mark stays in Middleware Manager.
	revoked := wantStatus(t, call(t, handler.RevokeClient, http.MethodPut, "/api/mtls/clients/"+id+"/revoke", "", params("id", id)), http.StatusOK)
	if revoked["enforced"] != false || revoked["state"] != services.RevocationRecorded {
		t.Fatalf("revoke = %v, want it recorded only", revoked)
	}
	wantState(status(), services.RevocationRecorded, revocationRecordedMessage)

	static := filepath.Join(root, "traefik.yml")
	if err := os.WriteFile(static, []byte("experimental:\n  plugins:\n    mtlswhitelist:\n      moduleName: "+services.RevocationPluginModule+"\n      version: v0.5.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	handler.SetTraefikConfigPath(static)

	// With no way to reach Traefik's API the state is not known.
	wantState(status(), services.RevocationUnchecked, revocationUncheckedMessage)
	handler.Sources = fakeSources{active: models.DataSourceConfig{Type: models.PangolinAPI, URL: "http://pangolin"}}
	wantState(status(), services.RevocationUnchecked, revocationUncheckedMessage)

	traefik := &fakeTraefik{status: http.StatusInternalServerError}
	server := httptest.NewServer(traefik)
	t.Cleanup(server.Close)
	handler.Client = server.Client()
	handler.Sources = fakeSources{
		active:  models.DataSourceConfig{Type: models.PangolinAPI, URL: "http://pangolin"},
		sources: map[string]models.DataSourceConfig{"traefik": {Type: models.TraefikAPI, URL: server.URL}},
	}
	wantState(status(), services.RevocationUnchecked, revocationUncheckedMessage)

	traefik.set(http.StatusOK, `[]`)
	got := status()
	// Where the platform does not give a file's change time, the build
	// Traefik loaded cannot be told, and revocation is never counted as
	// enforced: the rest of this test is for platforms that give it.
	if info, err := os.Stat(static); err != nil {
		t.Fatal(err)
	} else if _, known := statusChangeTime(info); !known {
		wantState(got, services.RevocationPending, revocationUnknownBuildMessage)
		return
	}
	wantState(got, services.RevocationPending, revocationNoMiddleware)
	if pending, _ := got["pending"].([]interface{}); len(pending) != 1 || pending[0] != id {
		t.Errorf("pending = %v, want the revoked client", got["pending"])
	}

	traefik.set(http.StatusOK, `[{"name":"mtls-auth@http","status":"enabled","plugin":{"mtlswhitelist":{"caFiles":["/certs/ca.crt"]}}}]`)
	wantState(status(), services.RevocationPending, revocationPendingMessage)

	traefik.set(http.StatusOK, `[{"name":"mtls-auth@http","status":"disabled","plugin":{"mtlswhitelist":{"revokedSerials":["`+serial+`"]}}}]`)
	got = status()
	wantState(got, services.RevocationPending, revocationFailingMessage)
	if !strings.Contains(got["message"].(string), "mtls-auth@http") {
		t.Errorf("message = %q, want it to name the failing middleware", got["message"])
	}

	traefik.set(http.StatusOK, `[
		{"name":"auth@file","status":"enabled","basicAuth":{}},
		{"name":"mtls-auth@http","status":"enabled","plugin":{"mtlswhitelist":{"revokedSerials":["`+serial+`"]}}},
		{"name":"5-vault-mtls@http","status":"enabled","plugin":{"mtlswhitelist":{"revokedSerials":["1","`+serial+`"]}}}
	]`)
	got = status()
	wantState(got, services.RevocationEnforced, revocationEnforcedMessage)
	if pending, _ := got["pending"].([]interface{}); len(pending) != 0 || got["middlewares"] != float64(2) {
		t.Errorf("status = %v, want two middlewares and nothing pending", got)
	}

	// A Traefik that started before its static configuration changed may
	// still run the build named before, which echoes the serials and
	// refuses none, so the revocation waits for a restart.
	traefik.startAt(time.Now().Add(-time.Hour))
	got = status()
	wantState(got, services.RevocationPending, revocationRestartMessage)
	if pending, _ := got["pending"].([]interface{}); len(pending) != 1 || pending[0] != id {
		t.Errorf("pending = %v, want the revoked client", got["pending"])
	}
	traefik.startAt(time.Time{})
	wantState(status(), services.RevocationEnforced, revocationEnforcedMessage)

	// A file copied in with an old date, as cp -p or rsync -a leave it, still
	// changed when it was copied: the kernel's change time counts, which no
	// copy can set back.
	copied := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(static, copied, copied); err != nil {
		t.Fatal(err)
	}
	traefik.startAt(time.Now().Add(-time.Hour))
	wantState(status(), services.RevocationPending, revocationRestartMessage)
	traefik.startAt(time.Time{})
	wantState(status(), services.RevocationEnforced, revocationEnforcedMessage)

	// A second Traefik counts too: until it lists the serial, the revocation
	// is pending, and once both do the answer names both.
	edge := &fakeTraefik{status: http.StatusOK, body: `[{"name":"mtls-auth@http","status":"enabled","plugin":{"mtlswhitelist":{}}}]`}
	edgeServer := httptest.NewServer(edge)
	t.Cleanup(edgeServer.Close)
	twoTraefiks := func(traefikFile, edgeFile string) {
		handler.Sources = fakeSources{
			active: models.DataSourceConfig{Type: models.PangolinAPI, URL: "http://pangolin"},
			sources: map[string]models.DataSourceConfig{
				"traefik": {Type: models.TraefikAPI, URL: server.URL, StaticConfigPath: traefikFile},
				"edge":    {Type: models.TraefikAPI, URL: edgeServer.URL, StaticConfigPath: edgeFile},
			},
		}
	}

	// Each Traefik loads its plugin from its own static configuration, so
	// Middleware Manager's one file cannot speak for two of them: one that
	// names no file of its own is not counted, even when it lists the serial.
	edge.set(http.StatusOK, `[{"name":"mtls-auth@http","status":"enabled","plugin":{"mtlswhitelist":{"revokedSerials":["`+serial+`"]}}}]`)
	twoTraefiks("", "")
	got = status()
	wantState(got, services.RevocationPending, revocationUnknownBuildMessage)
	if !strings.HasSuffix(got["message"].(string), "edge, traefik.") {
		t.Errorf("message = %q, want it to name both Traefik instances", got["message"])
	}
	if pending, _ := got["pending"].([]interface{}); len(pending) != 1 || pending[0] != id {
		t.Errorf("pending = %v, want the revoked client", got["pending"])
	}
	twoTraefiks("traefik.yml", "")
	got = status()
	wantState(got, services.RevocationPending, revocationUnknownBuildMessage)
	if !strings.HasSuffix(got["message"].(string), "Not known: edge.") {
		t.Errorf("message = %q, want it to name only the edge Traefik", got["message"])
	}

	// A file outside the static configuration folder, or not a YAML file,
	// is not read.
	outside := filepath.Join(t.TempDir(), "edge.yml")
	if err := os.WriteFile(outside, []byte("experimental:\n  plugins:\n    mtlswhitelist:\n      moduleName: "+services.RevocationPluginModule+"\n      version: v0.5.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	twoTraefiks("traefik.yml", outside)
	wantState(status(), services.RevocationPending, revocationUnknownBuildMessage)
	twoTraefiks("traefik.yml", "../"+filepath.Base(filepath.Dir(outside))+"/edge.yml")
	wantState(status(), services.RevocationPending, revocationUnknownBuildMessage)
	notYAML := filepath.Join(root, "edge.json")
	if err := os.WriteFile(notYAML, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	twoTraefiks("traefik.yml", notYAML)
	wantState(status(), services.RevocationPending, revocationUnknownBuildMessage)

	// An edge Traefik whose own static configuration names an older build
	// keeps accepting the certificate, whatever it echoes, even while the
	// first Traefik runs HHF Technology's.
	edgeStatic := filepath.Join(root, "edge.yml")
	writeEdge := func(module, version string) {
		t.Helper()
		if err := os.WriteFile(edgeStatic, []byte("experimental:\n  plugins:\n    mtlswhitelist:\n      moduleName: "+module+"\n      version: "+version+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeEdge(services.OriginalMTLSPluginModule, "v0.4.0")
	twoTraefiks("traefik.yml", "edge.yml")
	got = status()
	wantState(got, services.RevocationRecorded, revocationRecordedOnMessage)
	if !strings.HasSuffix(got["message"].(string), "v0.5.0 or later: edge.") {
		t.Errorf("message = %q, want it to name the edge Traefik", got["message"])
	}

	// Once the edge file names the build, an edge Traefik that started
	// before that change may still run the old one.
	writeEdge(services.RevocationPluginModule, "v0.5.0")
	edge.startAt(time.Now().Add(-time.Hour))
	got = status()
	wantState(got, services.RevocationPending, revocationRestartMessage)
	if !strings.HasSuffix(got["message"].(string), "Traefik instances to restart: edge.") {
		t.Errorf("message = %q, want it to name only the edge Traefik", got["message"])
	}
	edge.startAt(time.Time{})

	edge.set(http.StatusOK, `[{"name":"mtls-auth@http","status":"enabled","plugin":{"mtlswhitelist":{}}}]`)
	wantState(status(), services.RevocationPending, revocationPendingMessage)
	edge.set(http.StatusInternalServerError, "")
	got = status()
	wantState(got, services.RevocationUnchecked, revocationUncheckedMessage)
	if checked, _ := got["checked"].([]interface{}); len(checked) != 0 {
		t.Errorf("checked = %v, want none once the first Traefik read fails", got["checked"])
	}
	edge.set(http.StatusOK, `[{"name":"mtls-auth@http","status":"enabled","plugin":{"mtlswhitelist":{"revokedSerials":["`+serial+`"]}}}]`)
	got = status()
	wantState(got, services.RevocationEnforced, revocationEnforcedMessage)
	if !strings.HasSuffix(got["message"].(string), "edge, traefik.") {
		t.Errorf("message = %q, want it to name both Traefik instances", got["message"])
	}
	// Two Traefik instances may load one shared file.
	twoTraefiks("traefik.yml", "traefik.yml")
	wantState(status(), services.RevocationEnforced, revocationEnforcedMessage)

	// A named source without an API URL makes confirmation impossible
	// even when its static configuration supports revocation.
	sources := map[string]models.DataSourceConfig{
		"traefik": {Type: models.TraefikAPI, URL: server.URL, StaticConfigPath: "traefik.yml"},
		"north":   {Type: models.TraefikAPI, StaticConfigPath: "edge.yml"},
	}
	handler.Sources = fakeSources{sources: sources}
	wantState(status(), services.RevocationUnchecked, "")
	retry := wantStatus(t, call(t, handler.RevokeClient, http.MethodPut, "/api/mtls/clients/"+id+"/revoke", "", params("id", id)), http.StatusOK)
	if retry["supported"] != true || retry["enforced"] != false || retry["state"] != services.RevocationUnchecked || !strings.Contains(retry["message"].(string), "north") {
		t.Errorf("revoke omitted the uncheckable Traefik source: %v", retry)
	}

	// Missing addresses cannot be deduplicated as one known Traefik.
	sources["south"] = models.DataSourceConfig{Type: models.TraefikAPI, StaticConfigPath: "edge.yml"}
	sources["west"] = models.DataSourceConfig{Type: models.TraefikAPI, URL: "   "}
	got = status()
	wantState(got, services.RevocationUnchecked, "")
	for _, name := range []string{"north", "south", "west"} {
		if !strings.Contains(got["message"].(string), name) {
			t.Errorf("unchecked source %q missing from %v", name, got)
		}
	}
	twoTraefiks("traefik.yml", "traefik.yml")

	// Each Traefik must list the serial itself: one with no mtlswhitelist
	// middleware refuses nothing, whatever the other one lists.
	edge.set(http.StatusOK, `[]`)
	got = status()
	wantState(got, services.RevocationPending, revocationNoMiddleware)
	if !strings.HasSuffix(got["message"].(string), "Traefik instances without one: edge.") {
		t.Errorf("message = %q, want it to name the edge Traefik", got["message"])
	}
	if pending, _ := got["pending"].([]interface{}); len(pending) != 1 || pending[0] != id {
		t.Errorf("pending = %v, want the revoked client", got["pending"])
	}
	edge.set(http.StatusOK, `[{"name":"mtls-auth@http","status":"enabled","plugin":{"mtlswhitelist":{"revokedSerials":["`+serial+`"]}}}]`)

	// A static configuration that cannot be read, here a folder, leaves the
	// build not known.
	if err := os.Mkdir(filepath.Join(root, "folder.yml"), 0o700); err != nil {
		t.Fatal(err)
	}
	twoTraefiks("traefik.yml", "folder.yml")
	wantState(status(), services.RevocationPending, revocationUnknownBuildMessage)

	// Whether a revocation is refused comes from the files each Traefik
	// loads, not from the one Middleware Manager installs into: with both
	// Traefik instances on edge.yml, the original build in traefik.yml does
	// not make the answer say Traefik still accepts the certificate.
	if err := os.WriteFile(static, []byte("experimental:\n  plugins:\n    mtlswhitelist:\n      moduleName: "+services.OriginalMTLSPluginModule+"\n      version: v0.4.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	twoTraefiks("edge.yml", "edge.yml")
	plugin := wantStatus(t, call(t, handler.CheckPlugin, http.MethodGet, "/api/mtls/plugin/check", "", nil), http.StatusOK)
	if plugin["supports_revocation"] != true || plugin["status"] == services.MTLSPluginReady {
		t.Errorf("plugin check = %v, want revocation supported while the manager's own file still needs the switch", plugin)
	}
	second := wantStatus(t, call(t, handler.CreateClient, http.MethodPost, "/api/mtls/clients", `{"name":"phone","p12_password":"secret-passphrase","validity_days":1}`, nil), http.StatusCreated)
	secondID, _ := second["id"].(string)
	answer := wantStatus(t, call(t, handler.RevokeClient, http.MethodPut, "/api/mtls/clients/"+secondID+"/revoke", "", params("id", secondID)), http.StatusOK)
	if answer["supported"] != true || answer["message"] != RevokedEnforced {
		t.Errorf("revoke = %v, want it supported, as the Traefik instances' own files say", answer)
	}
	// With builds that cannot be told, the answer says so instead.
	twoTraefiks("", "")
	plugin = wantStatus(t, call(t, handler.CheckPlugin, http.MethodGet, "/api/mtls/plugin/check", "", nil), http.StatusOK)
	if plugin["supports_revocation"] != false {
		t.Errorf("plugin check = %v, want revocation not supported while the builds are not known", plugin)
	}
	third := wantStatus(t, call(t, handler.CreateClient, http.MethodPost, "/api/mtls/clients", `{"name":"tablet","p12_password":"secret-passphrase","validity_days":1}`, nil), http.StatusCreated)
	thirdID, _ := third["id"].(string)
	answer = wantStatus(t, call(t, handler.RevokeClient, http.MethodPut, "/api/mtls/clients/"+thirdID+"/revoke", "", params("id", thirdID)), http.StatusOK)
	if answer["supported"] != false || !strings.HasPrefix(answer["message"].(string), RevokedUnconfirmed) || answer["state"] != services.RevocationPending {
		t.Errorf("revoke = %v, want it unconfirmed and pending", answer)
	}
	if err := os.WriteFile(static, []byte("experimental:\n  plugins:\n    mtlswhitelist:\n      moduleName: "+services.RevocationPluginModule+"\n      version: v0.5.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Traefik restarts to load the file just written.
	traefik.startAt(time.Time{})
	testutil.MustExec(t, db, `DELETE FROM mtls_revoked WHERE serial <> ?`, serial)
	handler.Sources = fakeSources{
		active:  models.DataSourceConfig{Type: models.PangolinAPI, URL: "http://pangolin"},
		sources: map[string]models.DataSourceConfig{"traefik": {Type: models.TraefikAPI, URL: server.URL}},
	}

	// A serial a provider wrote as a number keeps every digit.
	traefik.set(http.StatusOK, `{"mtls-auth@http":{"status":"enabled","plugin":{"mtlswhitelist":{"revokedSerials":[`+serial+`]}}}}`)
	wantState(status(), services.RevocationEnforced, revocationEnforcedMessage)

	// Without the client list the serial is still checked, with no client named.
	traefik.set(http.StatusOK, `[]`)
	testutil.MustExec(t, db, `ALTER TABLE mtls_clients RENAME TO mtls_clients_gone`)
	got = status()
	wantState(got, services.RevocationPending, revocationNoMiddleware)
	if pending, _ := got["pending"].([]interface{}); len(pending) != 0 {
		t.Errorf("pending = %v, want no client named", got["pending"])
	}

	// Without the revocation list nothing is known.
	testutil.MustExec(t, db, `ALTER TABLE mtls_revoked RENAME TO mtls_revoked_gone`)
	wantState(status(), services.RevocationUnchecked, revocationUncheckedMessage)
}
