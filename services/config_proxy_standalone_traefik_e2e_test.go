package services

import (
	"context"
	"crypto/tls"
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

	"github.com/hhftechnology/middleware-manager/models"
)

// TestStandaloneCopyThroughTraefik serves a standalone copy to the real
// Traefik binary and checks that Traefik loads it and routes through it.
// Traefik runs two routers of its own from its file provider: one on TLS with
// a middleware of its own, which a resource here gives a ForwardAuth, and an
// unassigned control. The copy must appear in Traefik's API as enabled, the
// HTTP provider must not have refused the configuration, an unapproved request
// must stop at ForwardAuth without reaching the origin, and the control must be
// unchanged. Manager's own JSON is not taken as proof that Traefik loaded it.
func TestStandaloneCopyThroughTraefik(t *testing.T) {
	binary := os.Getenv("MM_TRAEFIK_BIN")
	if binary == "" {
		t.Skip("set MM_TRAEFIK_BIN to a real Traefik executable")
	}

	var originHits atomic.Int64
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		originHits.Add(1)
		_, _ = io.WriteString(w, "origin:"+r.Host)
	}))
	defer origin.Close()
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Integration-Client") == "approved-test-client" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer auth.Close()

	freeAddr := func() string {
		t.Helper()
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := l.Addr().String()
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
		return addr
	}
	webAddr, apiAddr := freeAddr(), freeAddr()

	// The routers Traefik runs from its own file provider.
	dir := t.TempDir()
	dynamicDir := filepath.Join(dir, "dynamic")
	if err := os.Mkdir(dynamicDir, 0o700); err != nil {
		t.Fatal(err)
	}
	routers := fmt.Sprintf(`http:
  routers:
    app:
      rule: "Host(%[1]capp.example.test%[1]c)"
      entryPoints: [websecure]
      middlewares: [own-header]
      service: origin
      tls: {}
    control:
      rule: "Host(%[1]ccontrol.example.test%[1]c)"
      entryPoints: [websecure]
      service: origin
      tls: {}
  middlewares:
    own-header:
      headers:
        customResponseHeaders:
          X-Original-Middleware: kept
  services:
    origin:
      loadBalancer:
        servers:
          - url: %[2]q
`, '`', origin.URL)
	if err := os.WriteFile(filepath.Join(dynamicDir, "routers.yml"), []byte(routers), 0o600); err != nil {
		t.Fatal(err)
	}

	// This service, reading that Traefik's API as its standalone source.
	db := newTestDB(t)
	cm := newTestConfigManager(t)
	if err := cm.UpdateDataSource("traefik", models.DataSourceConfig{Type: models.TraefikAPI, URL: "http://" + apiAddr}); err != nil {
		t.Fatal(err)
	}
	if err := cm.SetActiveDataSource("traefik"); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		"INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints, source_type) VALUES ('app-resource', 'app', 'app.example.test', 'origin', 'unknown', 'unknown', 'active', 'websecure', 'traefik')",
		"INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints, source_type) VALUES ('control-resource', 'control', 'control.example.test', 'origin', 'unknown', 'unknown', 'active', 'websecure', 'traefik')",
		fmt.Sprintf("INSERT INTO middlewares (id, name, type, config) VALUES ('test-auth', 'Test auth', 'forwardAuth', '{\"address\":%q,\"trustForwardHeader\":false}')", auth.URL),
		"INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES ('app-resource', 'test-auth', 100)",
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	proxy := newProxyAt(t, db, cm, "")
	var served atomic.Int64
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		config, err := proxy.GetMergedConfig(r.Context())
		if err != nil {
			http.Error(w, "configuration unavailable", http.StatusServiceUnavailable)
			return
		}
		served.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(config)
	}))
	defer provider.Close()

	configPath := filepath.Join(dir, "traefik.yml")
	static := fmt.Sprintf(`global:
  checkNewVersion: false
  sendAnonymousUsage: false
entryPoints:
  websecure:
    address: %q
  traefik:
    address: %q
api:
  insecure: true
providers:
  providersThrottleDuration: 0s
  file:
    directory: %q
  http:
    endpoint: %q
    pollInterval: 250ms
`, webAddr, apiAddr, dynamicDir, provider.URL)
	if err := os.WriteFile(configPath, []byte(static), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	logPath := filepath.Join(dir, "traefik.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer logFile.Close()
	cmd := exec.CommandContext(ctx, binary, "--configFile="+configPath)
	cmd.Stdout, cmd.Stderr = logFile, logFile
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

	apiClient := &http.Client{Timeout: time.Second}
	loaded := func() (map[string]interface{}, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+apiAddr+"/api/http/routers/app-auth@http", nil)
		if err != nil {
			return nil, err
		}
		resp, err := apiClient.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("status %d", resp.StatusCode)
		}
		var router map[string]interface{}
		return router, json.NewDecoder(resp.Body).Decode(&router)
	}

	// Traefik's own view is the proof: the copy is in its API and enabled.
	var router map[string]interface{}
	deadline := time.Now().Add(20 * time.Second)
	for {
		router, err = loaded()
		if err == nil && router["status"] == "enabled" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("Traefik never ran app-auth@http as enabled (served %d configurations): router %v, error %v", served.Load(), router, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	wantMiddlewares := []interface{}{"test-auth@http", "own-header@file"}
	if got, _ := router["middlewares"].([]interface{}); fmt.Sprint(got) != fmt.Sprint(wantMiddlewares) {
		t.Errorf("Traefik runs the copy with middlewares %v, want %v", got, wantMiddlewares)
	}
	if got := router["service"]; got != "origin@file" {
		t.Errorf("Traefik runs the copy with service %v, want origin@file", got)
	}
	if tlsConfig, _ := router["tls"].(map[string]interface{}); tlsConfig == nil || tlsConfig["options"] != "default" {
		t.Errorf("Traefik runs the copy with tls %v, want Traefik's default options", router["tls"])
	}
	if priority, _ := router["priority"].(float64); priority <= float64(len("Host(`app.example.test`)")) {
		t.Errorf("Traefik runs the copy at priority %v, not above the original", router["priority"])
	}
	if logBytes, _ := os.ReadFile(logPath); strings.Contains(string(logBytes), "cannot decode configuration data") {
		t.Errorf("Traefik refused a configuration from the HTTP provider")
	}

	client := &http.Client{
		Timeout: 2 * time.Second,
		Transport: &http.Transport{
			// Traefik presents the certificate it generates for itself; the
			// test is about routing, not about that certificate.
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // local Traefik's self-generated certificate
		},
	}
	defer client.CloseIdleConnections()
	request := func(host string, approved bool) (int, string, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+webAddr+"/", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = host
		if approved {
			req.Header.Set("X-Integration-Client", "approved-test-client")
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("request to %s: %v", host, err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return resp.StatusCode, strings.TrimSpace(string(body)), resp.Header.Get("X-Original-Middleware")
	}

	before := originHits.Load()
	if code, _, _ := request("app.example.test", false); code != http.StatusUnauthorized {
		t.Errorf("unapproved request to the assigned host: status %d, want 401 from ForwardAuth", code)
	}
	if originHits.Load() != before {
		t.Error("an unapproved request reached the origin")
	}
	if code, body, header := request("app.example.test", true); code != http.StatusOK || body != "origin:app.example.test" || header != "kept" {
		t.Errorf("approved request: status %d, body %q, original middleware header %q", code, body, header)
	}
	if code, body, _ := request("control.example.test", false); code != http.StatusOK || body != "origin:control.example.test" {
		t.Errorf("unassigned control: status %d, body %q, want the origin unchanged", code, body)
	}
}
