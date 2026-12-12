package app

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/internal/testutil/fakeupstream"
)

// TestRunTellsTheProxyWhetherFileOutputRuns boots the service with a chain
// whose member names one of its own middlewares on the file provider. The
// status endpoint warns about it only when ENABLE_FILE_CONFIG is off, because
// with file output on that name resolves.
func TestRunTellsTheProxyWhetherFileOutputRuns(t *testing.T) {
	tests := []struct {
		name       string
		fileOutput bool
		want       int
	}{
		{name: "file output off", want: 1},
		{name: "file output on", fileOutput: true, want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler, err := fakeupstream.Handler(fakeupstream.Options{})
			if err != nil {
				t.Fatal(err)
			}
			upstream := httptest.NewServer(handler)
			defer upstream.Close()

			cfg := testConfig(t, upstream.URL)
			cfg.EnableFileConfig = tt.fileOutput
			seedFileReferenceChain(t, cfg.DBPath)

			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			base := "http://" + listener.Addr().String()
			ctx, cancel := context.WithCancel(context.Background())
			stopped := make(chan error, 1)
			go func() { stopped <- Run(ctx, cfg, listener) }()
			defer func() {
				cancel()
				if err := <-stopped; err != nil {
					t.Errorf("Run() after cancel = %v", err)
				}
			}()

			if resp, err := http.Get(base + "/api/v1/traefik-config"); err != nil {
				t.Fatalf("GET config: %v", err)
			} else {
				resp.Body.Close()
			}
			resp, err := http.Get(base + "/api/traefik-config/status")
			if err != nil {
				t.Fatalf("GET status: %v", err)
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			var status struct {
				Warnings []struct {
					Middleware string `json:"middleware"`
					Code       string `json:"code"`
				} `json:"warnings"`
			}
			if err := json.Unmarshal(body, &status); err != nil {
				t.Fatalf("decode status %s: %v", body, err)
			}
			got := 0
			for _, w := range status.Warnings {
				if w.Code == "file_provider_reference" && w.Middleware == "edge-chain" {
					got++
				}
			}
			if got != tt.want {
				t.Errorf("file reference warnings = %d, want %d: %s", got, tt.want, body)
			}
		})
	}
}

func seedFileReferenceChain(t *testing.T, path string) {
	t.Helper()
	db, err := database.InitDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, stmt := range []string{
		`INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints)
		 VALUES ('res-1', '1-app-router', 'app.example.com', '1-app-service', 'org', 'site', 'active', 'websecure')`,
		`INSERT INTO middlewares (id, name, type, config) VALUES
		 ('edge-chain', 'Edge Chain', 'chain', '{"middlewares":["rate-limit@file"]}'),
		 ('rate-limit', 'Rate Limit', 'rateLimit', '{"average":100}')`,
		`INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES ('res-1', 'edge-chain', 100)`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
}
