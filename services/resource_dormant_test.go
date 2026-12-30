package services

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/models"
)

// pangolinUpstream serves a Pangolin fixture as Pangolin's traefik-config.
func pangolinUpstream(t *testing.T, name string) *httptest.Server {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(data)
	}))
	t.Cleanup(server.Close)
	return server
}

func servedRouterMiddlewares(t *testing.T, db *database.DB, server *httptest.Server, routers ...string) (map[string][]string, *ConfigProxy) {
	t.Helper()
	cp := newProxyAt(t, db, newTestConfigManager(t), server.URL)
	cp.httpClient = server.Client()
	config, err := cp.GetMergedConfig(context.Background())
	if err != nil {
		t.Fatalf("GetMergedConfig() error = %v", err)
	}
	served := serveConfig(t, config)
	out := map[string][]string{}
	for _, router := range routers {
		if _, ok := served.routers[router]; ok {
			out[router] = served.routerMiddlewares(t, router)
		}
	}
	return out, cp
}

// Review finding 2: Pangolin can list a gateway's routers again before the
// watcher has made their stored resources active. The first configuration
// built in that window already carries their stored policies.
func TestConfigProxyServesReturningGatewayRoutersWithTheirPoliciesBeforeTheWatcherRuns(t *testing.T) {
	db := newTestDB(t)
	_, normal := pangolinFixture(t, "pangolin-1.28.3-20-resources.json")
	_, maintenance := pangolinFixture(t, "pangolin-1.28.3-gateway17-maintenance.json")
	rw := &ResourceWatcher{db: db, fetcher: normal}
	if err := rw.checkResources(); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`INSERT INTO middlewares (id, name, type, config) VALUES ('rate-limit', 'Rate Limit', 'rateLimit', '{"average":10}')`,
		`INSERT INTO resource_middlewares (resource_id, middleware_id, priority)
		 SELECT id, 'rate-limit', 100 FROM resources WHERE pangolin_router_id = 'bg-r17-ui-router-auth'`,
		`INSERT INTO resource_external_middlewares (resource_id, middleware_name, priority)
		 SELECT id, 'crowdsec@file', 150 FROM resources WHERE pangolin_router_id IN ('bg-r17-ssh-router-auth', 'bg-r17-assets-router-auth')`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	rw.fetcher = maintenance
	if err := rw.checkResources(); err != nil {
		t.Fatal(err)
	}

	// Pangolin leaves maintenance; the watcher has not run yet.
	got, cp := servedRouterMiddlewares(t, db, pangolinUpstream(t, "pangolin-1.28.3-20-resources.json"),
		"bg-r17-ui-router", "bg-r17-ssh-router", "bg-r17-assets-router")
	for router, want := range map[string]string{
		"bg-r17-ui-router": "rate-limit", "bg-r17-ssh-router": "crowdsec@file", "bg-r17-assets-router": "crowdsec@file",
	} {
		if !slices.Contains(got[router], want) {
			t.Errorf("%s first served with %v, want %s on it", router, got[router], want)
		}
	}
	if status := statusByRouter(t, db, "gw17.lab.test")["bg-r17-ui-router-auth"]; status != "disabled" {
		t.Fatalf("the watcher ran: status %q", status)
	}
	for _, w := range cp.Warnings() {
		if w.Code == warnReturningHeld {
			t.Errorf("an unambiguous returning router was held back: %+v", w)
		}
	}
}

// dormantSetup stores a disabled resource for router 5-app-router with an
// assignment, as the watcher leaves it when the router goes away.
func dormantSetup(t *testing.T, id, source string, assignment bool) {
	t.Helper()
	db := dormantDB
	if _, err := db.Exec(`INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, source_type, entrypoints)
		VALUES (?, '5-app-router-auth', 'app.example.test', 'svc', 'org', 'site', 'disabled', ?, 'websecure')`, id, source); err != nil {
		t.Fatal(err)
	}
	if assignment {
		if _, err := db.Exec(`INSERT INTO resource_external_middlewares (resource_id, middleware_name) VALUES (?, 'crowdsec@file')`, id); err != nil {
			t.Fatal(err)
		}
	}
}

var dormantDB *database.DB

func activeRows(t *testing.T, db *database.DB) []string {
	t.Helper()
	rows, err := db.Query(`SELECT r.id || ' ' || r.source_type || ' ' || COUNT(m.resource_id) FROM resources r
		LEFT JOIN resource_external_middlewares m ON m.resource_id = r.id WHERE r.status = 'active' GROUP BY r.id ORDER BY r.id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// Review finding 4: a returning router takes back a stored resource only
// when the source matches and exactly one stored resource can be meant.
func TestResourceWatcherRevivesOnlyAnUnambiguousResourceOfTheSameSource(t *testing.T) {
	app := models.Resource{ID: "5-app-router", Host: "app.example.test", ServiceID: "svc", SourceType: "pangolin"}
	for _, tc := range []struct {
		name  string
		rows  func()
		want  []string
		fresh bool // a new, empty resource is made
	}{
		{"one", func() { dormantSetup(t, "old", "pangolin", true) }, []string{"old pangolin 1"}, false},
		{"another source", func() { dormantSetup(t, "traefik-row", "traefik", true) }, nil, true},
		{"one with policies, one empty", func() {
			dormantSetup(t, "kept", "pangolin", true)
			dormantSetup(t, "shell", "pangolin", false)
		}, []string{"kept pangolin 1"}, false},
		// Copies that carry nothing are interchangeable: one comes back and
		// no new row is made, or every maintenance cycle would add one.
		{"two empty", func() {
			dormantSetup(t, "a", "pangolin", false)
			dormantSetup(t, "b", "pangolin", false)
		}, []string{"b pangolin 0"}, false},
		{"one with a service, one empty", func() {
			dormantSetup(t, "served", "pangolin", false)
			dormantSetup(t, "zz-empty", "pangolin", false)
			if _, err := dormantDB.Exec(`INSERT INTO services (id, name, type, config) VALUES ('svc-1', 'One', 'loadBalancer', '{}')`); err != nil {
				t.Fatal(err)
			}
			if _, err := dormantDB.Exec(`INSERT INTO resource_services (resource_id, service_id) VALUES ('served', 'svc-1')`); err != nil {
				t.Fatal(err)
			}
		}, []string{"served pangolin 0"}, false},
		{"two with policies", func() {
			dormantSetup(t, "a", "pangolin", true)
			dormantSetup(t, "b", "pangolin", true)
		}, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dormantDB = newTestDB(t)
			tc.rows()
			rw := &ResourceWatcher{db: dormantDB, fetcher: fixedResources{app}}
			if err := rw.checkResources(); err != nil {
				t.Fatal(err)
			}
			got := activeRows(t, dormantDB)
			if tc.fresh {
				if len(got) != 1 || !strings.HasSuffix(got[0], " pangolin 0") || strings.HasPrefix(got[0], "a ") || strings.HasPrefix(got[0], "b ") {
					t.Fatalf("active = %v, want one new, empty pangolin resource", got)
				}
				return
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("active = %v, want %v", got, tc.want)
			}
		})
	}
}

// A router from Traefik as the data source carries a provider suffix the
// stored id drops, so a stored resource is never revived for it.
func TestResourceWatcherDoesNotReviveForAnotherProviderOfTheSameName(t *testing.T) {
	dormantDB = newTestDB(t)
	if _, err := dormantDB.Exec(`INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, source_type)
		VALUES ('docker-row', 'app-auth', 'app.example.test', 'svc', 'org', 'site', 'disabled', 'traefik')`); err != nil {
		t.Fatal(err)
	}
	if _, err := dormantDB.Exec(`INSERT INTO resource_external_middlewares (resource_id, middleware_name) VALUES ('docker-row', 'crowdsec@file')`); err != nil {
		t.Fatal(err)
	}
	rw := &ResourceWatcher{db: dormantDB, fetcher: fixedResources{{ID: "app@file", Host: "app.example.test", ServiceID: "svc", SourceType: "traefik"}}}
	if err := rw.checkResources(); err != nil {
		t.Fatal(err)
	}
	got := activeRows(t, dormantDB)
	if len(got) != 1 || strings.HasPrefix(got[0], "docker-row") || !strings.HasSuffix(got[0], " 0") {
		t.Fatalf("active = %v, want a new resource with nothing transferred", got)
	}
}

// When two stored resources with policies could be meant, the proxy holds
// the returning router back rather than serve it with neither or the wrong
// one, and says why.
func TestConfigProxyHoldsBackARouterWhoseStoredPoliciesAreAmbiguous(t *testing.T) {
	db := newTestDB(t)
	_, normal := pangolinFixture(t, "pangolin-1.28.3-20-resources.json")
	rw := &ResourceWatcher{db: db, fetcher: normal}
	if err := rw.checkResources(); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`UPDATE resources SET status = 'disabled' WHERE pangolin_router_id = 'bg-r17-ui-router-auth'`,
		`INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, source_type)
		 VALUES ('second', 'bg-r17-ui-router-auth', 'gw17.lab.test', 'svc', 'org', 'site', 'disabled', 'pangolin')`,
		`INSERT INTO resource_external_middlewares (resource_id, middleware_name)
		 SELECT id, 'crowdsec@file' FROM resources WHERE pangolin_router_id = 'bg-r17-ui-router-auth'`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	got, cp := servedRouterMiddlewares(t, db, pangolinUpstream(t, "pangolin-1.28.3-20-resources.json"), "bg-r17-ui-router", "bg-r17-ssh-router")
	if _, served := got["bg-r17-ui-router"]; served {
		t.Fatalf("an ambiguous returning router was served: %v", got["bg-r17-ui-router"])
	}
	if _, served := got["bg-r17-ssh-router"]; !served {
		t.Fatal("the gateway's other router was held back too")
	}
	var held bool
	for _, w := range cp.Warnings() {
		held = held || w.Code == warnReturningHeld && w.Router == "bg-r17-ui-router"
	}
	if !held {
		t.Fatalf("no warning says why: %+v", cp.Warnings())
	}
}

// Found in the lab: refusing to choose between empty copies made a new row on
// every maintenance cycle. Entering and leaving maintenance again and again
// keeps the number of stored rows the same.
func TestGatewayMaintenanceCyclesDoNotPileUpRows(t *testing.T) {
	db := newTestDB(t)
	_, normal := pangolinFixture(t, "pangolin-1.28.3-20-resources.json")
	_, maintenance := pangolinFixture(t, "pangolin-1.28.3-gateway17-maintenance.json")
	rw := &ResourceWatcher{db: db, fetcher: normal}
	if err := rw.checkResources(); err != nil {
		t.Fatal(err)
	}
	// Two empty copies of the SSH router, as an older version left them.
	if _, err := db.Exec(`INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, source_type)
		VALUES ('old-copy', 'bg-r17-ssh-router-auth', 'gw17.lab.test', 'svc', 'org', 'site', 'disabled', 'pangolin')`); err != nil {
		t.Fatal(err)
	}
	count := func() int {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM resources`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	var first int
	for cycle := range 4 {
		for _, fetcher := range []fixedResources{maintenance, normal} {
			rw.fetcher = fetcher
			if err := rw.checkResources(); err != nil {
				t.Fatal(err)
			}
		}
		if cycle == 0 {
			first = count()
		} else if n := count(); n != first {
			t.Fatalf("cycle %d: %d rows, after the first cycle %d", cycle+1, n, first)
		}
	}
}

// Seen once in CI: the watcher made a returning router's resource active
// between the proxy's read of the active and of the disabled resources, so
// that build had it in neither list and served the gateway page without its
// rate limit. Both are now one read, so a watcher pass landing between them
// changes nothing that build sees.
func TestConfigProxyReadsActiveAndDisabledResourcesTogether(t *testing.T) {
	db := newTestDB(t)
	_, normal := pangolinFixture(t, "pangolin-1.28.3-20-resources.json")
	_, maintenance := pangolinFixture(t, "pangolin-1.28.3-gateway17-maintenance.json")
	rw := &ResourceWatcher{db: db, fetcher: normal}
	if err := rw.checkResources(); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`INSERT INTO middlewares (id, name, type, config) VALUES ('rate-limit', 'Rate Limit', 'rateLimit', '{"average":10}')`,
		`INSERT INTO resource_middlewares (resource_id, middleware_id, priority)
		 SELECT id, 'rate-limit', 100 FROM resources WHERE pangolin_router_id = 'bg-r17-ui-router-auth'`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	rw.fetcher = maintenance
	if err := rw.checkResources(); err != nil {
		t.Fatal(err)
	}

	rw.fetcher = normal
	ran := false
	betweenResourceReads = func() {
		ran = true
		if err := rw.checkResources(); err != nil {
			t.Errorf("the watcher pass between the reads: %v", err)
		}
	}
	t.Cleanup(func() { betweenResourceReads = nil })
	got, _ := servedRouterMiddlewares(t, db, pangolinUpstream(t, "pangolin-1.28.3-20-resources.json"), "bg-r17-ui-router")
	if !ran {
		t.Fatal("the watcher pass did not run between the reads")
	}
	if !slices.Contains(got["bg-r17-ui-router"], "rate-limit") {
		t.Fatalf("bg-r17-ui-router served with %v while the watcher revived it, want rate-limit on it", got["bg-r17-ui-router"])
	}
}
