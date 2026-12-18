package handlers

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hhftechnology/middleware-manager/internal/testutil"
	"github.com/hhftechnology/middleware-manager/models"
)

// countingTraefik answers the middleware list and counts how often it is
// asked, slowly enough that requests arriving together overlap.
type countingTraefik struct{ calls atomic.Int32 }

func (c *countingTraefik) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/version" {
		_, _ = w.Write([]byte(`{"Version":"3.6.12","startDate":"2026-01-01T00:00:00Z"}`))
		return
	}
	if r.URL.Path == "/api/http/middlewares" {
		c.calls.Add(1)
		time.Sleep(50 * time.Millisecond)
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`[]`))
}

func TestRevocationStatusIsSharedAndReused(t *testing.T) {
	root := t.TempDir()
	handler, db := newMTLSHandlerIn(t, root)
	testutil.MustExec(t, db, `UPDATE mtls_config SET certs_base_path = ? WHERE id = 1`, root)
	wantStatus(t, call(t, handler.CreateCA, http.MethodPost, "/api/mtls/ca", `{"common_name":"Test CA","validity_days":2}`, nil), http.StatusCreated)
	client := wantStatus(t, call(t, handler.CreateClient, http.MethodPost, "/api/mtls/clients", `{"name":"laptop","p12_password":"secret-passphrase","validity_days":1}`, nil), http.StatusCreated)
	id, _ := client["id"].(string)
	wantStatus(t, call(t, handler.RevokeClient, http.MethodPut, "/api/mtls/clients/"+id+"/revoke", "", params("id", id)), http.StatusOK)

	traefik := &countingTraefik{}
	server := httptest.NewServer(traefik)
	t.Cleanup(server.Close)
	handler.Client = server.Client()
	handler.Sources = fakeSources{
		active:  models.DataSourceConfig{Type: models.TraefikAPI, URL: server.URL},
		sources: map[string]models.DataSourceConfig{"traefik": {Type: models.TraefikAPI, URL: server.URL}},
	}
	handler.forgetRevocationStatus()

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := httptest.NewRecorder()
			handler.GetRevocationStatus(rec, httptest.NewRequest(http.MethodGet, "/api/mtls/revocation", nil))
			if rec.Code != http.StatusOK {
				t.Errorf("status = %d", rec.Code)
			}
		}()
	}
	wg.Wait()
	first := traefik.calls.Load()
	if first != 1 {
		t.Errorf("Traefik was asked %d times for requests that arrived together, want once", first)
	}

	// A request soon after reuses the answer.
	call(t, handler.GetRevocationStatus, http.MethodGet, "/api/mtls/revocation", "", nil)
	if traefik.calls.Load() != first {
		t.Errorf("a recent answer was not reused: Traefik was asked %d times", traefik.calls.Load())
	}

	// A change to the certificates drops it, so the next answer is fresh.
	handler.DisableMTLS(httptest.NewRecorder(), httptest.NewRequest(http.MethodPut, "/api/mtls/disable", nil))
	call(t, handler.GetRevocationStatus, http.MethodGet, "/api/mtls/revocation", "", nil)
	if traefik.calls.Load() == first {
		t.Errorf("the answer was reused after a change")
	}
}

// gatedTraefik holds its first middleware answer until released, so a test
// can make a change while a check is under way. The two checks get different
// answers: the first sees one mtlswhitelist middleware, later ones none, so
// the answer kept shows which check it came from.
type gatedTraefik struct {
	calls   atomic.Int32
	entered chan struct{}
	release chan struct{}
}

func (g *gatedTraefik) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/version" {
		_, _ = w.Write([]byte(`{"Version":"3.6.12","startDate":"2026-01-01T00:00:00Z"}`))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == "/api/http/middlewares" && g.calls.Add(1) == 1 {
		close(g.entered)
		<-g.release
		_, _ = w.Write([]byte(`[{"name":"mtls-auth@http","status":"enabled","plugin":{"mtlswhitelist":{}}}]`))
		return
	}
	_, _ = w.Write([]byte(`[]`))
}

func TestACheckBegunBeforeAChangeIsNotKept(t *testing.T) {
	root := t.TempDir()
	handler, db := newMTLSHandlerIn(t, root)
	testutil.MustExec(t, db, `UPDATE mtls_config SET certs_base_path = ? WHERE id = 1`, root)
	wantStatus(t, call(t, handler.CreateCA, http.MethodPost, "/api/mtls/ca", `{"common_name":"Test CA","validity_days":2}`, nil), http.StatusCreated)
	client := wantStatus(t, call(t, handler.CreateClient, http.MethodPost, "/api/mtls/clients", `{"name":"laptop","p12_password":"secret-passphrase","validity_days":1}`, nil), http.StatusCreated)
	id, _ := client["id"].(string)
	wantStatus(t, call(t, handler.RevokeClient, http.MethodPut, "/api/mtls/clients/"+id+"/revoke", "", params("id", id)), http.StatusOK)

	traefik := &gatedTraefik{entered: make(chan struct{}), release: make(chan struct{})}
	server := httptest.NewServer(traefik)
	t.Cleanup(server.Close)
	handler.Client = server.Client()
	handler.Sources = fakeSources{
		active:  models.DataSourceConfig{Type: models.TraefikAPI, URL: server.URL},
		sources: map[string]models.DataSourceConfig{"traefik": {Type: models.TraefikAPI, URL: server.URL}},
	}
	handler.forgetRevocationStatus()

	done := make(chan struct{})
	var older map[string]interface{}
	go func() {
		defer close(done)
		older = wantStatus(t, call(t, handler.GetRevocationStatus, http.MethodGet, "/api/mtls/revocation", "", nil), http.StatusOK)
	}()
	<-traefik.entered

	// A change lands while the first check waits on Traefik. A request made
	// after it starts its own check rather than joining the older one.
	handler.forgetRevocationStatus()
	newer := wantStatus(t, call(t, handler.GetRevocationStatus, http.MethodGet, "/api/mtls/revocation", "", nil), http.StatusOK)
	if got := traefik.calls.Load(); got != 2 {
		t.Fatalf("Traefik was asked %d times, want a second check after the change", got)
	}
	close(traefik.release)
	<-done
	if older["middlewares"] != float64(1) || newer["middlewares"] != float64(0) {
		t.Fatalf("the checks answered %v and %v middlewares, want 1 and 0", older["middlewares"], newer["middlewares"])
	}

	// The older check finished last, but its answer was not kept: the second
	// check's answer is the one reused.
	before := traefik.calls.Load()
	handler.revocation.mu.Lock()
	valid := handler.revocation.valid
	handler.revocation.mu.Unlock()
	if !valid {
		t.Fatalf("the check made after the change was not kept")
	}
	last := wantStatus(t, call(t, handler.GetRevocationStatus, http.MethodGet, "/api/mtls/revocation", "", nil), http.StatusOK)
	if traefik.calls.Load() != before {
		t.Errorf("the answer kept after the change was not reused")
	}
	if last["middlewares"] != newer["middlewares"] {
		t.Errorf("the answer reused has %v middlewares, want the newer check's %v", last["middlewares"], newer["middlewares"])
	}
}
