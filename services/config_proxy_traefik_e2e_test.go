package services

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestForwardAuthThroughTraefik exercises the generated HTTP provider against
// the real Traefik binary. The upstream topology and authorization decisions
// are local, deterministic fixtures, not running Pangolin or Anubis instances.
func TestForwardAuthThroughTraefik(t *testing.T) {
	binary := os.Getenv("MM_TRAEFIK_BIN")
	if binary == "" {
		t.Skip("set MM_TRAEFIK_BIN to a real Traefik executable")
	}

	var webBeforeHits, webAfterHits atomic.Int64
	origin := func(marker string, hits *atomic.Int64) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if hits != nil {
				hits.Add(1)
			}
			_, _ = io.WriteString(w, marker)
		}))
	}
	a, b, api := origin("web-before", &webBeforeHits), origin("web-after", &webAfterHits), origin("sibling-api", nil)
	defer a.Close()
	defer b.Close()
	defer api.Close()
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Integration-Client") == "approved-test-client" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Location", "/challenge-fixture")
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	defer auth.Close()

	var replaced atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		webID, webURL := "1-fixture-router-auth", a.URL
		if replaced.Load() {
			webID, webURL = "1-fixture-router", b.URL
		}
		router := func(path, service string) map[string]any {
			return map[string]any{
				"rule":        "Host(\x60app.example.test\x60) && PathPrefix(\x60" + path + "\x60)",
				"entryPoints": []string{"test"}, "service": service,
			}
		}
		service := func(url string) map[string]any {
			return map[string]any{"loadBalancer": map[string]any{"servers": []map[string]string{{"url": url}}}}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"http": map[string]any{
			"routers":  map[string]any{webID: router("/web/", "web"), "2-fixture-router": router("/api/", "api")},
			"services": map[string]any{"web": service(webURL), "api": service(api.URL)},
		}})
	}))
	defer upstream.Close()

	db := newTestDB(t)
	for _, stmt := range []string{
		"INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints) VALUES ('web-resource', '1-fixture-router-auth', 'app.example.test', 'web', 'org', 'site', 'active', 'test')",
		"INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints) VALUES ('api-resource', '2-fixture-router-auth', 'app.example.test', 'api', 'org', 'site', 'active', 'test')",
		fmt.Sprintf("INSERT INTO middlewares (id, name, type, config) VALUES ('test-auth', 'Test auth', 'forwardAuth', '{\"address\":%q,\"trustForwardHeader\":false}')", auth.URL),
		"INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES ('web-resource', 'test-auth', 100)",
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	proxy := newProxyAt(t, db, newTestConfigManager(t), upstream.URL)
	proxy.httpClient = upstream.Client()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		config, err := proxy.GetMergedConfig(r.Context())
		if err != nil {
			http.Error(w, "configuration unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(config)
	}))
	defer provider.Close()

	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	configPath := filepath.Join(t.TempDir(), "traefik.yml")
	if err := os.WriteFile(configPath, []byte(fmt.Sprintf("global:\n  checkNewVersion: false\n  sendAnonymousUsage: false\nentryPoints:\n  test:\n    address: %q\nproviders:\n  providersThrottleDuration: 0s\n  http:\n    endpoint: %q\n    pollInterval: 250ms\n", addr, provider.URL)), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	logPath := filepath.Join(t.TempDir(), "traefik.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer logFile.Close()
	cmd := exec.CommandContext(ctx, binary, "--configFile="+configPath)
	cmd.Stdout, cmd.Stderr = logFile, logFile
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cancel()
		_ = cmd.Wait()
		if t.Failed() {
			logBytes, _ := os.ReadFile(logPath)
			t.Logf("Traefik log: %s", logBytes)
		}
	}()

	client := &http.Client{
		Timeout:       time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	request := func(path string, approved bool) (int, string, string, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+path, nil)
		if err != nil {
			return 0, "", "", err
		}
		req.Host = "app.example.test"
		if approved {
			req.Header.Set("X-Integration-Client", "approved-test-client")
		}
		resp, err := client.Do(req)
		if err != nil {
			return 0, "", "", err
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return resp.StatusCode, strings.TrimSpace(string(body)), resp.Header.Get("Location"), err
	}
	checkScope := func() {
		t.Helper()
		hits := webBeforeHits.Load() + webAfterHits.Load()
		if code, _, location, err := request("/web/page", false); err != nil || code != http.StatusTemporaryRedirect || !strings.HasSuffix(location, "/challenge-fixture") {
			t.Fatalf("protected route: status %d, redirect %q, error %v", code, location, err)
		}
		if code, body, _, err := request("/api/data", false); err != nil || code != http.StatusOK || body != "sibling-api" {
			t.Fatalf("same-host sibling: status %d, body %q, error %v", code, body, err)
		}
		if webBeforeHits.Load()+webAfterHits.Load() != hits {
			t.Fatal("an unauthenticated probe reached the protected origin")
		}
	}
	awaitWeb := func(want string, continuous bool) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if continuous {
				checkScope()
			}
			if code, body, _, err := request("/web/page", true); err == nil && code == http.StatusOK && body == want {
				return
			}
			time.Sleep(40 * time.Millisecond)
		}
		t.Fatalf("Traefik did not deliver %q", want)
	}
	awaitWeb("web-before", false)
	checkScope()
	replaced.Store(true)
	proxy.InvalidateCache()
	awaitWeb("web-after", true)
	checkScope()
	t.Log("real Traefik kept ForwardAuth on the renamed browser route and off its same-host API sibling")
}
