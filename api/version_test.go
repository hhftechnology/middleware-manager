package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hhftechnology/middleware-manager/internal/testutil"
	"github.com/hhftechnology/middleware-manager/models"
)

// newProbeServer builds a server whose active data source points at the given
// URL, so readiness can be driven either way.
func newProbeServer(t *testing.T, sourceURL string) *Server {
	t.Helper()

	db := testutil.NewTempDB(t)
	cm := testutil.NewTestConfigManager(t)
	if sourceURL != "" {
		// EnsureDefaultDataSources only fills in what is missing, so the URL
		// has to be written explicitly for the probe to reach the test server.
		if err := cm.UpdateDataSource("pangolin", models.DataSourceConfig{
			Type: models.PangolinAPI,
			URL:  sourceURL,
		}); err != nil {
			t.Fatalf("UpdateDataSource: %v", err)
		}
		if err := cm.SetActiveDataSource("pangolin"); err != nil {
			t.Fatalf("SetActiveDataSource: %v", err)
		}
	}
	return NewServer(db, ServerConfig{Port: "0", Debug: false}, cm, filepath.Join(t.TempDir(), "traefik.yml"))
}

// TestHealthIgnoresDependencies is the point of splitting the probes: a
// liveness check that failed when the database or the upstream was unhappy
// would have an orchestrator restart a process that was working and would have
// recovered by itself.
func TestHealthIgnoresDependencies(t *testing.T) {
	srv := newProbeServer(t, "http://127.0.0.1:1/unreachable")

	rec := httptest.NewRecorder()
	srv.router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /health status = %d, want 200 even with an unreachable data source: %s", rec.Code, rec.Body.String())
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("parse %q: %v", rec.Body.String(), err)
	}
	if body["status"] != "ok" {
		t.Errorf("status = %q, want %q", body["status"], "ok")
	}
}

func TestReady(t *testing.T) {
	t.Run("reports every check and 503 when one fails", func(t *testing.T) {
		srv := newProbeServer(t, "http://127.0.0.1:1/unreachable")

		rec := httptest.NewRecorder()
		srv.router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ready", nil))

		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("GET /ready status = %d, want 503: %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Status string            `json:"status"`
			Checks map[string]string `json:"checks"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("parse %q: %v", rec.Body.String(), err)
		}
		if body.Status != "not_ready" {
			t.Errorf("status = %q, want %q", body.Status, "not_ready")
		}
		// The database is fine here, so saying so is what makes the response
		// useful: it names the data source as the thing that is wrong.
		if body.Checks["database"] != "ok" {
			t.Errorf("checks.database = %q, want ok", body.Checks["database"])
		}
		if body.Checks["data_source"] == "" || body.Checks["data_source"] == "ok" {
			t.Errorf("checks.data_source = %q, want a reason", body.Checks["data_source"])
		}
	})

	t.Run("ready when both checks pass", func(t *testing.T) {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"http":{}}`))
		}))
		defer upstream.Close()

		srv := newProbeServer(t, upstream.URL)

		rec := httptest.NewRecorder()
		srv.router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ready", nil))

		if rec.Code != http.StatusOK {
			t.Fatalf("GET /ready status = %d, want 200: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("not ready when another service answers with a web page", func(t *testing.T) {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<html><body>sign in</body></html>`))
		}))
		defer upstream.Close()

		srv := newProbeServer(t, upstream.URL)

		rec := httptest.NewRecorder()
		srv.router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ready", nil))

		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("GET /ready status = %d, want 503 for an HTML answer: %s", rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), upstream.URL) {
			t.Errorf("the readiness answer names the data source's address: %s", rec.Body.String())
		}
	})

	t.Run("ends with the request when the data source is slow", func(t *testing.T) {
		release := make(chan struct{})
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}))
		defer upstream.Close()
		defer close(release)

		srv := newProbeServer(t, upstream.URL)
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()

		start := time.Now()
		rec := httptest.NewRecorder()
		srv.router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ready", nil).WithContext(ctx))

		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Fatalf("GET /ready took %v; it should end with its request", elapsed)
		}
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("GET /ready status = %d, want 503: %s", rec.Code, rec.Body.String())
		}
	})
}

func TestVersionEndpoint(t *testing.T) {
	srv := newProbeServer(t, "")

	rec := httptest.NewRecorder()
	srv.router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/version", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/version status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("parse %q: %v", rec.Body.String(), err)
	}
	if body["version"] != Version {
		t.Errorf("version = %q, want %q", body["version"], Version)
	}
	// An unstamped build must say so rather than return an empty field that
	// reads as a missing one.
	for _, field := range []string{"commit", "built_at", "go_version"} {
		if body[field] == "" {
			t.Errorf("%s is empty", field)
		}
	}
}

// TestReadyLogsAFailureOnce: an orchestrator asks every few seconds, so a
// check that keeps failing is written once as a warning, then at debug, and
// the first pass after it once at info.
func TestReadyLogsAFailureOnce(t *testing.T) {
	var down atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"http":{}}`))
	}))
	defer upstream.Close()
	srv := newProbeServer(t, upstream.URL)
	logs := captureLogsAt(t, slog.LevelDebug)

	probe := func() map[string]any {
		logs.Reset()
		srv.router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/ready", nil))
		for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
			var entry map[string]any
			if json.Unmarshal([]byte(line), &entry) == nil && entry["check"] == "data_source" {
				return entry
			}
		}
		return nil
	}

	down.Store(true)
	steps := []struct {
		down      bool
		wantLevel string
		wantMsg   string
	}{
		{true, "WARN", "readiness check failed"},
		{true, "DEBUG", "readiness check failed"},
		{false, "INFO", "readiness check passes again"},
		{false, "", ""},
	}
	for i, step := range steps {
		down.Store(step.down)
		entry := probe()
		if step.wantLevel == "" {
			if entry != nil {
				t.Errorf("probe %d: logged %v, want nothing", i, entry)
			}
			continue
		}
		if entry == nil || entry["level"] != step.wantLevel || entry["msg"] != step.wantMsg {
			t.Errorf("probe %d: logged %v, want %s %q", i, entry, step.wantLevel, step.wantMsg)
		}
	}
}
