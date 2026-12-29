package api_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hhftechnology/middleware-manager/app"
)

// The fixtures are Pangolin 1.28.3's real /api/v1/traefik-config answers for
// a lab with 16 HTTPS resources and 4 browser gateways (SSH, VNC, RDP, SSH),
// captured from the fosrl/pangolin:1.28.3 image with the gateway trust headers
// redacted. They reproduce the reported 20 resources in Pangolin and 28 rows
// in Middleware Manager.
const (
	pangolin20Resources = "../services/testdata/pangolin-1.28.3-20-resources.json"
	pangolinMaintenance = "../services/testdata/pangolin-1.28.3-gateway17-maintenance.json"
)

// listedResource is the part of /api/resources this test reads.
type listedResource struct {
	ID               string `json:"id"`
	PangolinRouterID string `json:"pangolin_router_id"`
	Host             string `json:"host"`
	Status           string `json:"status"`
	Middlewares      string `json:"middlewares"`
	GroupKey         string `json:"group_key"`
	GroupKind        string `json:"group_kind"`
	GroupRole        string `json:"group_role"`
}

// gatewayManager is a running manager whose Pangolin serves whichever fixture
// pangolin points at.
type gatewayManager struct {
	base     string
	pangolin *atomic.Pointer[[]byte]
}

func startGatewayManager(t *testing.T, fixture string) *gatewayManager {
	t.Helper()
	var body atomic.Pointer[[]byte]
	data := readFixture(t, fixture)
	body.Store(&data)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/traefik-config" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(*body.Load())
	}))
	t.Cleanup(upstream.Close)

	dir := t.TempDir()
	settings := map[string]string{
		"DB_PATH":                    filepath.Join(dir, "mm.db"),
		"CONFIG_DIR":                 filepath.Join(dir, "config"),
		"TRAEFIK_CONF_DIR":           filepath.Join(dir, "conf"),
		"UI_PATH":                    filepath.Join(dir, "ui"),
		"MTLS_CERTS_ROOT":            filepath.Join(dir, "mtls"),
		"TRAEFIK_STATIC_CONFIG_PATH": filepath.Join(dir, "traefik.yml"),
		"PANGOLIN_API_URL":           upstream.URL + "/api/v1",
		"TRAEFIK_API_URL":            upstream.URL,
		"ACTIVE_DATA_SOURCE":         "pangolin",
		"ALLOW_LOCAL_DATA_SOURCES":   "true",
		"CHECK_INTERVAL_SECONDS":     "1",
		"LOG_LEVEL":                  "error",
		"ADMIN_TOKEN":                integrationAdminToken,
	}
	cfg := app.LoadConfig(func(key string) (string, bool) {
		v, ok := settings[key]
		return v, ok
	}, false)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	go func() { stopped <- app.Run(ctx, cfg, listener) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-stopped:
			if err != nil {
				t.Errorf("Run() after cancel = %v", err)
			}
		case <-time.After(30 * time.Second):
			t.Error("Run() did not return after cancel")
		}
	})
	return &gatewayManager{base: "http://" + listener.Addr().String(), pangolin: &body}
}

func readFixture(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func (m *gatewayManager) serve(t *testing.T, fixture string) {
	t.Helper()
	data := readFixture(t, fixture)
	m.pangolin.Store(&data)
}

func (m *gatewayManager) resources(t *testing.T, status string) []listedResource {
	t.Helper()
	got := do(t, http.MethodGet, m.base+"/api/resources?status="+status, "")
	if got.status != http.StatusOK {
		t.Fatalf("GET /api/resources = %d: %s", got.status, got.data)
	}
	var list []listedResource
	if err := json.Unmarshal(got.data, &list); err != nil {
		t.Fatal(err)
	}
	return list
}

// waitFor polls the active list until ok accepts it.
func (m *gatewayManager) waitFor(t *testing.T, what string, ok func([]listedResource) bool) []listedResource {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	var last []listedResource
	for time.Now().Before(deadline) {
		last = m.resources(t, "active")
		if ok(last) {
			return last
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s; last list had %d rows", what, len(last))
	return nil
}

// logicalKey is the logical resource a row belongs to: its gateway, or itself.
func logicalKey(r listedResource) string {
	if r.GroupKey != "" {
		return r.GroupKey
	}
	return r.ID
}

func routerIDs(list []listedResource) []string {
	ids := make([]string, 0, len(list))
	for _, r := range list {
		ids = append(ids, r.PangolinRouterID)
	}
	slices.Sort(ids)
	return ids
}

// TestGatewayRoutersAreOneLogicalResource is the regression for the report of
// 20 resources in Pangolin and 28 in Middleware Manager. Every router keeps
// its own stored resource (28 identities), and the list says which of them
// make up one browser gateway, so there are 20 logical resources.
func TestGatewayRoutersAreOneLogicalResource(t *testing.T) {
	m := startGatewayManager(t, pangolin20Resources)
	list := m.waitFor(t, "the first import", func(l []listedResource) bool { return len(l) == 28 })

	var want []string
	for i := 1; i <= 16; i++ {
		want = append(want, strconv.Itoa(i)+"-App-"+strconv.Itoa(i)+"-router-auth")
	}
	for _, gw := range []struct{ id, proto string }{{"17", "ssh"}, {"18", "vnc"}, {"19", "rdp"}, {"20", "ssh"}} {
		for _, role := range []string{"ui", "assets", gw.proto} {
			want = append(want, "bg-r"+gw.id+"-"+role+"-router-auth")
		}
	}
	slices.Sort(want)
	if got := routerIDs(list); !reflect.DeepEqual(got, want) {
		t.Fatalf("router identities:\n got %v\nwant %v", got, want)
	}

	logical := map[string][]listedResource{}
	for _, r := range list {
		logical[logicalKey(r)] = append(logical[logicalKey(r)], r)
	}
	if len(logical) != 20 {
		t.Fatalf("logical resources = %d, want 20 (one per Pangolin resource)", len(logical))
	}
	for _, gw := range []struct{ id, proto, host string }{
		{"17", "ssh", "gw17.lab.test"}, {"18", "vnc", "gw18.lab.test"},
		{"19", "rdp", "gw19.lab.test"}, {"20", "ssh", "gw20.lab.test"},
	} {
		children := logical["pangolin:browser-gateway:"+gw.id]
		roles := map[string]string{}
		for _, c := range children {
			if c.GroupKind != "browser_gateway" || c.Host != gw.host {
				t.Errorf("gateway %s child %s: kind %q host %q", gw.id, c.PangolinRouterID, c.GroupKind, c.Host)
			}
			roles[c.GroupRole] = c.PangolinRouterID
		}
		wantRoles := map[string]string{
			"ui":     "bg-r" + gw.id + "-ui-router-auth",
			"assets": "bg-r" + gw.id + "-assets-router-auth",
			gw.proto: "bg-r" + gw.id + "-" + gw.proto + "-router-auth",
		}
		if !reflect.DeepEqual(roles, wantRoles) {
			t.Errorf("gateway %s roles = %v, want %v", gw.id, roles, wantRoles)
		}
	}
	for _, r := range list {
		if r.GroupKey == "" && (r.GroupKind != "" || r.GroupRole != "") {
			t.Errorf("%s: kind %q role %q without a group", r.PangolinRouterID, r.GroupKind, r.GroupRole)
		}
	}

	// A single resource answers with its group too.
	ssh := logical["pangolin:browser-gateway:17"]
	for _, c := range ssh {
		got := do(t, http.MethodGet, m.base+"/api/resources/"+c.ID, "")
		var one listedResource
		if err := json.Unmarshal(got.data, &one); err != nil || one.GroupKey != c.GroupKey || one.GroupRole != c.GroupRole {
			t.Errorf("GET /api/resources/%s group = %+v, %v; want %q/%q", c.ID, one, err, c.GroupKey, c.GroupRole)
		}
	}
}

// Grouping is a view: what Traefik is served is still Pangolin's routers,
// every one of them, unchanged, while nothing is assigned.
func TestGatewayGroupingLeavesServedRoutersUnchanged(t *testing.T) {
	m := startGatewayManager(t, pangolin20Resources)
	m.waitFor(t, "the first import", func(l []listedResource) bool { return len(l) == 28 })

	var pangolin, served struct {
		HTTP struct {
			Routers map[string]any `json:"routers"`
		} `json:"http"`
	}
	if err := json.Unmarshal(readFixture(t, pangolin20Resources), &pangolin); err != nil {
		t.Fatal(err)
	}
	got := do(t, http.MethodGet, m.base+"/api/v1/traefik-config", "")
	if got.status != http.StatusOK {
		t.Fatalf("GET /api/v1/traefik-config = %d: %s", got.status, got.data)
	}
	if err := json.Unmarshal(got.data, &served); err != nil {
		t.Fatal(err)
	}
	if len(served.HTTP.Routers) != 48 || !reflect.DeepEqual(served.HTTP.Routers, pangolin.HTTP.Routers) {
		t.Fatalf("served %d routers; want Pangolin's 48 unchanged", len(served.HTTP.Routers))
	}
}

// A middleware assigned to one router of a gateway reaches that router only.
// Grouping never copies it to the gateway's other routers.
func TestGatewayChildAssignmentStaysOnThatRouter(t *testing.T) {
	m := startGatewayManager(t, pangolin20Resources)
	list := m.waitFor(t, "the first import", func(l []listedResource) bool { return len(l) == 28 })
	var sshID string
	for _, r := range list {
		if r.PangolinRouterID == "bg-r17-ssh-router-auth" {
			sshID = r.ID
		}
	}
	if got := do(t, http.MethodPost, m.base+"/api/resources/"+sshID+"/middlewares",
		`{"middleware_id":"rate-limit","priority":100}`); got.status != http.StatusOK && got.status != http.StatusCreated {
		t.Fatalf("assign = %d: %s", got.status, got.data)
	}
	var served struct {
		HTTP struct {
			Routers map[string]struct {
				Middlewares []string `json:"middlewares"`
			} `json:"routers"`
		} `json:"http"`
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		got := do(t, http.MethodGet, m.base+"/api/v1/traefik-config", "")
		if err := json.Unmarshal(got.data, &served); err != nil {
			t.Fatal(err)
		}
		if slices.Contains(served.HTTP.Routers["bg-r17-ssh-router"].Middlewares, "rate-limit") || time.Now().After(deadline) {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if mw := served.HTTP.Routers["bg-r17-ssh-router"].Middlewares; !slices.Contains(mw, "rate-limit") {
		t.Fatalf("SSH router middlewares = %v, want rate-limit", mw)
	}
	for _, router := range []string{"bg-r17-ui-router", "bg-r17-assets-router", "bg-r20-ssh-router"} {
		if mw := served.HTTP.Routers[router].Middlewares; slices.Contains(mw, "rate-limit") {
			t.Errorf("%s middlewares = %v; the assignment spread beyond the router it was made on", router, mw)
		}
	}
}

// servedRouters reads the routers the manager serves to Traefik.
func (m *gatewayManager) servedRouters(t *testing.T) map[string]struct {
	Middlewares []string `json:"middlewares"`
} {
	t.Helper()
	got := do(t, http.MethodGet, m.base+"/api/v1/traefik-config", "")
	if got.status != http.StatusOK {
		t.Fatalf("GET /api/v1/traefik-config = %d: %s", got.status, got.data)
	}
	var served struct {
		HTTP struct {
			Routers map[string]struct {
				Middlewares []string `json:"middlewares"`
			} `json:"routers"`
		} `json:"http"`
	}
	if err := json.Unmarshal(got.data, &served); err != nil {
		t.Fatal(err)
	}
	return served.HTTP.Routers
}

// waitServed polls the served routers until ok accepts them.
func (m *gatewayManager) waitServed(t *testing.T, what string, ok func(map[string]struct {
	Middlewares []string `json:"middlewares"`
}) bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if ok(m.servedRouters(t)) {
			return
		}
		do(t, http.MethodPost, m.base+"/api/traefik-config/invalidate", "")
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for the served configuration to show %s", what)
}

// A gateway with a middleware on one of its routers enters and leaves
// Pangolin's maintenance mode. While in maintenance Pangolin replaces the
// page, assets and protocol routers with two maintenance routers on the same
// host. The maintenance page must reach Traefik, the protected router's
// assignment must be kept, and it must apply again once the gateway is back.
func TestGatewayMaintenanceKeepsAssignmentsAndServesPangolin(t *testing.T) {
	m := startGatewayManager(t, pangolin20Resources)
	list := m.waitFor(t, "the first import", func(l []listedResource) bool { return len(l) == 28 })
	var uiID string
	for _, r := range list {
		if r.PangolinRouterID == "bg-r17-ui-router-auth" {
			uiID = r.ID
		}
	}
	if got := do(t, http.MethodPost, m.base+"/api/resources/"+uiID+"/middlewares",
		`{"middleware_id":"rate-limit","priority":100}`); got.status >= 300 {
		t.Fatalf("assign = %d: %s", got.status, got.data)
	}
	m.waitServed(t, "the assignment", func(r map[string]struct {
		Middlewares []string `json:"middlewares"`
	}) bool {
		return slices.Contains(r["bg-r17-ui-router"].Middlewares, "rate-limit")
	})

	m.serve(t, pangolinMaintenance)
	m.waitServed(t, "Pangolin's maintenance routers", func(r map[string]struct {
		Middlewares []string `json:"middlewares"`
	}) bool {
		_, maintenance := r["bg-r17-maintenance-router"]
		_, ui := r["bg-r17-ui-router"]
		return maintenance && !ui
	})
	active := m.waitFor(t, "the maintenance routers", func(l []listedResource) bool {
		roles := map[string]bool{}
		for _, r := range l {
			if r.GroupKey == "pangolin:browser-gateway:17" {
				roles[r.GroupRole] = true
			}
		}
		return reflect.DeepEqual(roles, map[string]bool{"maintenance": true, "maintenance_assets": true})
	})
	if n := len(active); n != 27 {
		t.Errorf("active rows in maintenance = %d, want 27 (25 untouched + 2 maintenance)", n)
	}
	var kept bool
	for _, r := range m.resources(t, "disabled") {
		if r.ID == uiID && r.Middlewares != "" {
			kept = true
		}
	}
	if !kept {
		t.Error("the gateway page router's assignment was not kept while it is in maintenance")
	}

	// Pangolin leaves maintenance. From the first configuration that has the
	// gateway page router again, before and after the watcher makes its
	// resource active, the page router carries its assignment: there is no
	// build in between that serves it without (review finding 2).
	m.serve(t, pangolin20Resources)
	deadline := time.Now().Add(20 * time.Second)
	seen, revived := 0, false
	for time.Now().Before(deadline) && (!revived || seen == 0) {
		do(t, http.MethodPost, m.base+"/api/traefik-config/invalidate", "")
		if router, back := m.servedRouters(t)["bg-r17-ui-router"]; back {
			seen++
			if !slices.Contains(router.Middlewares, "rate-limit") {
				t.Fatalf("configuration %d after maintenance served the gateway page with %v, without its rate-limit", seen, router.Middlewares)
			}
		}
		for _, r := range m.resources(t, "active") {
			revived = revived || r.ID == uiID
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !revived || seen == 0 {
		t.Fatalf("the gateway did not come back: revived %v, served %d times", revived, seen)
	}
}

// Review finding 7: crowdsec@file from Traefik's file provider applied to the
// whole gateway reaches the page, its assets and the SSH session path, after
// a preview, and no other router.
func TestGatewayExternalCrowdsecCoversEveryRouter(t *testing.T) {
	m := startGatewayManager(t, pangolin20Resources)
	m.waitFor(t, "the first import", func(l []listedResource) bool { return len(l) == 28 })
	preview := do(t, http.MethodPost, m.base+"/api/browser-gateways/17/external-middlewares?dry_run=true", `{"middleware_name":"crowdsec@file","priority":150}`)
	var answer struct {
		Changed  []json.RawMessage `json:"changed"`
		Revision string            `json:"revision"`
	}
	if err := json.Unmarshal(preview.data, &answer); err != nil || preview.status != http.StatusOK || len(answer.Changed) != 3 {
		t.Fatalf("preview = %d %s", preview.status, preview.data)
	}
	if got := do(t, http.MethodPost, m.base+"/api/browser-gateways/17/external-middlewares",
		`{"middleware_name":"crowdsec@file","priority":150,"revision":"`+answer.Revision+`"}`); got.status != http.StatusOK {
		t.Fatalf("apply = %d %s", got.status, got.data)
	}
	m.waitServed(t, "crowdsec@file on every router of gateway 17", func(r map[string]struct {
		Middlewares []string `json:"middlewares"`
	}) bool {
		for _, router := range []string{"bg-r17-ui-router", "bg-r17-assets-router", "bg-r17-ssh-router"} {
			if !slices.Contains(r[router].Middlewares, "crowdsec@file") {
				return false
			}
		}
		return true
	})
	served := m.servedRouters(t)
	for _, router := range []string{"bg-r20-ui-router", "bg-r20-ssh-router", "1-App-1-router"} {
		if mw, ok := served[router]; ok && slices.Contains(mw.Middlewares, "crowdsec@file") {
			t.Errorf("%s got crowdsec@file: %v", router, mw.Middlewares)
		}
	}
}
