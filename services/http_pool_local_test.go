package services

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
)

// restoreLocalTargets puts the local-target setting back as the other tests
// in this package expect it: allowed.
func restoreLocalTargets(t *testing.T) {
	t.Helper()
	t.Cleanup(func() { SetAllowLocalTargets(true) })
}

func TestLocalTargetsRefusedAtDialTime(t *testing.T) {
	restoreLocalTargets(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	// A fresh client, so no pooled connection from another test is reused.
	client := NewHTTPClient(DefaultHTTPClientConfig())

	SetAllowLocalTargets(false)
	refused, err := client.Get(server.URL)
	if refused != nil {
		refused.Body.Close()
	}
	if !errors.Is(err, errLocalTarget) {
		t.Fatalf("a loopback address was not refused: %v", err)
	}

	SetAllowLocalTargets(true)
	resp, err := client.Get(server.URL)
	if err != nil {
		t.Fatalf("a loopback address was refused while allowed: %v", err)
	}
	resp.Body.Close()
}

func TestRedirectToLocalAddressRefused(t *testing.T) {
	restoreLocalTargets(t)
	SetAllowLocalTargets(false)
	// The redirect target is a link-local metadata address; the dial check
	// refuses it before any connection is attempted.
	err := checkDialAddress("169.254.169.254:80")
	if !errors.Is(err, errLocalTarget) {
		t.Fatalf("the metadata address was not refused: %v", err)
	}
	for _, address := range []string{"127.0.0.1:80", "[::1]:443", "0.0.0.0:80", "[fe80::1]:80", "not-an-ip:80", "noport"} {
		if checkDialAddress(address) == nil {
			t.Errorf("%s was allowed", address)
		}
	}
	for _, address := range []string{"10.0.0.5:80", "192.168.1.2:443", "93.184.216.34:443"} {
		if err := checkDialAddress(address); err != nil {
			t.Errorf("%s was refused: %v", address, err)
		}
	}
}

func TestProxyOnThisHostIsNotChecked(t *testing.T) {
	restoreLocalTargets(t)
	t.Setenv("HTTP_PROXY", "127.0.0.1:3128")
	t.Setenv("HTTPS_PROXY", "http://proxy.local:8080")
	t.Setenv("https_proxy", "https://secure.proxy")
	t.Setenv("http_proxy", "%%bad")
	SetAllowLocalTargets(false)
	if !isProxyAddress("secure.proxy:443") {
		t.Fatal("a proxy with no port was not given its scheme's default")
	}
	t.Setenv("ALL_PROXY", "")
	if !isProxyAddress("127.0.0.1:3128") || !isProxyAddress("PROXY.local:8080") {
		t.Fatal("a configured proxy was not recognised")
	}
	if isProxyAddress("127.0.0.2:3128") || isProxyAddress("127.0.0.1:3129") || isProxyAddress("noport") {
		t.Fatal("an address that is not a proxy was taken for one")
	}

	proxyHosts.Store(nil)
	if isProxyAddress("127.0.0.1:3128") {
		t.Fatal("no proxies are configured, yet one was found")
	}
}

func TestGuardedDialUsesTheProxyExemption(t *testing.T) {
	restoreLocalTargets(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer server.Close()
	host := server.Listener.Addr().String()
	t.Setenv("HTTP_PROXY", "http://"+host)
	t.Setenv("http_proxy", "plain-host")
	SetAllowLocalTargets(false)
	if !isProxyAddress("plain-host:80") {
		t.Fatal("a proxy with no scheme was not read as http")
	}
	conn, err := guardedDialContext(t.Context(), "tcp", host)
	if err != nil {
		t.Fatalf("the proxy on this host was refused: %v", err)
	}
	conn.Close()
}

// recordingProxy answers every request itself and remembers each one, so a
// test can tell whether a request ever reached the proxy.
type recordingProxy struct {
	mu   sync.Mutex
	seen []string
}

func (p *recordingProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	p.seen = append(p.seen, r.URL.String())
	p.mu.Unlock()
	w.WriteHeader(http.StatusOK)
}

func (p *recordingProxy) requests() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.seen...)
}

func TestProxiedRequestsToLocalAddressesAreRefused(t *testing.T) {
	restoreLocalTargets(t)
	recorder := &recordingProxy{}
	proxy := httptest.NewServer(recorder)
	defer proxy.Close()
	proxyURL, _ := url.Parse(proxy.URL)
	t.Setenv("HTTP_PROXY", proxy.URL)
	SetAllowLocalTargets(false)

	client := NewHTTPClient(DefaultHTTPClientConfig())
	client.Transport.(*http.Transport).Proxy = guardedProxy(http.ProxyURL(proxyURL))

	previous := lookupIP
	t.Cleanup(func() { lookupIP = previous })
	lookupIP = func(_ context.Context, host string) ([]net.IPAddr, error) {
		switch host {
		case "metadata.example":
			return []net.IPAddr{{IP: net.ParseIP("169.254.169.254")}}, nil
		case "public.example":
			return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
		}
		return nil, errors.New("no such host")
	}

	for _, target := range []string{"http://169.254.169.254/latest/meta-data/", "http://[fe80::1%25eth0]/", "http://metadata.example/"} {
		resp, err := client.Get(target)
		if resp != nil {
			resp.Body.Close()
		}
		if !errors.Is(err, errLocalTarget) {
			t.Errorf("%s through the proxy: %v, want it refused", target, err)
		}
	}
	if seen := recorder.requests(); len(seen) != 0 {
		t.Fatalf("refused requests reached the proxy: %v", seen)
	}

	// A public destination, and a name only the proxy can resolve, still go
	// through the proxy.
	for _, target := range []string{"http://93.184.216.34/", "http://public.example/", "http://only-the-proxy-knows.internal/"} {
		resp, err := client.Get(target)
		if err != nil {
			t.Fatalf("%s through the proxy was refused: %v", target, err)
		}
		resp.Body.Close()
	}
	if seen := recorder.requests(); len(seen) != 3 {
		t.Errorf("the proxy saw %d requests, want 3: %v", len(seen), seen)
	}

	// With local targets allowed, nothing is checked.
	SetAllowLocalTargets(true)
	resp, err := client.Get("http://169.254.169.254/latest/meta-data/")
	if err != nil {
		t.Fatalf("an allowed local target was refused: %v", err)
	}
	resp.Body.Close()
}

func TestSocksProxyDefaultsToItsOwnPort(t *testing.T) {
	restoreLocalTargets(t)
	t.Setenv("HTTP_PROXY", "socks5://127.0.0.1")
	t.Setenv("HTTPS_PROXY", "socks5h://proxy.local")
	SetAllowLocalTargets(false)
	if !isProxyAddress("127.0.0.1:1080") || !isProxyAddress("proxy.local:1080") {
		t.Fatal("a SOCKS proxy with no port was not given port 1080")
	}
	if isProxyAddress("127.0.0.1:80") {
		t.Fatal("a SOCKS proxy was given the HTTP port")
	}
}

func TestZonedIPv6AddressesAreJudgedWithoutTheZone(t *testing.T) {
	restoreLocalTargets(t)
	SetAllowLocalTargets(false)
	if err := checkDialAddress("[fd00::1%eth0]:8080"); err != nil {
		t.Errorf("a zoned private address was refused: %v", err)
	}
	for _, address := range []string{"[fe80::1%eth0]:80", "[::1%lo]:80"} {
		if !errors.Is(checkDialAddress(address), errLocalTarget) {
			t.Errorf("%s was allowed", address)
		}
	}
	if parseIP("not-an-ip") != nil {
		t.Error("a name was read as an address")
	}
}
