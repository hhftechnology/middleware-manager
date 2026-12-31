package services

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hhftechnology/middleware-manager/models"
	"software.sslmate.com/src/go-pkcs12"
)

// TestStandaloneMTLSThroughTraefik exercises the original as well as the
// copy. Use an absolute local checkout of the HHF v0.5.0 plugin, no downloads.
func TestStandaloneMTLSThroughTraefik(t *testing.T) {
	binary, plugin := os.Getenv("MM_TRAEFIK_BIN"), os.Getenv("MM_MTLS_PLUGIN_DIR")
	if binary == "" || plugin == "" {
		t.Skip("set MM_TRAEFIK_BIN and MM_MTLS_PLUGIN_DIR")
	}
	dir := t.TempDir()
	write := func(name string, contents []byte) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, contents, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	var hits atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); w.WriteHeader(http.StatusOK) }))
	defer origin.Close()
	// Use the standard local test certificate for example.com as Traefik's
	// server certificate. Verify it independently of the client CA.
	testServer := httptest.NewTLSServer(nil)
	server := testServer.TLS.Certificates[0]
	roots := x509.NewCertPool()
	roots.AddCert(testServer.Certificate())
	testServer.Close()
	key, err := x509.MarshalPKCS8PrivateKey(server.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	certPath := write("server.crt", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate[0]}))
	keyPath := write("server.key", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}))
	addr := func() string {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		return l.Addr().String()
	}
	web, api := addr(), addr()
	db := newTestDB(t)
	cm := newTestConfigManager(t)
	if err := cm.UpdateDataSource("traefik", models.DataSourceConfig{Type: models.TraefikAPI, URL: "http://" + api}); err != nil {
		t.Fatal(err)
	}
	if err := cm.SetActiveDataSource("traefik"); err != nil {
		t.Fatal(err)
	}
	cg := NewCertGenerator(db.DB)
	cg.SetCertsRoot(dir)
	if _, err := cg.GenerateCA(models.CreateCARequest{CommonName: "Test CA", ValidityDays: 30}, dir); err != nil {
		t.Fatal(err)
	}
	if err := cg.EnableMTLS(); err != nil {
		t.Fatal(err)
	}
	client, err := cg.GenerateClientCert(models.CreateClientRequest{Name: "test", ValidityDays: 3, P12Password: "test-only-passphrase"})
	if err != nil {
		t.Fatal(err)
	}
	priv, leaf, chain, err := pkcs12.DecodeChain(client.P12, "test-only-passphrase")
	if err != nil {
		t.Fatal(err)
	}
	identity := tls.Certificate{PrivateKey: priv, Certificate: [][]byte{leaf.Raw, chain[0].Raw}}
	mustExec(t, db.DB, `INSERT INTO resources (id,pangolin_router_id,host,service_id,org_id,site_id,status,entrypoints,source_type,mtls_enabled) VALUES ('r','app','example.com','origin','o','s','active','websecure','traefik',1)`)
	proxy := newProxyAt(t, db, cm, "")
	var offline atomic.Bool
	offline.Store(true)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if offline.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		cfg, err := proxy.GetMergedConfig(r.Context())
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(cfg)
	}))
	defer provider.Close()
	module := filepath.Join(dir, "plugins-local/src/github.com/hhftechnology")
	if err := os.MkdirAll(module, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(plugin, filepath.Join(module, "mtlswhitelist")); err != nil {
		t.Fatal(err)
	}
	dynamic := write("dynamic.yml", fmt.Appendf(nil, `tls:
  certificates:
    - certFile: %q
      keyFile: %q
http:
  routers:
    app:
      rule: "Host(%cexample.com%c)"
      entryPoints: [websecure]
      middlewares: [r-mtlsauth@http]
      tls:
        options: mm-mtls-verify@http
      service: origin
  services:
    origin:
      loadBalancer:
        servers:
          - url: %q
`, certPath, keyPath, '`', '`', origin.URL))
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
    filename: %q
  http:
    endpoint: %q
    pollInterval: 250ms
`, web, api, dynamic, provider.URL)
	request := func(certs ...tls.Certificate) int {
		transport := &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "example.com", Certificates: certs, MinVersion: tls.VersionTLS12}}
		c := http.Client{Transport: transport, Timeout: time.Second}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+web, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = "example.com"
		resp, err := c.Do(req)
		if err != nil {
			return 0
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("plugin-%t", enabled), func(t *testing.T) {
			offline.Store(true)
			proxy.InvalidateCache()
			conf := static
			if enabled {
				conf += `experimental:
  localPlugins:
    mtlswhitelist:
      moduleName: github.com/hhftechnology/mtlswhitelist
`
			}
			ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, binary, "--configFile="+write("traefik.yml", []byte(conf)))
			cmd.Dir = dir
			log, err := os.Create(filepath.Join(dir, "traefik.log"))
			if err != nil {
				t.Fatal(err)
			}
			defer log.Close()
			cmd.Stdout, cmd.Stderr = log, log
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				cancel()
				_ = cmd.Wait()
				if t.Failed() {
					data, _ := os.ReadFile(log.Name())
					t.Logf("Traefik: %.4000s", data)
				}
			}()
			status := func(name string) string {
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+api+"/api/http/routers/"+name, nil)
				if err != nil {
					t.Fatal(err)
				}
				resp, err := (&http.Client{Timeout: time.Second}).Do(req)
				if err != nil {
					return ""
				}
				defer resp.Body.Close()
				var router struct{ Status string }
				_ = json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&router)
				return router.Status
			}
			wait := func(want string) {
				t.Helper()
				before := hits.Load()
				for until := time.Now().Add(10 * time.Second); time.Now().Before(until); time.Sleep(100 * time.Millisecond) {
					original, copyStatus := status("app@file"), status("app-auth@http")
					if code := request(); code == 200 || hits.Load() != before {
						t.Fatalf("no-cert request reached origin while waiting for %s", want)
					}
					if original == "disabled" && want == "cold" || original == want && copyStatus == want {
						return
					}
				}
				t.Fatalf("wanted %s, got original=%s copy=%s", want, status("app@file"), status("app-auth@http"))
			}
			wait("cold")
			offline.Store(false)
			if !enabled {
				wait("disabled")
				return
			}
			wait("enabled")
			if request() != 403 || request(identity) != 200 {
				t.Fatal("expected no-cert 403, client 200")
			}
			mustExec(t, db.DB, "UPDATE resources SET mtls_refresh_interval='abc' WHERE id='r'")
			proxy.InvalidateCache()
			wait("disabled")
			if request(identity) == 200 {
				t.Fatal("invalid policy fell through to the original")
			}
			mustExec(t, db.DB, "UPDATE resources SET mtls_refresh_interval='' WHERE id='r'")
			proxy.InvalidateCache()
			wait("enabled")
			if request(identity) != 200 {
				t.Fatal("client did not recover")
			}
			if err := cg.RevokeClient(client.ID); err != nil {
				t.Fatal(err)
			}
			proxy.InvalidateCache()
			for until := time.Now().Add(10 * time.Second); time.Now().Before(until); time.Sleep(100 * time.Millisecond) {
				if request(identity) == 403 {
					return
				}
			}
			t.Fatal("revoked client was not refused")
		})
	}
}
