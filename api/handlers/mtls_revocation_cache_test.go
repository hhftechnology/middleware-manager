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
