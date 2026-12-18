package api

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hhftechnology/middleware-manager/internal/testutil"
)

const testAdminToken = "admin-token-0123456789"

func newAuthServer(t *testing.T, adminToken, providerToken string) *Server {
	t.Helper()
	srv := NewServer(testutil.NewTempDB(t), ServerConfig{Port: "0", AdminToken: adminToken, ProviderToken: providerToken},
		testutil.NewTestConfigManager(t), filepath.Join(t.TempDir(), "traefik.yml"))
	srv.auth.delay = 0
	return srv
}

func serve(srv *Server, method, path, body string, edit func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if edit != nil {
		edit(req)
	}
	rec := httptest.NewRecorder()
	srv.router.ServeHTTP(rec, req)
	return rec
}

func bearer(token string) func(*http.Request) {
	return func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token) }
}

func withCookie(value string) func(*http.Request) {
	return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: sessionCookie, Value: value}) }
}

// TestAdminTokenGuardsTheAPI covers a deployment with an admin token: every
// management route needs it, as a bearer token or a signed session, and the
// probes, the version, signing in and the provider's endpoints do not.
func TestAdminTokenGuardsTheAPI(t *testing.T) {
	srv := newAuthServer(t, testAdminToken, "provider-token-0123")

	for _, route := range []string{"GET /api/datasource", "GET /api/mtls/config", "POST /api/mtls/ca", "PUT /api/mtls/clients/x/revoke", "POST /api/traefik-config/invalidate"} {
		method, path, _ := strings.Cut(route, " ")
		if rec := serve(srv, method, path, "", nil); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s with no credential = %d, want 401", route, rec.Code)
		}
		if rec := serve(srv, method, path, "", bearer("wrong-token-0123456789")); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s with a wrong token = %d, want 401", route, rec.Code)
		}
	}
	if rec := serve(srv, http.MethodGet, "/api/datasource", "", bearer(testAdminToken)); rec.Code != http.StatusOK {
		t.Errorf("GET /api/datasource with the admin token = %d, want 200", rec.Code)
	}
	// The provider token opens the provider's endpoint and nothing else; the
	// admin token does not open the provider's endpoint.
	if rec := serve(srv, http.MethodGet, "/api/datasource", "", bearer("provider-token-0123")); rec.Code != http.StatusUnauthorized {
		t.Errorf("the provider token opened the management API: %d", rec.Code)
	}
	if rec := serve(srv, http.MethodGet, "/api/v1/traefik-config", "", bearer(testAdminToken)); rec.Code != http.StatusUnauthorized {
		t.Errorf("the admin token opened the provider endpoint: %d", rec.Code)
	}
	for _, path := range []string{"/health", "/api/version", "/api/auth/session"} {
		if rec := serve(srv, http.MethodGet, path, "", nil); rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200 with no credential", path, rec.Code)
		}
	}
	if rec := serve(srv, http.MethodGet, "/ready", "", nil); rec.Code == http.StatusUnauthorized {
		t.Error("GET /ready asks for a credential")
	}
}

// TestAdminSignIn covers the browser's way in: the token is traded for an
// HttpOnly, SameSite=Strict cookie signed by this process, which opens the
// API until it expires or is cleared.
func TestAdminSignIn(t *testing.T) {
	srv := newAuthServer(t, testAdminToken, "")

	if rec := serve(srv, http.MethodGet, "/api/auth/session", "", nil); !strings.Contains(rec.Body.String(), `"required":true,"authenticated":false`) {
		t.Errorf("session before sign-in = %s", rec.Body.String())
	}
	if rec := serve(srv, http.MethodPost, "/api/auth/login", `{"token":"wrong-token-0123456789"}`, nil); rec.Code != http.StatusUnauthorized || len(rec.Result().Cookies()) != 0 {
		t.Errorf("a wrong token = %d with cookies %v, want 401 and none", rec.Code, rec.Result().Cookies())
	}
	if rec := serve(srv, http.MethodPost, "/api/auth/login", `not json`, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("a body that is not JSON = %d, want 400", rec.Code)
	}

	rec := serve(srv, http.MethodPost, "/api/auth/login", `{"token":" `+testAdminToken+` "}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("sign-in = %d: %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != sessionCookie {
		t.Fatalf("cookies = %v, want the session cookie", cookies)
	}
	session := cookies[0]
	if !session.HttpOnly || session.SameSite != http.SameSiteStrictMode || session.Secure || session.Path != "/" {
		t.Errorf("session cookie = %+v, want HttpOnly, SameSite=Strict, not Secure over plain HTTP, path /", session)
	}
	if strings.Contains(session.Value, testAdminToken) {
		t.Error("the session cookie holds the admin token")
	}

	if rec := serve(srv, http.MethodGet, "/api/datasource", "", withCookie(session.Value)); rec.Code != http.StatusOK {
		t.Errorf("a signed-in request = %d, want 200", rec.Code)
	}
	if rec := serve(srv, http.MethodGet, "/api/auth/session", "", withCookie(session.Value)); !strings.Contains(rec.Body.String(), `"authenticated":true`) {
		t.Errorf("session after sign-in = %s", rec.Body.String())
	}
	for _, forged := range []string{"", "nodot", session.Value + "x", "9999999999." + strings.SplitN(session.Value, ".", 2)[1]} {
		if rec := serve(srv, http.MethodGet, "/api/datasource", "", withCookie(forged)); rec.Code != http.StatusUnauthorized {
			t.Errorf("a forged session %q = %d, want 401", forged, rec.Code)
		}
	}

	// Another process signs with another key.
	other := newAuthServer(t, testAdminToken, "")
	if rec := serve(other, http.MethodGet, "/api/datasource", "", withCookie(session.Value)); rec.Code != http.StatusUnauthorized {
		t.Errorf("a session from another process = %d, want 401", rec.Code)
	}

	// A session ends when it expires.
	srv.auth.now = func() time.Time { return time.Now().Add(sessionLifetime + time.Minute) }
	if rec := serve(srv, http.MethodGet, "/api/datasource", "", withCookie(session.Value)); rec.Code != http.StatusUnauthorized {
		t.Errorf("an expired session = %d, want 401", rec.Code)
	}
	srv.auth.now = time.Now

	rec = serve(srv, http.MethodPost, "/api/auth/logout", "", withCookie(session.Value))
	if cleared := rec.Result().Cookies(); rec.Code != http.StatusOK || len(cleared) != 1 || cleared[0].MaxAge >= 0 || cleared[0].Value != "" {
		t.Errorf("sign-out = %d with cookies %+v, want the cookie cleared", rec.Code, cleared)
	}

	// Behind a proxy that ends TLS, or over TLS itself, the cookie is Secure.
	for name, edit := range map[string]func(*http.Request){
		"forwarded https": func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "https") },
		"direct TLS":      func(r *http.Request) { r.TLS = &tls.ConnectionState{} },
	} {
		rec := serve(srv, http.MethodPost, "/api/auth/login", `{"token":"`+testAdminToken+`"}`, edit)
		if c := rec.Result().Cookies(); len(c) != 1 || !c[0].Secure {
			t.Errorf("%s: cookie %+v, want Secure", name, c)
		}
	}
}

// TestNoAdminToken covers a deployment without an admin token: the API stays
// open as it was, signing in has nothing to do, and the certificate
// authority's changes and the certificate download are refused, because
// anyone who reaches the port could otherwise get a certificate Traefik
// accepts.
func TestNoAdminToken(t *testing.T) {
	srv := newAuthServer(t, "", "")

	for _, route := range []string{"GET /api/datasource", "GET /api/mtls/config", "GET /api/mtls/clients", "GET /api/mtls/crl"} {
		method, path, _ := strings.Cut(route, " ")
		if rec := serve(srv, method, path, "", nil); rec.Code == http.StatusUnauthorized || rec.Code == http.StatusForbidden {
			t.Errorf("%s = %d, want it open", route, rec.Code)
		}
	}
	for _, route := range []string{
		"POST /api/mtls/ca", "DELETE /api/mtls/ca", "POST /api/mtls/clients", "GET /api/mtls/clients/x/download",
		"PUT /api/mtls/clients/x/revoke", "DELETE /api/mtls/clients/x", "POST /api/mtls/ca/rollover", "POST /api/mtls/ca/end-overlap", "POST /api/mtls/ca/cleanup",
		"PUT /api/mtls/enable", "PUT /api/mtls/config/path", "PUT /api/mtls/middleware/config",
		"GET /api/mtls/revocation",
	} {
		method, path, _ := strings.Cut(route, " ")
		rec := serve(srv, method, path, "", bearer("anything-at-all-0123"))
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "ADMIN_TOKEN") {
			t.Errorf("%s = %d %s, want 403 naming ADMIN_TOKEN", route, rec.Code, rec.Body.String())
		}
	}
	if rec := serve(srv, http.MethodGet, "/api/auth/session", "", nil); !strings.Contains(rec.Body.String(), `"required":false`) {
		t.Errorf("session = %s, want required false", rec.Body.String())
	}
	if rec := serve(srv, http.MethodPost, "/api/auth/login", `{"token":"x"}`, nil); rec.Code != http.StatusOK || len(rec.Result().Cookies()) != 0 {
		t.Errorf("sign-in without a token set = %d with cookies %v, want 200 and none", rec.Code, rec.Result().Cookies())
	}
	if srv.auth.tokenMatches("") {
		t.Error("an empty token matched when none is set")
	}
}

// TestSessionChangesNeedThisOrigin covers a page on another origin of the
// same site, which a SameSite=Strict cookie does not stop: a change it makes
// with the admin's session is refused before the handler runs, while the
// admin's own page, a read, and the bearer token still work, and an origin
// CORS_ORIGIN names is trusted.
func TestSessionChangesNeedThisOrigin(t *testing.T) {
	srv := newAuthServer(t, testAdminToken, "")
	session, _ := srv.auth.session()
	const body = `{"name":"owned","type":"headers","config":{}}`
	from := func(origin, site string) func(*http.Request) {
		return func(r *http.Request) {
			withCookie(session)(r)
			r.Header.Set("Content-Type", "text/plain")
			if origin != "" {
				r.Header.Set("Origin", origin)
			}
			if site != "" {
				r.Header.Set("Sec-Fetch-Site", site)
			}
		}
	}

	if rec := serve(srv, http.MethodPost, "/api/middlewares", body, from("https://evil.example.com", "same-site")); rec.Code != http.StatusForbidden {
		t.Errorf("a sibling subdomain's change with the session = %d, want 403", rec.Code)
	}
	if rec := serve(srv, http.MethodPost, "/api/middlewares", body, from("https://evil.example.com", "")); rec.Code != http.StatusForbidden {
		t.Errorf("another origin's change without Sec-Fetch-Site = %d, want 403", rec.Code)
	}
	if rec := serve(srv, http.MethodGet, "/api/middlewares", "", from("https://evil.example.com", "same-site")); rec.Code != http.StatusOK {
		t.Errorf("a read with the session from another origin = %d, want 200", rec.Code)
	}
	if rec := serve(srv, http.MethodPost, "/api/middlewares", body, from("", "same-origin")); rec.Code == http.StatusForbidden || rec.Code == http.StatusUnauthorized {
		t.Errorf("the admin's own page = %d, want the change to reach the handler", rec.Code)
	}
	if rec := serve(srv, http.MethodPost, "/api/middlewares", body, func(r *http.Request) {
		bearer(testAdminToken)(r)
		r.Header.Set("Origin", "https://evil.example.com")
	}); rec.Code == http.StatusForbidden || rec.Code == http.StatusUnauthorized {
		t.Errorf("the bearer token = %d, want the change to reach the handler", rec.Code)
	}

	trusted := NewServer(testutil.NewTempDB(t), ServerConfig{Port: "0", AdminToken: testAdminToken, AllowCORS: true, CORSOrigin: "https://ui.example.com"},
		testutil.NewTestConfigManager(t), filepath.Join(t.TempDir(), "traefik.yml"))
	session, _ = trusted.auth.session()
	if rec := serve(trusted, http.MethodPost, "/api/middlewares", body, from("https://ui.example.com", "same-site")); rec.Code == http.StatusForbidden || rec.Code == http.StatusUnauthorized {
		t.Errorf("an origin CORS_ORIGIN names = %d, want the change to reach the handler", rec.Code)
	}
}

// TestClientDownloadNeedsThisOrigin covers the one-time client certificate
// download: it uses the bundle up, so another page on the same site must not
// be able to start it with the admin's cookie, while the admin's own page and
// the bearer token still can.
func TestClientDownloadNeedsThisOrigin(t *testing.T) {
	srv := newAuthServer(t, testAdminToken, "")
	session, _ := srv.auth.session()
	const path = "/api/mtls/clients/x/download"
	from := func(site string) func(*http.Request) {
		return func(r *http.Request) {
			withCookie(session)(r)
			r.Header.Set(DownloadHeader, "1")
			if site != "" {
				r.Header.Set("Sec-Fetch-Site", site)
			}
		}
	}
	if rec := serve(srv, http.MethodGet, path, "", from("same-site")); rec.Code != http.StatusForbidden {
		t.Errorf("a sibling page's download with the session = %d, want 403", rec.Code)
	}
	// Over plain HTTP a link or an image on a sibling page sends the cookie
	// with neither Origin nor Sec-Fetch-Site, and cannot add a header.
	if rec := serve(srv, http.MethodGet, path, "", withCookie(session)); rec.Code != http.StatusForbidden {
		t.Errorf("a download with the session and no headers = %d, want 403", rec.Code)
	}
	// The admin's own page over plain HTTP sends no Sec-Fetch-Site either,
	// but its script adds the header.
	if rec := serve(srv, http.MethodGet, path, "", from("")); rec.Code == http.StatusForbidden || rec.Code == http.StatusUnauthorized {
		t.Errorf("the admin's own page over plain HTTP = %d, want the download to reach the handler", rec.Code)
	}
	if rec := serve(srv, http.MethodGet, path, "", from("same-origin")); rec.Code == http.StatusForbidden || rec.Code == http.StatusUnauthorized {
		t.Errorf("the admin's own page = %d, want the download to reach the handler", rec.Code)
	}
	if rec := serve(srv, http.MethodGet, path, "", bearer(testAdminToken)); rec.Code == http.StatusForbidden || rec.Code == http.StatusUnauthorized {
		t.Errorf("the bearer token = %d, want the download to reach the handler", rec.Code)
	}

	// An origin CORS_ORIGIN trusts may make ordinary changes, but not use the
	// bundle up: the download stays with this service's own page.
	trusted := NewServer(testutil.NewTempDB(t), ServerConfig{Port: "0", AdminToken: testAdminToken, AllowCORS: true, CORSOrigin: "https://ui.example.com"},
		testutil.NewTestConfigManager(t), filepath.Join(t.TempDir(), "traefik.yml"))
	session, _ = trusted.auth.session()
	fromTrusted := func(r *http.Request) {
		withCookie(session)(r)
		r.Header.Set(DownloadHeader, "1")
		r.Header.Set("Origin", "https://ui.example.com")
		r.Header.Set("Sec-Fetch-Site", "cross-site")
	}
	if rec := serve(trusted, http.MethodGet, path, "", fromTrusted); rec.Code != http.StatusForbidden {
		t.Errorf("a trusted CORS origin's download = %d, want 403", rec.Code)
	}
	if rec := serve(trusted, http.MethodPost, "/api/middlewares", "{}", fromTrusted); rec.Code == http.StatusForbidden || rec.Code == http.StatusUnauthorized {
		t.Errorf("a trusted CORS origin's change = %d, want it to reach the handler", rec.Code)
	}
	if rec := serve(trusted, http.MethodGet, path, "", from("same-origin")); rec.Code == http.StatusForbidden || rec.Code == http.StatusUnauthorized {
		t.Errorf("the admin's own page with CORS on = %d, want the download to reach the handler", rec.Code)
	}
}
