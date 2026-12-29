package services

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/models"
)

// pangolinFixture reads one of Pangolin 1.28.3's real traefik-config answers
// from testdata and converts it the way the fetcher does.
func pangolinFixture(t *testing.T, name string) (*models.PangolinTraefikConfig, fixedResources) {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	var config models.PangolinTraefikConfig
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatal(err)
	}
	f := &PangolinFetcher{}
	return &config, fixedResources(f.convertConfigToResources(&config).Resources)
}

func statusByRouter(t *testing.T, db *database.DB, host string) map[string]string {
	t.Helper()
	rows, err := db.Query(`SELECT pangolin_router_id, status FROM resources WHERE host = ?`, host)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string]string{}
	for rows.Next() {
		var router, status string
		if err := rows.Scan(&router, &status); err != nil {
			t.Fatal(err)
		}
		if previous, seen := got[router]; seen {
			t.Errorf("router %s stored twice (%s and %s)", router, previous, status)
		}
		got[router] = status
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return got
}

// The fetcher turns Pangolin's real answer into one resource per router:
// 28 for 20 Pangolin resources, with the redirect routers left out. The
// grouping, not the fetcher, makes them 20.
func TestPangolin1283FixtureRouterCount(t *testing.T) {
	_, resources := pangolinFixture(t, "pangolin-1.28.3-20-resources.json")
	if len(resources) != 28 {
		t.Fatalf("resources = %d, want 28", len(resources))
	}
	logical := map[string]bool{}
	for _, r := range resources {
		if strings.HasSuffix(r.ID, "-redirect") {
			t.Errorf("redirect router %s was imported", r.ID)
		}
		key := r.ID
		if group, ok := models.ClassifyRouter(r.SourceType, r.ID); ok {
			key = group.Key
		}
		logical[key] = true
	}
	if len(logical) != 20 {
		t.Errorf("logical resources = %d, want 20", len(logical))
	}
}

// A protected gateway enters maintenance and leaves it again. Entering is not
// a rename: the page, assets and SSH routers are disabled with their
// assignments kept, and the maintenance routers are stored. Leaving brings the
// same stored resources back, assignments and all, with no second copy.
func TestResourceWatcherGatewayMaintenanceRoundTrip(t *testing.T) {
	db := newTestDB(t)
	_, normal := pangolinFixture(t, "pangolin-1.28.3-20-resources.json")
	_, maintenance := pangolinFixture(t, "pangolin-1.28.3-gateway17-maintenance.json")
	rw := &ResourceWatcher{db: db, fetcher: normal}
	if err := rw.checkResources(); err != nil {
		t.Fatal(err)
	}
	var uiID string
	if err := db.QueryRow(`SELECT id FROM resources WHERE pangolin_router_id = 'bg-r17-ui-router-auth'`).Scan(&uiID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO middlewares (id, name, type, config) VALUES ('rate-limit', 'Rate Limit', 'rateLimit', '{}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES (?, 'rate-limit', 100)`, uiID); err != nil {
		t.Fatal(err)
	}

	rw.fetcher = maintenance
	if err := rw.checkResources(); err != nil {
		t.Fatalf("entering maintenance: %v", err)
	}
	want := map[string]string{
		"bg-r17-ui-router-auth":            "disabled",
		"bg-r17-assets-router-auth":        "disabled",
		"bg-r17-ssh-router-auth":           "disabled",
		"bg-r17-maintenance-router-auth":   "active",
		"bg-r17-maintenance-router-assets": "active",
	}
	if got := statusByRouter(t, db, "gw17.lab.test"); !reflect.DeepEqual(got, want) {
		t.Fatalf("in maintenance: %v, want %v", got, want)
	}

	rw.fetcher = normal
	if err := rw.checkResources(); err != nil {
		t.Fatalf("leaving maintenance: %v", err)
	}
	want = map[string]string{
		"bg-r17-ui-router-auth":            "active",
		"bg-r17-assets-router-auth":        "active",
		"bg-r17-ssh-router-auth":           "active",
		"bg-r17-maintenance-router-auth":   "disabled",
		"bg-r17-maintenance-router-assets": "disabled",
	}
	if got := statusByRouter(t, db, "gw17.lab.test"); !reflect.DeepEqual(got, want) {
		t.Fatalf("after maintenance: %v, want %v", got, want)
	}
	var kept int
	if err := db.QueryRow(`SELECT COUNT(*) FROM resource_middlewares WHERE resource_id = ?`, uiID).Scan(&kept); err != nil || kept != 1 {
		t.Fatalf("the page router's assignment: %d rows, %v; want it kept on the same resource", kept, err)
	}
	var active int
	if err := db.QueryRow(`SELECT COUNT(*) FROM resources WHERE status = 'active'`).Scan(&active); err != nil || active != 28 {
		t.Fatalf("active resources = %d, %v; want 28", active, err)
	}
}

// Polling the same answer again writes nothing and makes no copies.
func TestResourceWatcherRepeatedPollIsIdempotent(t *testing.T) {
	db := newTestDB(t)
	_, normal := pangolinFixture(t, "pangolin-1.28.3-20-resources.json")
	rw := &ResourceWatcher{db: db, fetcher: normal}
	if err := rw.checkResources(); err != nil {
		t.Fatal(err)
	}
	snapshot := func() string {
		rows, err := db.Query(`SELECT id, pangolin_router_id, status, updated_at FROM resources ORDER BY id`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var b strings.Builder
		for rows.Next() {
			var id, router, status, updated string
			if err := rows.Scan(&id, &router, &status, &updated); err != nil {
				t.Fatal(err)
			}
			b.WriteString(id + " " + router + " " + status + " " + updated + "\n")
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	before := snapshot()
	// The same routers in another order are the same answer.
	reversed := make(fixedResources, len(normal))
	for i, r := range normal {
		reversed[len(normal)-1-i] = r
	}
	for _, fetch := range []fixedResources{normal, reversed, normal} {
		rw.fetcher = fetch
		if err := rw.checkResources(); err != nil {
			t.Fatal(err)
		}
	}
	if after := snapshot(); after != before {
		t.Fatalf("repeated polls changed stored rows:\nbefore\n%s\nafter\n%s", before, after)
	}
}

// A router that was disabled and comes back under exactly the same name is
// the same resource, whoever it belongs to. Before, a new empty resource was
// made and the stored one, with its middlewares, stayed disabled.
func TestResourceWatcherReturningRouterKeepsItsResource(t *testing.T) {
	db := newTestDB(t)
	app := models.Resource{ID: "5-app-router", Host: "app.example.test", ServiceID: "svc", SourceType: "pangolin"}
	rw := &ResourceWatcher{db: db, fetcher: fixedResources{app}}
	if err := rw.checkResources(); err != nil {
		t.Fatal(err)
	}
	var id string
	if err := db.QueryRow(`SELECT id FROM resources`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO resource_external_middlewares (resource_id, middleware_name) VALUES (?, 'crowdsec@file')`, id); err != nil {
		t.Fatal(err)
	}
	rw.fetcher = fixedResources{{ID: "6-other-router", Host: "other.example.test", ServiceID: "svc", SourceType: "pangolin"}}
	if err := rw.checkResources(); err != nil {
		t.Fatal(err)
	}
	rw.fetcher = fixedResources{app}
	if err := rw.checkResources(); err != nil {
		t.Fatal(err)
	}
	if got := statusByRouter(t, db, "app.example.test"); !reflect.DeepEqual(got, map[string]string{"5-app-router-auth": "active"}) {
		t.Fatalf("app rows = %v, want the one stored resource active", got)
	}
	var back string
	if err := db.QueryRow(`SELECT id FROM resources WHERE host = 'app.example.test'`).Scan(&back); err != nil || back != id {
		t.Fatalf("resource id = %q, %v; want %q", back, err, id)
	}
}

// The guard against guessing a protected router by host still holds when the
// host's new router is not the same gateway's: only a gateway's own named
// routers prove a mode change.
func TestResourceWatcherGatewayGuardNeedsTheSameGateway(t *testing.T) {
	db := newTestDB(t)
	if _, err := db.Exec(`INSERT INTO resources (id,pangolin_router_id,host,service_id,org_id,site_id,status,source_type)
		VALUES ('protected','bg-r17-ui-router-auth','gw.example.test','svc','org','site','active','pangolin')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO resource_external_middlewares (resource_id, middleware_name) VALUES ('protected', 'crowdsec@file')`); err != nil {
		t.Fatal(err)
	}
	for _, other := range []string{"9-app-router", "bg-r18-maintenance-router"} {
		rw := &ResourceWatcher{db: db, fetcher: fixedResources{{ID: other, Host: "gw.example.test", ServiceID: "svc", SourceType: "pangolin"}}}
		if err := rw.checkResources(); err == nil || !strings.Contains(err.Error(), "does not prove the identity") {
			t.Fatalf("%s on the protected host: %v, want the rebind refused", other, err)
		}
	}
}

// The served configuration is still built while a protected gateway router
// is replaced by its own gateway's maintenance routers, and still refused when
// the host is served by anything else.
func TestValidateProtectedRouterBindingsGatewayMaintenance(t *testing.T) {
	protected := []*resourceData{{
		ID: "protected", PangolinRouterID: "bg-r17-ui-router-auth", Host: "gw17.lab.test", SourceType: "pangolin",
		ExternalMiddlewares: []externalMiddlewareRef{{Name: "crowdsec@file"}},
	}}
	cp := &ConfigProxy{}
	maintenance := map[string]interface{}{
		"bg-r17-maintenance-router":        map[string]interface{}{"rule": "Host(`gw17.lab.test`)"},
		"bg-r17-maintenance-router-assets": map[string]interface{}{"rule": "Host(`gw17.lab.test`) && PathPrefix(`/_next`)"},
	}
	if err := cp.validateProtectedRouterBindings(maintenance, protected); err != nil {
		t.Fatalf("gateway in maintenance: %v", err)
	}
	for name, routers := range map[string]map[string]interface{}{
		"another gateway on the host":    {"bg-r18-maintenance-router": map[string]interface{}{"rule": "Host(`gw17.lab.test`)"}},
		"an ordinary router on the host": {"9-app-router": map[string]interface{}{"rule": "Host(`gw17.lab.test`)"}},
	} {
		if err := cp.validateProtectedRouterBindings(routers, protected); err == nil {
			t.Errorf("%s: no error, want the protected router refused", name)
		}
	}
	traefikSource := []*resourceData{{ID: "p", PangolinRouterID: "bg-r17-ui-router-auth", Host: "gw17.lab.test", SourceType: "traefik",
		ExternalMiddlewares: []externalMiddlewareRef{{Name: "x@file"}}}}
	if err := cp.validateProtectedRouterBindings(maintenance, traefikSource); err == nil {
		t.Error("a router from Traefik's own API named like a gateway was treated as Pangolin's")
	}
}
