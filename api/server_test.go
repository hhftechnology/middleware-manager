package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/internal/testutil"
)

func TestServerHealthAndDatasourceRoutes(t *testing.T) {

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

// TestServerProviderToken covers the two endpoints Traefik's HTTP provider
// reads. With a provider token set, a request needs it as a bearer token, and
// everything else, the UI's status check included, is unchanged. Without one
// they stay open.
func TestServerProviderToken(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"http":{"routers":{"r":{"rule":"Host(` + "`a.example.test`" + `)","service":"s"}},"services":{"s":{"loadBalancer":{"servers":[{"url":"http://10.0.0.1"}]}}}}}`))
	}))
	defer upstream.Close()

	tests := []struct {
		name   string
		token  string
		header string
		want   int
	}{
		{name: "no token set", want: http.StatusOK},
		{name: "token set, none sent", token: "zzprovider", want: http.StatusUnauthorized},
		{name: "token set, a wrong one sent", token: "zzprovider", header: "Bearer other", want: http.StatusUnauthorized},
		{name: "token set and sent", token: "zzprovider", header: "Bearer zzprovider", want: http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := NewServer(testutil.NewTempDB(t), ServerConfig{Port: "0", PangolinURL: upstream.URL, ProviderToken: tt.token},
				testutil.NewTestConfigManagerAt(t, upstream.URL), filepath.Join(t.TempDir(), "traefik.yml"))
			for _, path := range []string{"/api/v1/traefik-config", "/api/traefik-config"} {
				req := httptest.NewRequest(http.MethodGet, path, nil)
				if tt.header != "" {
					req.Header.Set("Authorization", tt.header)
				}
				rec := httptest.NewRecorder()
				srv.router.ServeHTTP(rec, req)
				if rec.Code != tt.want {
					t.Errorf("GET %s = %d, want %d: %s", path, rec.Code, tt.want, rec.Body.String())
				}
				if rec.Code == http.StatusUnauthorized && strings.Contains(rec.Body.String(), "10.0.0.1") {
					t.Errorf("a refused request was given the configuration: %s", rec.Body.String())
				}
			}
			rec := httptest.NewRecorder()
			srv.router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/traefik-config/status", nil))
			if rec.Code != http.StatusOK {
				t.Errorf("the status check = %d, want 200 without a token", rec.Code)
			}

			// Settings reads whether a token is set, never the token.
			rec = httptest.NewRecorder()
			srv.router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/datasource", nil))
			var sources struct {
				ProviderTokenSet *bool `json:"provider_token_set"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &sources); err != nil || sources.ProviderTokenSet == nil {
				t.Fatalf("GET /api/datasource has no provider_token_set: %v %s", err, rec.Body.String())
			}
			if *sources.ProviderTokenSet != (tt.token != "") {
				t.Errorf("provider_token_set = %v, want %v", *sources.ProviderTokenSet, tt.token != "")
			}
			if tt.token != "" && strings.Contains(rec.Body.String(), tt.token) {
				t.Errorf("the data sources answer holds the provider token: %s", rec.Body.String())
			}
		})
	}
}
