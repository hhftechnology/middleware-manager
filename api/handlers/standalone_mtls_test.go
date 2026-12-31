package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/internal/testutil"
	"github.com/hhftechnology/middleware-manager/models"
)

func TestStandaloneMTLSToggleRequiresOrigin(t *testing.T) {
	for _, tc := range []struct {
		name, tls, chain string
		enabled, want    int
	}{
		{"missing middleware", "mm-mtls-verify@http", "auth@file", 0, 409},
		{"wrong option", "default", "r-mtlsauth@http", 0, 409},
		{"guarded", "mm-mtls-verify@http", "r-mtlsauth@http", 0, 200},
		{"still referenced", "mm-mtls-verify@http", "r-mtlsauth@http", 1, 409},
		{"removed", "default", "auth@file", 1, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testutil.NewTempDB(t)
			testutil.MustExec(t, db, `UPDATE mtls_config SET enabled=1,ca_cert_path='/ca.crt' WHERE id=1`)
			testutil.MustExec(t, db, `INSERT INTO resources(id,pangolin_router_id,host,service_id,org_id,site_id,status,source_type,mtls_enabled) VALUES ('r','app','app.test','svc','o','s','active','traefik',?)`, tc.enabled)
			origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, `[{"name":"app@file","provider":"file","rule":"Host(\u0060app.test\u0060)","tls":{"options":%q},"middlewares":[%q]}]`, tc.tls, tc.chain)
			}))
			defer origin.Close()
			sources := fakeSources{active: models.DataSourceConfig{Type: models.TraefikAPI, URL: origin.URL}}
			h := NewConfigHandler(db.DB)
			h.Sources = sources
			req, rec := testutil.NewRequest(t, http.MethodPut, "/", strings.NewReader(fmt.Sprintf(`{"mtls_enabled":%t}`, tc.enabled == 0)))
			req.SetPathValue("id", "r")
			h.UpdateMTLSConfig(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("got %d: %s", rec.Code, rec.Body)
			}
			if tc.want == 409 {
				var current int
				if err := db.QueryRow("SELECT mtls_enabled FROM resources WHERE id='r'").Scan(&current); err != nil || current != tc.enabled || !strings.Contains(rec.Body.String(), "r-mtlsauth@http") {
					t.Fatalf("refusal lost policy or instructions: %v %d %s", err, current, rec.Body)
				}
			}
			if tc.enabled == 1 {
				global := NewMTLSHandler(db.DB)
				global.Sources = sources
				req, rec = testutil.NewRequest(t, http.MethodPost, "/", nil)
				global.DisableMTLS(rec, req)
				if rec.Code != tc.want {
					t.Fatalf("global got %d: %s", rec.Code, rec.Body)
				}
			}
		})
	}
}

type brokenSources struct{ fakeSources }

func (brokenSources) GetActiveDataSourceConfig() (models.DataSourceConfig, error) {
	return models.DataSourceConfig{}, errors.New("no active source")
}

// A toggle whose safety cannot be checked is refused, whatever could not be read.
func TestStandaloneMTLSToggleUnverifiable(t *testing.T) {
	db := testutil.NewTempDB(t)
	h := NewConfigHandler(db.DB)
	check := func(sources DataSources, want int) {
		t.Helper()
		h.Sources = sources
		req, rec := testutil.NewRequest(t, http.MethodPut, "/", nil)
		allowed := h.checkStandaloneMTLS(rec, req, "missing", true)
		if allowed != (want == http.StatusOK) || !allowed && rec.Code != want {
			t.Errorf("allowed=%t status=%d, want %d", allowed, rec.Code, want)
		}
	}
	check(brokenSources{}, http.StatusServiceUnavailable)
	check(fakeSources{active: models.DataSourceConfig{Type: models.TraefikAPI}}, http.StatusInternalServerError)
	check(fakeSources{active: models.DataSourceConfig{Type: models.PangolinAPI}}, http.StatusOK)
}
