package api

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/hhftechnology/middleware-manager/internal/testutil"
)

func TestServerHealthAndDatasourceRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)

	db := testutil.NewTempDB(t)
	cm := testutil.NewTestConfigManager(t)
	traefikPath := filepath.Join(t.TempDir(), "traefik.yml")

	srv := NewServer(db, ServerConfig{
		Port:   "0",
		UIPath: "",
		Debug:  false,
	}, cm, traefikPath)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	srv.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected /health 200, got %d", rec.Code)
	}

	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/api/datasource/active", nil)
	srv.router.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected /api/datasource/active 200, got %d", rec2.Code)
	}
}

// TestServerNoRouteSplit covers the one handler that owns every path no API
// route claimed. Both halves matter: a client calling a mistyped API path must
// get JSON it can parse rather than the HTML of the single-page application,
// and a deep link into the UI must get the application rather than a 404, or
// reloading any page but the root would break.
func TestServerNoRouteSplit(t *testing.T) {
	gin.SetMode(gin.TestMode)

	uiRoot, _ := newTestUI(t)
	db := testutil.NewTempDB(t)
	cm := testutil.NewTestConfigManager(t)

	srv := NewServer(db, ServerConfig{
		Port:   "0",
		UIPath: uiRoot,
		Debug:  false,
	}, cm, filepath.Join(t.TempDir(), "traefik.yml"))

	tests := []struct {
		name        string
		path        string
		wantStatus  int
		wantBody    string
		wantJSONish bool
	}{
		{name: "unknown api path", path: "/api/does-not-exist", wantStatus: http.StatusNotFound, wantJSONish: true},
		{name: "unknown api v1 path", path: "/api/v1/does-not-exist", wantStatus: http.StatusNotFound, wantJSONish: true},
		{name: "api root", path: "/api", wantStatus: http.StatusNotFound, wantJSONish: true},
		{name: "ui root", path: "/", wantStatus: http.StatusOK, wantBody: "<!doctype html>spa"},
		{name: "ui deep link", path: "/resources/42", wantStatus: http.StatusOK, wantBody: "<!doctype html>spa"},
		{name: "ui asset", path: "/assets/app.js", wantStatus: http.StatusOK, wantBody: "console.log(1)"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			srv.router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tt.path, nil))
			if rec.Code != tt.wantStatus {
				t.Fatalf("GET %s status = %d, want %d", tt.path, rec.Code, tt.wantStatus)
			}
			body := rec.Body.String()
			if tt.wantJSONish {
				if !strings.HasPrefix(strings.TrimSpace(body), "{") {
					t.Errorf("GET %s body = %q, want a JSON object", tt.path, body)
				}
				return
			}
			if body != tt.wantBody {
				t.Errorf("GET %s body = %q, want %q", tt.path, body, tt.wantBody)
			}
		})
	}
}

// TestServerNoRouteWithoutUI records that an absent UI directory changes what
// a UI path returns, but never what an unknown API path returns.
func TestServerNoRouteWithoutUI(t *testing.T) {
	gin.SetMode(gin.TestMode)

	db := testutil.NewTempDB(t)
	cm := testutil.NewTestConfigManager(t)

	srv := NewServer(db, ServerConfig{
		Port:   "0",
		UIPath: filepath.Join(t.TempDir(), "absent"),
		Debug:  false,
	}, cm, filepath.Join(t.TempDir(), "traefik.yml"))

	rec := httptest.NewRecorder()
	srv.router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/does-not-exist", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("GET /api/does-not-exist status = %d, want %d", rec.Code, http.StatusNotFound)
	}
	if !strings.HasPrefix(strings.TrimSpace(rec.Body.String()), "{") {
		t.Errorf("GET /api/does-not-exist body = %q, want a JSON object", rec.Body.String())
	}

	rec2 := httptest.NewRecorder()
	srv.router.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/resources/42", nil))
	if rec2.Code != http.StatusNotFound {
		t.Errorf("GET /resources/42 status = %d, want %d when no UI is built", rec2.Code, http.StatusNotFound)
	}
}
