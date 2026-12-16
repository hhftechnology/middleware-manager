package api

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	apierrors "github.com/hhftechnology/middleware-manager/api/errors"
	"github.com/hhftechnology/middleware-manager/internal/httpjson"
)

// sessionCookie carries a signed admin session in the browser. It is
// HttpOnly, so a script on the page cannot read it, and SameSite=Strict, so
// another site cannot make the browser send it.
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
	token []byte
	key   []byte
	now   func() time.Time
	delay time.Duration
}

func newAdminAuth(token string) *adminAuth {
	key := make([]byte, 32)
	// rand.Read does not fail on the platforms Go supports.
	_, _ = rand.Read(key)
	return &adminAuth{token: []byte(token), key: key, now: time.Now, delay: failedSignInDelay}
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
	if !a.required() {
		return false
	}
	if bearer, ok := strings.CutPrefix(strings.TrimSpace(r.Header.Get("Authorization")), "Bearer "); ok && a.tokenMatches(strings.TrimSpace(bearer)) {
		return true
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
// and the download.
func certificateAuthorityRoute(method, path string) bool {
	if !strings.HasPrefix(path, "/api/mtls/") {
		return false
	}
	return method != http.MethodGet || strings.HasSuffix(path, "/download")
}

// guard wraps one route's handler with the check its route needs.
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
				"Certificate authority changes and certificate downloads need an admin token. Set ADMIN_TOKEN on Middleware Manager and sign in.", nil)
		}
	}
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.authenticated(r) {
			apierrors.RespondMessage(w, r, apierrors.CodeUnauthorized, "Sign in with the admin token.", nil)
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
	if !a.tokenMatches(strings.TrimSpace(body.Token)) {
		time.Sleep(a.delay)
		apierrors.RespondMessage(w, r, apierrors.CodeUnauthorized, "That admin token is not right.", nil)
		return
	}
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
		Secure:   r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"),
	}
}
