package api

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	apierrors "github.com/hhftechnology/middleware-manager/api/errors"
	"github.com/hhftechnology/middleware-manager/internal/httpjson"
)

// sessionCookie carries a signed admin session in the browser. It is
// HttpOnly, so a script on the page cannot read it, and SameSite=Strict, so
// another site cannot make the browser send it. SameSite still lets a page on
// a sibling subdomain send it, so a change made with the cookie must also come
// from this service's own origin, or from one CORS_ORIGIN names.
const sessionCookie = "mm_session"

// sessionLifetime is how long a sign-in lasts.
const sessionLifetime = 12 * time.Hour

// failedSignInDelay slows a wrong token down, so guessing it from the
// sign-in endpoint takes far longer than the token's length already makes it.
const failedSignInDelay = 500 * time.Millisecond

// adminAuth guards the management API with the admin token. With a token
// set, a request must carry it as a bearer token or bring a session cookie
// signed after a sign-in. With none set, the API stays open as it was, except
// for the certificate authority: its changes and the certificate downloads
// are refused, since anyone who reaches the port could otherwise issue a
// client certificate Traefik accepts.
type adminAuth struct {
	token   []byte
	key     []byte
	now     func() time.Time
	delay   time.Duration
	origins *http.CrossOriginProtection
	// ownOrigin trusts no other origin: the client certificate download
	// passes it only from this service's own page.
	ownOrigin *http.CrossOriginProtection
	// failures holds back an address that keeps sending wrong tokens.
	failures *failureLimiter
	// proxies are the reverse proxies whose forwarded header names the
	// client, so each client behind one is counted on its own.
	proxies TrustedProxies
}

// newAdminAuth takes the admin token and the origins, besides this service's
// own, that may make changes with a session cookie.
func newAdminAuth(token string, trustedOrigins []string) *adminAuth {
	key := make([]byte, 32)
	// rand.Read does not fail on the platforms Go supports.
	_, _ = rand.Read(key)
	origins := http.NewCrossOriginProtection()
	for _, origin := range trustedOrigins {
		// An origin that is not scheme://host is one no browser sends, so
		// it trusts nothing and is left out.
		_ = origins.AddTrustedOrigin(origin)
	}
	a := &adminAuth{token: []byte(token), key: key, now: time.Now, delay: failedSignInDelay, origins: origins, ownOrigin: http.NewCrossOriginProtection()}
	a.failures = newFailureLimiter(func() time.Time { return a.now() })
	return a
}

// newAdminAuthBehind is newAdminAuth for a service behind the given reverse
// proxies.
func newAdminAuthBehind(token string, trustedOrigins []string, proxies TrustedProxies) *adminAuth {
	a := newAdminAuth(token, trustedOrigins)
	a.proxies = proxies
	return a
}

func (a *adminAuth) required() bool { return len(a.token) > 0 }

// tokenMatches compares in constant time. Both sides are hashed first, so the
// comparison does not reveal the token's length either.
func (a *adminAuth) tokenMatches(got string) bool {
	if !a.required() {
		return false
	}
	want := sha256.Sum256(a.token)
	have := sha256.Sum256([]byte(got))
	return subtle.ConstantTimeCompare(want[:], have[:]) == 1
}

func (a *adminAuth) signature(expiry string) string {
	mac := hmac.New(sha256.New, a.key)
	mac.Write([]byte(expiry))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (a *adminAuth) session() (string, time.Time) {
	until := a.now().Add(sessionLifetime)
	expiry := strconv.FormatInt(until.Unix(), 10)
	return expiry + "." + a.signature(expiry), until
}

func (a *adminAuth) validSession(value string) bool {
	expiry, signature, ok := strings.Cut(value, ".")
	if !ok {
		return false
	}
	if subtle.ConstantTimeCompare([]byte(signature), []byte(a.signature(expiry))) != 1 {
		return false
	}
	until, err := strconv.ParseInt(expiry, 10, 64)
	return err == nil && a.now().Unix() < until
}

// authenticated says whether the request carries the admin token or a
// session signed by this process.
func (a *adminAuth) authenticated(r *http.Request) bool {
	return a.bearer(r) || a.hasSession(r)
}

// bearer says whether the request carries the admin token itself. A browser
// adds no Authorization header on its own, so another site cannot borrow it.
func (a *adminAuth) bearer(r *http.Request) bool {
	token, ok := bearerToken(r)
	return ok && a.tokenMatches(token)
}

// bearerToken returns the bearer token the request carries, if any.
func bearerToken(r *http.Request) (string, bool) {
	token, ok := strings.CutPrefix(strings.TrimSpace(r.Header.Get("Authorization")), "Bearer ")
	return strings.TrimSpace(token), ok
}

// hasSession says whether the request brings a session signed by this
// process.
func (a *adminAuth) hasSession(r *http.Request) bool {
	if !a.required() {
		return false
	}
	cookie, err := r.Cookie(sessionCookie)
	return err == nil && a.validSession(cookie.Value)
}

// openRoutes need no admin token: the probes, the version, signing in, and
// the endpoints Traefik's HTTP provider reads, which the provider token
// guards instead, so the two credentials stay apart.
var openRoutes = map[string]bool{
	"GET /health":                true,
	"GET /ready":                 true,
	"GET /api/version":           true,
	"GET /api/auth/session":      true,
	"POST /api/auth/login":       true,
	"POST /api/auth/logout":      true,
	"GET /api/traefik-config":    true,
	"GET /api/v1/traefik-config": true,
}

// certificateAuthorityRoute says whether a route changes the certificate
// authority or hands out a client certificate: every change under /api/mtls
// and the download. The revocation check is counted with them: each answer
// makes this service call every Traefik it knows, so without an admin token
// anyone who can reach the port could make it do that at will.
func certificateAuthorityRoute(method, path string) bool {
	if !strings.HasPrefix(path, "/api/mtls/") {
		return false
	}
	if method == http.MethodGet && path == "/api/mtls/revocation" {
		return true
	}
	return method != http.MethodGet || strings.HasSuffix(path, "/download")
}

// guard wraps one route's handler with the check its route needs.
// DownloadHeader is the header Middleware Manager's own page sends with a
// client certificate download. A browser adds it only from a script, so a
// link or an image on another page cannot start the download.
const DownloadHeader = "X-Middleware-Manager-Download"

func (a *adminAuth) guard(method, path string, next http.HandlerFunc) http.HandlerFunc {
	if openRoutes[method+" "+path] {
		return next
	}
	if !a.required() {
		if !certificateAuthorityRoute(method, path) {
			return next
		}
		return func(w http.ResponseWriter, r *http.Request) {
			apierrors.RespondMessage(w, r, apierrors.CodeForbidden,
				"Certificate authority changes, certificate downloads and the revocation check need an admin token. Set ADMIN_TOKEN on Middleware Manager and sign in.", nil)
		}
	}
	// A client certificate download hands the bundle over once and then
	// deletes it, so it is checked like a change, and more strictly: only
	// this service's own page may start it with the admin's cookie. An origin
	// CORS_ORIGIN trusts for ordinary changes may not use it up.
	consumes := method == http.MethodGet && strings.HasPrefix(path, "/api/mtls/clients/") && strings.HasSuffix(path, "/download")
	return func(w http.ResponseWriter, r *http.Request) {
		if _, sent := bearerToken(r); sent {
			// A token in the header is a guess until it matches, so an
			// address that keeps sending wrong ones is held back.
			address := a.proxies.address(r)
			if a.failures.refuseWhileWaiting(w, r, address) {
				return
			}
			if !a.bearer(r) {
				a.failures.fail(address)
				apierrors.RespondMessage(w, r, apierrors.CodeUnauthorized, "That admin token is not right.", nil)
				return
			}
			next(w, r)
			return
		}
		if !a.hasSession(r) {
			apierrors.RespondMessage(w, r, apierrors.CodeUnauthorized, "Sign in with the admin token.", nil)
			return
		}
		// The browser sends the cookie for any page on the same site, so a
		// change must come from an origin this service trusts. Reads pass.
		checked, origins := r, a.origins
		if consumes {
			// A request from another page on the same site may carry neither
			// Origin nor Sec-Fetch-Site, as an image or a link does over plain
			// HTTP, and the origin check lets such a request through. Only a
			// script can add a header, and a script on another origin must
			// ask first, which CORS and the origin check refuse. So the
			// download must carry the header that Middleware Manager's own
			// page sends.
			if r.Header.Get(DownloadHeader) != "1" {
				apierrors.RespondMessage(w, r, apierrors.CodeForbidden,
					"Start the download from Middleware Manager's own page.", nil)
				return
			}
			checked = r.Clone(r.Context())
			checked.Method = http.MethodPost
			origins = a.ownOrigin
		}
		if err := origins.Check(checked); err != nil {
			apierrors.RespondMessage(w, r, apierrors.CodeForbidden,
				"This change came from a page on another origin, so it was refused. Make it from Middleware Manager's own page.", err)
			return
		}
		next(w, r)
	}
}

type sessionStatus struct {
	Required      bool `json:"required"`
	Authenticated bool `json:"authenticated"`
}

// getSession tells the UI whether it must sign in.
func (a *adminAuth) getSession(w http.ResponseWriter, r *http.Request) {
	httpjson.Write(w, http.StatusOK, sessionStatus{Required: a.required(), Authenticated: a.authenticated(r)})
}

// login trades the admin token for a session cookie.
func (a *adminAuth) login(w http.ResponseWriter, r *http.Request) {
	if !a.required() {
		httpjson.Write(w, http.StatusOK, sessionStatus{})
		return
	}
	var body struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		apierrors.RespondMessage(w, r, apierrors.CodeInvalidRequest, "Send the admin token as {\"token\": \"...\"}.", err)
		return
	}
	address := a.proxies.address(r)
	if a.failures.refuseWhileWaiting(w, r, address) {
		return
	}
	if !a.tokenMatches(strings.TrimSpace(body.Token)) {
		a.failures.fail(address)
		time.Sleep(a.delay)
		apierrors.RespondMessage(w, r, apierrors.CodeUnauthorized, "That admin token is not right.", nil)
		return
	}
	a.failures.succeed(address)
	// No part of the token is logged, only where the sign-in came from.
	slog.InfoContext(r.Context(), "admin signed in", "address", address)
	value, until := a.session()
	http.SetCookie(w, a.cookie(r, value, until))
	httpjson.Write(w, http.StatusOK, sessionStatus{Required: true, Authenticated: true})
}

// logout clears the session cookie.
func (a *adminAuth) logout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, a.cookie(r, "", time.Unix(0, 0)))
	httpjson.Write(w, http.StatusOK, sessionStatus{Required: a.required()})
}

func (a *adminAuth) cookie(r *http.Request, value string, until time.Time) *http.Cookie {
	maxAge := int(until.Sub(a.now()).Seconds())
	if value == "" || maxAge <= 0 {
		maxAge = -1
	}
	return &http.Cookie{
		Name:     sessionCookie,
		Value:    value,
		Path:     "/",
		Expires:  until,
		MaxAge:   maxAge,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   a.secureCookie(r),
	}
}

// secureCookie says whether the session cookie must only travel over https:
// when this request came over TLS, when a proxy says it did, or when the
// page that sent it is https. A proxy that ends TLS without setting
// X-Forwarded-Proto is still covered by the page's own origin, which a
// browser sends with the sign-in.
func (a *adminAuth) secureCookie(r *http.Request) bool {
	return r.TLS != nil ||
		strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") ||
		strings.HasPrefix(strings.ToLower(r.Header.Get("Origin")), "https://")
}
