package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/hhftechnology/middleware-manager/internal/testutil"
)

// TestServerWarnsAboutFileReferencesOnlyWithoutFileOutput checks that the
// server tells its proxy whether file output runs: a chain member written as
// "<one of ours>@file" is reported on the status endpoint only when it is off.
func TestServerWarnsAboutFileReferencesOnlyWithoutFileOutput(t *testing.T) {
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
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"http":{"routers":{"router-1":{"rule":"Host(` + "`app.example.com`" + `)","service":"app-svc"}},` +
					`"services":{"app-svc":{"loadBalancer":{"servers":[{"url":"http://10.0.0.1"}]}}}}}`))
			}))
			defer upstream.Close()

			db := testutil.NewTempDB(t)
			testutil.MustExec(t, db, `INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints)
				VALUES ('res-1', 'router-1', 'app.example.com', 'app-svc', 'org', 'site', 'active', 'websecure')`)
			testutil.MustExec(t, db, `INSERT INTO middlewares (id, name, type, config) VALUES
				('edge-chain', 'Edge Chain', 'chain', '{"middlewares":["rate-limit@file"]}'),
				('rate-limit', 'Rate Limit', 'rateLimit', '{"average":100}')`)
			testutil.MustExec(t, db, `INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES ('res-1', 'edge-chain', 100)`)

			srv := NewServer(db, ServerConfig{Port: "0", PangolinURL: upstream.URL, FileConfigEnabled: tt.fileOutput},
				testutil.NewTestConfigManagerAt(t, upstream.URL), filepath.Join(t.TempDir(), "traefik.yml"))

			for _, path := range []string{"/api/v1/traefik-config", "/api/traefik-config/status"} {
				rec := httptest.NewRecorder()
				srv.router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
				if rec.Code != http.StatusOK {
					t.Fatalf("GET %s = %d: %s", path, rec.Code, rec.Body.String())
				}
				if path != "/api/traefik-config/status" {
					continue
				}
				var body struct {
					Warnings []struct {
						Middleware string `json:"middleware"`
						Code       string `json:"code"`
					} `json:"warnings"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
					t.Fatalf("decode status: %v", err)
				}
				got := 0
				for _, w := range body.Warnings {
					if w.Code == "file_provider_reference" && w.Middleware == "edge-chain" {
						got++
					}
				}
				if got != tt.want {
					t.Errorf("file reference warnings = %d, want %d: %s", got, tt.want, rec.Body.String())
				}
			}
		})
	}
}
