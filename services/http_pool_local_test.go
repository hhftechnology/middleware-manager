package services

import (
	"errors"
	"net/http"
	"net/http/httptest"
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
