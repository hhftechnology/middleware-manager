package api

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hhftechnology/middleware-manager/internal/testutil"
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
	if got := TrustedProxies(nil).address(r); got != "192.0.2.1" {
		t.Errorf("clientAddress = %q, want the connection's own address", got)
	}
	r.RemoteAddr = "no-port"
	if got := TrustedProxies(nil).address(r); got != "no-port" {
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

func TestParseTrustedProxies(t *testing.T) {
	proxies, bad := ParseTrustedProxies(" 10.0.0.0/8, 192.0.2.5 ,,::ffff:198.51.100.9, fd00::/8, not-an-address, 10.1.2.3/40")
	if len(proxies) != 4 {
		t.Fatalf("understood %d entries, want 4: %v", len(proxies), proxies)
	}
	if len(bad) != 2 || bad[0] != "not-an-address" || bad[1] != "10.1.2.3/40" {
		t.Errorf("bad entries = %v", bad)
	}
	for _, want := range []string{"10.20.30.40", "192.0.2.5", "198.51.100.9", "fd12::1"} {
		if !proxies.trusts(netip.MustParseAddr(want)) {
			t.Errorf("%s is not trusted", want)
		}
	}
	if proxies.trusts(netip.MustParseAddr("192.0.2.6")) {
		t.Error("a single trusted address trusts its neighbour")
	}
	// An IPv4-mapped range is the IPv4 range it names, since addresses are
	// compared unmapped.
	for entry, want := range map[string][]string{
		"::ffff:10.0.0.2/128": {"10.0.0.2"},
		"::ffff:10.0.0.0/104": {"10.0.0.1", "10.255.0.9"},
	} {
		mapped, bad := ParseTrustedProxies(entry)
		if len(bad) != 0 || len(mapped) != 1 {
			t.Fatalf("%s: understood %v, refused %v", entry, mapped, bad)
		}
		for _, addr := range want {
			if !mapped.trusts(netip.MustParseAddr(addr)) {
				t.Errorf("%s does not trust %s", entry, addr)
			}
		}
		if mapped.trusts(netip.MustParseAddr("11.0.0.1")) {
			t.Errorf("%s trusts an address outside it", entry)
		}
	}
	if none, _ := ParseTrustedProxies(""); len(none) != 0 {
		t.Errorf("an empty list trusts %v", none)
	}
}

func TestTrustedProxyNamesTheClient(t *testing.T) {
	proxies, _ := ParseTrustedProxies("10.0.0.0/8")
	tests := []struct {
		name, remote string
		forwarded    []string
		want         string
	}{
		{"an untrusted peer's header is ignored", "203.0.113.7:1", []string{"198.51.100.1"}, "203.0.113.7"},
		{"the client the trusted proxy saw", "10.0.0.2:1", []string{"198.51.100.1"}, "198.51.100.1"},
		{"what the client wrote further left is ignored", "10.0.0.2:1", []string{"192.0.2.99, 198.51.100.1"}, "198.51.100.1"},
		{"a chain of trusted proxies is walked", "10.0.0.2:1", []string{"198.51.100.1, 10.0.0.9", "10.0.0.8"}, "198.51.100.1"},
		{"an entry with a port", "10.0.0.2:1", []string{"198.51.100.1:5555"}, "198.51.100.1"},
		{"an IPv6 entry with a port", "10.0.0.2:1", []string{"[2001:db8::1]:5555"}, "2001:db8::1"},
		{"no header leaves the proxy's own address", "10.0.0.2:1", nil, "10.0.0.2"},
		{"only trusted hops gives the furthest", "10.0.0.2:1", []string{"10.0.0.7, 10.0.0.9"}, "10.0.0.7"},
		{"garbage stops the walk at the nearest trusted hop", "10.0.0.2:1", []string{"198.51.100.1, junk, 10.0.0.9"}, "10.0.0.9"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, _ := http.NewRequest(http.MethodGet, "/", nil)
			r.RemoteAddr = tt.remote
			for _, value := range tt.forwarded {
				r.Header.Add("X-Forwarded-For", value)
			}
			if got := proxies.address(r); got != tt.want {
				t.Errorf("address = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestClientsBehindAProxyAreHeldBackApart covers a service behind a reverse
// proxy: one client's wrong tokens hold back that client, not every client
// the proxy carries.
func TestClientsBehindAProxyAreHeldBackApart(t *testing.T) {
	proxies, _ := ParseTrustedProxies("10.0.0.2")
	srv := NewServer(testutil.NewTempDB(t), ServerConfig{Port: "0", AdminToken: testAdminToken, TrustedProxies: proxies},
		testutil.NewTestConfigManager(t), filepath.Join(t.TempDir(), "traefik.yml"))
	srv.auth.delay = 0
	via := func(client string) func(*http.Request) {
		return func(r *http.Request) {
			r.RemoteAddr = "10.0.0.2:4000"
			r.Header.Set("X-Forwarded-For", client)
		}
	}
	for range freeFailures + 1 {
		serve(srv, http.MethodPost, "/api/auth/login", `{"token":"wrong-token-0123456789"}`, via("203.0.113.7"))
	}
	if rec := serve(srv, http.MethodPost, "/api/auth/login", `{"token":"`+testAdminToken+`"}`, via("203.0.113.7")); rec.Code != http.StatusTooManyRequests {
		t.Errorf("the guessing client = %d, want 429", rec.Code)
	}
	if rec := serve(srv, http.MethodPost, "/api/auth/login", `{"token":"`+testAdminToken+`"}`, via("198.51.100.2")); rec.Code != http.StatusOK {
		t.Errorf("another client behind the same proxy = %d, want 200", rec.Code)
	}
}
