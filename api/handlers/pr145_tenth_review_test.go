package handlers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/internal/testutil"
	"github.com/hhftechnology/middleware-manager/models"
)

const crowdsecOnFile = `[{"name":"crowdsec@file","provider":"file","type":"crowdsec","status":"enabled","plugin":{"crowdsec":{}}}]`

// TestAddingATraefikAddressLaterReachesThePluginList covers a Traefik data
// source set in Settings after the plugin list was first read: the next list
// reads Traefik too, without a restart.
func TestAddingATraefikAddressLaterReachesThePluginList(t *testing.T) {
	h := pangolinAndTraefik(t, `{"http":{"middlewares":{}}}`, nil)
	if plugin, body := crowdsecPlugin(t, h); plugin.UsageCount != 0 {
		t.Fatalf("with Traefik down, crowdsec usage = %d: %s", plugin.UsageCount, body)
	}
	running := httptest.NewServer(runningTraefik(crowdsecOnFile))
	t.Cleanup(running.Close)
	if err := h.ConfigManager.UpdateDataSource("traefik", models.DataSourceConfig{Type: models.TraefikAPI, URL: running.URL}); err != nil {
		t.Fatal(err)
	}
	if plugin, body := crowdsecPlugin(t, h); plugin.UsageCount != 1 {
		t.Errorf("after the Traefik address changed, crowdsec usage = %d, want 1: %s", plugin.UsageCount, body)
	}
}

// TestThePluginListHonoursSkipTLSVerify covers a Traefik API on a
// certificate no authority signed, which the data source says not to check.
func TestThePluginListHonoursSkipTLSVerify(t *testing.T) {
	h := pangolinAndTraefik(t, `{"http":{"middlewares":{}}}`, nil)
	selfSigned := httptest.NewTLSServer(runningTraefik(crowdsecOnFile))
	t.Cleanup(selfSigned.Close)
	if err := h.ConfigManager.UpdateDataSource("traefik", models.DataSourceConfig{Type: models.TraefikAPI, URL: selfSigned.URL, SkipTLSVerify: true}); err != nil {
		t.Fatal(err)
	}
	if plugin, body := crowdsecPlugin(t, h); plugin.UsageCount != 1 {
		t.Errorf("crowdsec usage = %d, want 1 read over the unchecked certificate: %s", plugin.UsageCount, body)
	}
}

// TestThePluginListReadsEveryPageOfTraefiksMiddlewares puts the plugin
// middleware on Traefik's second page.
func TestThePluginListReadsEveryPageOfTraefiksMiddlewares(t *testing.T) {
	var first []string
	for i := 0; i < 100; i++ {
		first = append(first, fmt.Sprintf(`{"name":"h%d@file","provider":"file","type":"headers","status":"enabled"}`, i))
	}
	paged := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/http/middlewares":
			if r.URL.Query().Get("page") == "2" {
				w.Header().Set("X-Next-Page", "1")
				_, _ = w.Write([]byte(crowdsecOnFile))
				return
			}
			w.Header().Set("X-Next-Page", "2")
			_, _ = w.Write([]byte("[" + strings.Join(first, ",") + "]"))
		case "/api/overview":
			_, _ = w.Write([]byte(`{"plugins":{"enabled":["crowdsec"]}}`))
		default:
			http.NotFound(w, r)
		}
	})
	h := pangolinAndTraefik(t, `{"http":{"middlewares":{}}}`, paged)
	if plugin, body := crowdsecPlugin(t, h); plugin.UsageCount != 1 || len(plugin.UsedBy) != 1 || plugin.UsedBy[0] != "crowdsec@file" {
		t.Errorf("crowdsec usage = %d %v, want crowdsec@file from page 2: %s", plugin.UsageCount, plugin.UsedBy, body)
	}
}

// TestARepeatRefusalSaysWhenTheEntryPointsWereRead covers a router whose
// entry points were just changed upstream: the refusal says it goes by the
// last read and to try again once the change is read.
func TestARepeatRefusalSaysWhenTheEntryPointsWereRead(t *testing.T) {
	db := testutil.NewTempDB(t)
	testutil.MustExec(t, db, `INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints)
		VALUES ('secure', 'r1', 'a.example.test', 's', 'o', 'x', 'active', 'websecure')`)
	h := NewResourceHandler(db.DB)
	h.Entrypoints = crowdsecOnWebsecure
	req, rec := testutil.NewRequest(t, http.MethodPost, "/x", strings.NewReader(`{"middleware_name":"crowdsec@file"}`))
	req.SetPathValue("id", "secure")
	h.AssignExternalMiddleware(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("repeat on websecure = %d: %s", rec.Code, rec.Body)
	}
	if body := rec.Body.String(); !strings.Contains(body, "as last read") || !strings.Contains(body, "try again") {
		t.Errorf("the refusal does not say it goes by the last read: %s", body)
	}
	// The read interval is CHECK_INTERVAL_SECONDS, which can be set, so the
	// refusal names no fixed time.
	if body := rec.Body.String(); strings.Contains(body, "seconds") {
		t.Errorf("the refusal names a fixed read interval: %s", body)
	}
}
