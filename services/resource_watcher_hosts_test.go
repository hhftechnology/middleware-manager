package services

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/models"
)

// TestResourceWatcherKeepsOneResourcePerRouter covers the watcher half of
// #113. Pangolin's multi-target path routing gives one host several routers.
// The watcher used to fall back to "any active resource with this host" when a
// router id was new, so the second router took over the first one's resource,
// the first took it back on the next pass, and the stored router id (and with
// it every override) moved between the two routers on every poll.
func TestResourceWatcherKeepsOneResourcePerRouter(t *testing.T) {
	const host = "multi.example.com"
	route := func(path string) models.PangolinRouter {
		return models.PangolinRouter{
			Rule:        "Host(`" + host + "`) && PathPrefix(`" + path + "`)",
			Service:     "svc",
			EntryPoints: []string{"websecure"},
		}
	}
	plain := models.PangolinRouter{Rule: "Host(`" + host + "`)", Service: "svc", EntryPoints: []string{"websecure"}}

	tests := []struct {
		name    string
		rows    map[string]string // internal id -> stored router id, all active on host
		routers map[string]models.PangolinRouter
		// kept maps a router id to the internal id it must end up on; a
		// router missing here must get a resource of its own.
		kept     map[string]string
		disabled []string
	}{
		{
			name:    "path routers on one host each get their own resource",
			routers: map[string]models.PangolinRouter{"r-root": route("/"), "r-app": route("/app")},
		},
		{
			name:    "a router that already has a resource keeps it when a sibling appears",
			rows:    map[string]string{"existing": "r-root"},
			routers: map[string]models.PangolinRouter{"r-root": route("/"), "r-app": route("/app")},
			kept:    map[string]string{"r-root": "existing"},
		},
		{
			name:    "a renamed router keeps its resource",
			rows:    map[string]string{"existing": "old-id"},
			routers: map[string]models.PangolinRouter{"new-id": plain},
			kept:    map[string]string{"new-id": "existing"},
		},
		{
			name:     "a rename next to a new sibling is not guessed",
			rows:     map[string]string{"existing": "old-id"},
			routers:  map[string]models.PangolinRouter{"new-a": route("/"), "new-b": route("/b")},
			disabled: []string{"existing"},
		},
		{
			name:    "a renamed router next to a stored sibling keeps its resource",
			rows:    map[string]string{"keep": "r-root", "renamed": "old-app"},
			routers: map[string]models.PangolinRouter{"r-root": route("/"), "new-app": route("/app")},
			kept:    map[string]string{"r-root": "keep", "new-app": "renamed"},
		},
		{
			name:     "one new router and two stale resources is not guessed",
			rows:     map[string]string{"first": "old-a", "second": "old-b"},
			routers:  map[string]models.PangolinRouter{"new-a": plain},
			disabled: []string{"first", "second"},
		},
		{
			name:    "two renamed resources on one host are not swapped",
			rows:    map[string]string{"first": "old-a", "second": "old-b"},
			routers: map[string]models.PangolinRouter{"new-a": route("/"), "new-b": route("/b")},
			// Neither old id says which new router it became.
			disabled: []string{"first", "second"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := newTestDB(t)
			cm := newTestConfigManager(t)
			for internalID, routerID := range tt.rows {
				if _, err := db.Exec(`
					INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, source_type, created_at, updated_at)
					VALUES (?, ?, ?, 'svc', 'org', 'site', 'active', 'pangolin', ?, ?)`,
					internalID, routerID, host, time.Now(), time.Now()); err != nil {
					t.Fatalf("insert resource: %v", err)
				}
			}

			var config models.PangolinTraefikConfig
			config.HTTP.Routers = tt.routers
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(config)
			}))
			defer server.Close()
			setActiveDataSource(t, cm, "pangolin", server.URL, "", "")

			watcher, err := NewResourceWatcher(db, cm)
			if err != nil {
				t.Fatalf("NewResourceWatcher() error = %v", err)
			}

			var first map[string]string
			for pass := 0; pass < 3; pass++ {
				if err := watcher.checkResources(); err != nil {
					t.Fatalf("pass %d: checkResources() error = %v", pass, err)
				}
				owners := activeOwners(t, db, host)

				internalIDs := map[string]bool{}
				for _, internalID := range owners {
					internalIDs[internalID] = true
				}
				if len(owners) != len(tt.routers) || len(internalIDs) != len(tt.routers) {
					t.Fatalf("pass %d: active resources by router = %v, want one resource for each of %d routers", pass, owners, len(tt.routers))
				}
				for routerID := range tt.routers {
					if _, ok := owners[routerID]; !ok {
						t.Fatalf("pass %d: router %s has no active resource; resources by router = %v", pass, routerID, owners)
					}
				}
				for routerID, want := range tt.kept {
					if owners[routerID] != want {
						t.Fatalf("pass %d: router %s is on resource %q, want %q", pass, routerID, owners[routerID], want)
					}
				}
				for _, internalID := range tt.disabled {
					if internalIDs[internalID] {
						t.Fatalf("pass %d: resource %s is still bound to a router; resources by router = %v", pass, internalID, owners)
					}
				}

				if first == nil {
					first = owners
				} else if !reflect.DeepEqual(owners, first) {
					t.Fatalf("pass %d: resources moved between routers.\nfirst: %v\nnow:   %v", pass, first, owners)
				}
			}
		})
	}
}

// activeOwners maps each stored router id on the host to its resource.
func activeOwners(t *testing.T, db *database.DB, host string) map[string]string {
	t.Helper()
	rows, err := db.Query(`SELECT id, pangolin_router_id FROM resources WHERE host = ? AND status = 'active'`, host)
	if err != nil {
		t.Fatalf("query resources: %v", err)
	}
	defer rows.Close()
	owners := map[string]string{}
	for rows.Next() {
		var internalID, routerID string
		if err := rows.Scan(&internalID, &routerID); err != nil {
			t.Fatalf("scan resource: %v", err)
		}
		if previous, ok := owners[routerID]; ok {
			t.Fatalf("router %s is stored on two resources, %s and %s", routerID, previous, internalID)
		}
		owners[routerID] = internalID
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read resources: %v", err)
	}
	return owners
}

// indexFor builds the fetch index a pass over these resources would use.
func indexFor(t testing.TB, rw *ResourceWatcher, resources ...models.Resource) fetchIndex {
	t.Helper()
	index, err := rw.indexFetch(resources)
	if err != nil {
		t.Fatalf("indexFetch() error = %v", err)
	}
	return index
}

// TestResourceWatcherRenameLookupReportsReadFailures checks that a database
// that cannot be read stops the pass instead of passing for "no rename",
// which would make new resources and disable the stored ones.
func TestResourceWatcherRenameLookupReportsReadFailures(t *testing.T) {
	db := newTestDB(t)
	rw := &ResourceWatcher{db: db}
	read := models.Resource{ID: "r1", Host: "a.example.com", ServiceID: "svc"}
	index := indexFor(t, rw, read)
	if _, err := db.Exec(`DROP TABLE resources`); err != nil {
		t.Fatalf("remove the resources table: %v", err)
	}
	if _, err := rw.indexFetch([]models.Resource{read}); err == nil {
		t.Error("indexFetch() error = nil, want the read failure")
	}
	if _, err := rw.renamedResource(read.Host, index); err == nil {
		t.Error("renamedResource() error = nil, want the read failure")
	}
	if _, err := rw.updateOrCreateResource(read, index); err == nil {
		t.Error("updateOrCreateResource() error = nil, want the read failure")
	}
}

// TestIndexFetchCountsEachRouterOnce checks that a router listed twice, as a
// Traefik data source can list one router under two providers, counts as one
// new router, so it can still be recognised as a rename.
func TestIndexFetchCountsEachRouterOnce(t *testing.T) {
	rw := &ResourceWatcher{db: newTestDB(t)}
	index := indexFor(t, rw,
		models.Resource{ID: "app@http", Host: "a.example.com", ServiceID: "svc"},
		models.Resource{ID: "app@file", Host: "a.example.com", ServiceID: "svc"},
		models.Resource{ID: "no-service", Host: "a.example.com"},
	)
	if got := index.newOnHost["a.example.com"]; got != 1 {
		t.Errorf("newOnHost = %d, want 1 for one router listed twice and one without a service", got)
	}
}

func TestResourceWatcherDoesNotRebindHostOnlyProtection(t *testing.T) {
	for _, tc := range []struct {
		name, policy string
	}{
		{"mutual TLS", `UPDATE resources SET mtls_enabled = 1 WHERE id = 'protected'`},
		{"managed middleware", `INSERT INTO middlewares (id, name, type, config) VALUES ('policy', 'Policy', 'headers', '{}');
			INSERT INTO resource_middlewares (resource_id, middleware_id) VALUES ('protected', 'policy')`},
		{"external middleware", `INSERT INTO resource_external_middlewares (resource_id, middleware_name) VALUES ('protected', 'policy@file')`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newTestDB(t)
			const host = "app.example.test"
			if _, err := db.Exec(`INSERT INTO resources (id,pangolin_router_id,host,service_id,org_id,site_id,status)
				VALUES ('protected','old-id',?,'svc','org','site','active')`, host); err != nil {
				t.Fatal(err)
			}
			for statement := range strings.SplitSeq(tc.policy, ";") {
				if _, err := db.Exec(statement); err != nil {
					t.Fatal(err)
				}
			}
			rw := &ResourceWatcher{db: db, fetcher: fixedResources{{ID: "new-id", Host: host, ServiceID: "svc"}}}
			if err := rw.checkResources(); err == nil || !strings.Contains(err.Error(), "does not prove the identity") {
				t.Fatalf("unverified replacement result: %v", err)
			}
			if owners := activeOwners(t, db, host); !reflect.DeepEqual(owners, map[string]string{"old-id": "protected"}) {
				t.Fatalf("assignment identity changed or was retired: %v", owners)
			}
		})
	}
}
