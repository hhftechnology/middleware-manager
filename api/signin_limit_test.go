package api

import (
	"bytes"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func fromAddress(address string) func(*http.Request) {
	return func(r *http.Request) { r.RemoteAddr = address }
}

// TestWrongAdminTokensAreHeldBack covers the limiter in front of the admin
// token: an address that keeps sending wrong tokens, to the sign-in or as a
// bearer token, is made to wait, longer each time, while another address and
// the right token after the wait are not held back.
func TestWrongAdminTokensAreHeldBack(t *testing.T) {
	srv := newAuthServer(t, testAdminToken, "")
	now := time.Now()
	var mu sync.Mutex
	srv.auth.failures.now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	advance := func(d time.Duration) { mu.Lock(); now = now.Add(d); mu.Unlock() }

	const attacker = "203.0.113.7:4444"
	wrong := `{"token":"wrong-token-0123456789"}`
	for i := range freeFailures {
		if rec := serve(srv, http.MethodPost, "/api/auth/login", wrong, fromAddress(attacker)); rec.Code != http.StatusUnauthorized {
			t.Fatalf("wrong token %d = %d, want 401", i+1, rec.Code)
		}
	}
	// The next wrong one is still answered, and starts the wait.
	if rec := serve(srv, http.MethodGet, "/api/datasource", "", func(r *http.Request) {
		r.RemoteAddr = attacker
		bearer("wrong-token-0123456789")(r)
	}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("a wrong bearer token = %d, want 401", rec.Code)
	}

	rec := serve(srv, http.MethodPost, "/api/auth/login", `{"token":"`+testAdminToken+`"}`, fromAddress(attacker))
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("while waiting = %d, want 429", rec.Code)
	}
	if retry, err := strconv.Atoi(rec.Header().Get("Retry-After")); err != nil || retry < 1 {
		t.Errorf("Retry-After = %q, want a whole number of seconds", rec.Header().Get("Retry-After"))
	}
	if !strings.Contains(rec.Body.String(), "too_many_requests") {
		t.Errorf("body = %s, want the too_many_requests code", rec.Body.String())
	}
	if rec := serve(srv, http.MethodGet, "/api/datasource", "", func(r *http.Request) {
		r.RemoteAddr = attacker
		bearer(testAdminToken)(r)
	}); rec.Code != http.StatusTooManyRequests {
		t.Errorf("a bearer token while waiting = %d, want 429", rec.Code)
	}

	// Another address is not held back.
	if rec := serve(srv, http.MethodPost, "/api/auth/login", `{"token":"`+testAdminToken+`"}`, fromAddress("198.51.100.2:1")); rec.Code != http.StatusOK {
		t.Errorf("another address = %d, want 200", rec.Code)
	}

	// Each further wrong token doubles the wait.
	advance(firstBackoff)
	serve(srv, http.MethodPost, "/api/auth/login", wrong, fromAddress(attacker))
	if left := srv.auth.failures.wait("203.0.113.7"); left != 2*firstBackoff {
		t.Errorf("wait after another wrong token = %v, want %v", left, 2*firstBackoff)
	}
	for range 10 {
		advance(maxFailureBackoff)
		serve(srv, http.MethodPost, "/api/auth/login", wrong, fromAddress(attacker))
	}
	if left := srv.auth.failures.wait("203.0.113.7"); left != maxFailureBackoff {
		t.Errorf("wait after many wrong tokens = %v, want the cap %v", left, maxFailureBackoff)
	}

	// After the wait the right token signs in and the count starts over.
	advance(maxFailureBackoff)
	if rec := serve(srv, http.MethodPost, "/api/auth/login", `{"token":"`+testAdminToken+`"}`, fromAddress(attacker)); rec.Code != http.StatusOK {
		t.Fatalf("the right token after the wait = %d, want 200", rec.Code)
	}
	if _, ok := srv.auth.failures.records["203.0.113.7"]; ok {
		t.Error("a successful sign-in kept the address's failures")
	}
}

func TestFailuresAreForgottenAfterAWhile(t *testing.T) {
	now := time.Now()
	l := newFailureLimiter(func() time.Time { return now })
	for range freeFailures {
		l.fail("a")
	}
	now = now.Add(failureMemory + time.Minute)
	l.fail("a")
	if l.records["a"].count != 1 || l.wait("a") != 0 {
		t.Errorf("an old run of failures still counts: %+v", l.records["a"])
	}
	if l.wait("unknown") != 0 {
		t.Error("an address with no failures has to wait")
	}
}

func TestFailureLimiterStaysBounded(t *testing.T) {
	now := time.Now()
	l := newFailureLimiter(func() time.Time { return now })
	for i := range maxTrackedAddresses {
		l.fail("old-" + strconv.Itoa(i))
	}
	// One more: none has aged out, so the least recently seen goes.
	now = now.Add(time.Second)
	l.records["old-5"].last = now.Add(-time.Hour)
	l.fail("new-1")
	if len(l.records) != maxTrackedAddresses {
		t.Errorf("tracked %d addresses, want the cap %d", len(l.records), maxTrackedAddresses)
	}
	if _, ok := l.records["old-5"]; ok {
		t.Error("the least recently seen address was kept")
	}
	// Once they age out, they are all dropped together.
	now = now.Add(failureMemory + time.Minute)
	l.fail("new-2")
	if len(l.records) != 1 {
		t.Errorf("tracked %d addresses after the rest aged out, want 1", len(l.records))
	}
}

func TestClientAddressIgnoresForwardedHeaders(t *testing.T) {
	r, _ := http.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "192.0.2.1:5555"
	r.Header.Set("X-Forwarded-For", "10.9.9.9")
	if got := clientAddress(r); got != "192.0.2.1" {
		t.Errorf("clientAddress = %q, want the connection's own address", got)
	}
	r.RemoteAddr = "no-port"
	if got := clientAddress(r); got != "no-port" {
		t.Errorf("clientAddress = %q, want the address as given", got)
	}
}

func TestSignInIsLoggedWithoutTheToken(t *testing.T) {
	var buf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	srv := newAuthServer(t, testAdminToken, "")
	serve(srv, http.MethodPost, "/api/auth/login", `{"token":"`+testAdminToken+`"}`, fromAddress("192.0.2.9:80"))
	out := buf.String()
	if !strings.Contains(out, "admin signed in") || !strings.Contains(out, "192.0.2.9") {
		t.Errorf("log = %q, want the sign-in and its address", out)
	}
	if strings.Contains(out, testAdminToken) {
		t.Error("the admin token was logged")
	}
}

func TestSessionCookieIsSecureForAnHTTPSPage(t *testing.T) {
	srv := newAuthServer(t, testAdminToken, "")
	rec := serve(srv, http.MethodPost, "/api/auth/login", `{"token":"`+testAdminToken+`"}`, func(r *http.Request) {
		r.Header.Set("Origin", "HTTPS://mm.example.com")
	})
	if c := rec.Result().Cookies(); len(c) != 1 || !c[0].Secure {
		t.Errorf("cookie %+v, want Secure for a page served over https", c)
	}
	rec = serve(srv, http.MethodPost, "/api/auth/login", `{"token":"`+testAdminToken+`"}`, func(r *http.Request) {
		r.Header.Set("Origin", "http://mm.example.com")
	})
	if c := rec.Result().Cookies(); len(c) != 1 || c[0].Secure {
		t.Errorf("cookie %+v, want it not Secure for a plain http page", c)
	}
}
