package services

import (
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
	"testing"
	"time"

	"github.com/hhftechnology/middleware-manager/models"
)

// Traefik applies its default TLS options to a host when two routers name it
// with different ones, whichever place the host has in the rule. The checks
// here refuse such a neighbour, so this holds them to what Traefik does.
// It needs no plugin: the TLS handshake shows whether a certificate is asked for.
func TestTraefikDropsMTLSForAHostNamedSecond(t *testing.T) {
	binary := os.Getenv("MM_TRAEFIK_BIN")
	if binary == "" {
		t.Skip("set MM_TRAEFIK_BIN")
	}
	for _, tc := range []struct {
		name, neighbour string
		asked           bool
	}{
		{"another host", "Host(`other.example.com`)", true},
		{"the protected host second", "Host(`other.example.com`) || Host(`app.example.com`)", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			free := func() string {
				l, err := net.Listen("tcp4", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				defer l.Close()
				return l.Addr().String()
			}
			web, api := free(), free()
			write := func(name, contents string) string {
				path := filepath.Join(dir, name)
				if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
					t.Fatal(err)
				}
				return path
			}
			cg := NewCertGenerator(newTestDB(t).DB)
			cg.SetCertsRoot(dir)
			if _, err := cg.GenerateCA(models.CreateCARequest{CommonName: "Test CA", ValidityDays: 30}, dir); err != nil {
				t.Fatal(err)
			}
			dynamic := write("dynamic.yml", fmt.Sprintf(`tls:
  options:
    mm-mtls-verify:
      clientAuth:
        clientAuthType: VerifyClientCertIfGiven
        caFiles: [%q]
http:
  routers:
    app:
      rule: "Host(%[2]capp.example.com%[2]c)"
      entryPoints: [websecure]
      middlewares: [r-mtlsauth]
      tls: {options: mm-mtls-verify}
      service: ping@internal
    neighbour:
      rule: %[3]q
      entryPoints: [websecure]
      tls: {}
      service: ping@internal
  middlewares:
    r-mtlsauth: {headers: {customRequestHeaders: {X-Guard: r}}}
`, filepath.Join(dir, "ca", "ca.crt"), '`', tc.neighbour))
			static := write("traefik.yml", fmt.Sprintf(`global: {checkNewVersion: false, sendAnonymousUsage: false}
entryPoints:
  websecure: {address: %q}
  traefik: {address: %q}
api: {insecure: true}
ping: {manualRouting: true}
providers: {file: {filename: %q}}
`, web, api, dynamic))
			var log strings.Builder
			cmd := exec.CommandContext(t.Context(), binary, "--configFile="+static)
			cmd.Stdout, cmd.Stderr = &log, &log
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				if t.Failed() {
					t.Logf("Traefik: %.4000s", log.String())
				}
			}()

			routers := func() []byte {
				req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+api+"/api/http/routers", nil)
				if err != nil {
					t.Fatal(err)
				}
				resp, err := (&http.Client{Timeout: time.Second}).Do(req)
				if err != nil {
					return nil
				}
				defer resp.Body.Close()
				body, _ := io.ReadAll(resp.Body)
				return body
			}
			var running []byte
			for until := time.Now().Add(15 * time.Second); !strings.Contains(string(running), "neighbour@file"); running = routers() {
				if time.Now().After(until) {
					t.Fatal("Traefik did not load the routers")
				}
				time.Sleep(100 * time.Millisecond)
			}

			asked := false
			conn, err := (&tls.Dialer{Config: &tls.Config{
				ServerName: "app.example.com", InsecureSkipVerify: true, //nolint:gosec // Traefik's own test certificate
				GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
					asked = true
					return &tls.Certificate{}, nil
				},
			}}).DialContext(t.Context(), "tcp", web)
			if err != nil {
				t.Fatal(err)
			}
			_ = conn.Close()
			if asked != tc.asked {
				t.Errorf("Traefik asked for a client certificate = %t, want %t", asked, tc.asked)
			}

			// The same routers, given to the check with the names the HTTP
			// provider would use, are refused exactly when Traefik drops the option.
			source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				var list []map[string]any
				_ = json.Unmarshal(running, &list)
				for _, router := range list {
					if router["name"] == "app@file" {
						router["tls"] = map[string]any{"options": "mm-mtls-verify@http"}
						router["middlewares"] = []string{"r-mtlsauth@http"}
					}
				}
				_ = json.NewEncoder(w).Encode(list)
			}))
			defer source.Close()
			err = CheckStandaloneMTLS(t.Context(), models.DataSourceConfig{Type: models.TraefikAPI, URL: source.URL}, "r", "app", "app.example.com", true)
			if (err == nil) != tc.asked {
				t.Errorf("CheckStandaloneMTLS() = %v while Traefik keeps the option = %t", err, tc.asked)
			}
		})
	}
}
