package database

import (
	"reflect"
	"strings"
	"testing"
)

// seedResource inserts a resource with the columns the cleanup reads.
func seedResource(t *testing.T, db *DB, id, host, status string) {
	t.Helper()
	mustExec(t, db, `INSERT INTO resources (id, host, service_id, org_id, site_id, status) VALUES (?, ?, ?, ?, ?, ?)`,
		id, host, "svc", "org", "site", status)
}

func seedService(t *testing.T, db *DB, id string) {
	t.Helper()
	mustExec(t, db, `INSERT INTO services (id, name, type, config) VALUES (?, ?, ?, ?)`,
		id, id, "loadBalancer", "{}")
}

// serviceIDs returns every service id, sorted.
func serviceIDs(t *testing.T, db *DB) []string {
	t.Helper()
	rows, err := db.Query(`SELECT id FROM services ORDER BY id`)
	if err != nil {
		t.Fatalf("query services: %v", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan service: %v", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate services: %v", err)
	}
	return ids
}

// assignments returns resource_services as "resource->service", sorted.
func assignments(t *testing.T, db *DB) []string {
	t.Helper()
	rows, err := db.Query(`SELECT resource_id, service_id FROM resource_services ORDER BY resource_id, service_id`)
	if err != nil {
		t.Fatalf("query assignments: %v", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var r, s string
		if err := rows.Scan(&r, &s); err != nil {
			t.Fatalf("scan assignment: %v", err)
		}
		out = append(out, r+"->"+s)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate assignments: %v", err)
	}
	return out
}

// resourceStates returns each resource's status by id.
func resourceStates(t *testing.T, db *DB) map[string]string {
	t.Helper()
	rows, err := db.Query(`SELECT id, status FROM resources`)
	if err != nil {
		t.Fatalf("query resources: %v", err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, status string
		if err := rows.Scan(&id, &status); err != nil {
			t.Fatalf("scan resource: %v", err)
		}
		out[id] = status
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate resources: %v", err)
	}
	return out
}

// verbose turns on the detailed log lines, so their branches run too.
func verbose(opts CleanupOptions) CleanupOptions {
	return opts
}

func TestCleanupDuplicateServices(t *testing.T) {
	type assign struct{ resource, service string }
	cases := []struct {
		name     string
		services []string // inserted in this order
		assigned []assign
		opts     CleanupOptions
		wantSvcs []string
		wantAsgn []string
	}{
		{
			name:     "an assignment moves to the service that stays",
			services: []string{"svc@file", "svc", "other"},
			assigned: []assign{{"res1", "svc@file"}},
			opts:     DefaultCleanupOptions(),
			wantSvcs: []string{"other", "svc"},
			wantAsgn: []string{"res1->svc"},
		},
		{
			name:     "a resource assigned to both keeps one assignment",
			services: []string{"svc@file", "svc"},
			assigned: []assign{{"res1", "svc@file"}, {"res1", "svc"}},
			opts:     DefaultCleanupOptions(),
			wantSvcs: []string{"svc"},
			wantAsgn: []string{"res1->svc"},
		},
		{
			name:     "three copies collapse onto one, one at a time",
			services: []string{"svc@docker", "svc@file", "svc"},
			assigned: []assign{{"res1", "svc@docker"}, {"res2", "svc@file"}},
			opts:     CleanupOptions{MaxDeleteBatch: 1},
			wantSvcs: []string{"svc"},
			wantAsgn: []string{"res1->svc", "res2->svc"},
		},
		{
			name:     "a file service beats another provider",
			services: []string{"svc@docker", "svc@file"},
			assigned: []assign{{"res1", "svc@docker"}},
			opts:     verbose(DefaultCleanupOptions()),
			wantSvcs: []string{"svc@file"},
			wantAsgn: []string{"res1->svc@file"},
		},
		{
			// Same base, same kind of suffix, same length: the id that sorts
			// first stays, whatever order the rows were written in.
			name:     "a tie is broken by id, not by insert order",
			services: []string{"b@kube", "b@http"},
			assigned: []assign{{"res1", "b@kube"}},
			opts:     DefaultCleanupOptions(),
			wantSvcs: []string{"b@http"},
			wantAsgn: []string{"res1->b@http"},
		},
		{
			name:     "a dry run changes nothing",
			services: []string{"svc@file", "svc"},
			assigned: []assign{{"res1", "svc@file"}},
			opts:     CleanupOptions{DryRun: true},
			wantSvcs: []string{"svc", "svc@file"},
			wantAsgn: []string{"res1->svc@file"},
		},
		{
			name:     "no duplicates leaves everything alone",
			services: []string{"a", "b@file"},
			assigned: []assign{{"res1", "a"}},
			opts:     DefaultCleanupOptions(),
			wantSvcs: []string{"a", "b@file"},
			wantAsgn: []string{"res1->a"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := newTestDB(t)
			t.Cleanup(func() { _ = db.Close() })

			for _, id := range tc.services {
				seedService(t, db, id)
			}
			seen := map[string]bool{}
			for _, a := range tc.assigned {
				if !seen[a.resource] {
					seedResource(t, db, a.resource, a.resource+".example.com", "active")
					seen[a.resource] = true
				}
				mustExec(t, db, `INSERT INTO resource_services (resource_id, service_id) VALUES (?, ?)`, a.resource, a.service)
			}

			if err := db.CleanupDuplicateServices(tc.opts); err != nil {
				t.Fatalf("CleanupDuplicateServices: %v", err)
			}
			if got := serviceIDs(t, db); !reflect.DeepEqual(got, tc.wantSvcs) {
				t.Errorf("services = %v, want %v", got, tc.wantSvcs)
			}
			if got := assignments(t, db); !reflect.DeepEqual(got, tc.wantAsgn) {
				t.Errorf("assignments = %v, want %v", got, tc.wantAsgn)
			}
		})
	}
}

func TestCleanupDuplicateResources(t *testing.T) {
	type res struct{ id, host, status string }
	reap := CleanupOptions{ReapDisabled: true, RecoverCorrupted: true}
	cases := []struct {
		name string
		seed []res // inserted in this order
		opts CleanupOptions
		// want is each resource's status afterwards; a resource that is
		// not listed must be gone.
		want map[string]string
	}{
		{
			// "web-router" reads as "web-router-auth" once normalised.
			name: "a router copy wins over an earlier, shorter id",
			seed: []res{{"web", "app.example.com", "active"}, {"web-router@file", "app.example.com", "active"}},
			opts: verbose(DefaultCleanupOptions()),
			want: map[string]string{"web": "disabled", "web-router@file": "active"},
		},
		{
			name: "a router copy is not displaced by a later, shorter id",
			seed: []res{{"b", "app.example.com", "active"}, {"a-router", "app.example.com", "active"}},
			opts: verbose(DefaultCleanupOptions()),
			want: map[string]string{"a-router": "active", "b": "disabled"},
		},
		{
			name: "otherwise the shorter id stays active",
			seed: []res{{"web-long-name", "web.example.com", "active"}, {"web", "web.example.com", "active"}},
			opts: DefaultCleanupOptions(),
			want: map[string]string{"web-long-name": "disabled", "web": "active"},
		},
		{
			name: "a tie is broken by id, not by insert order",
			seed: []res{{"bbb", "tie.example.com", "active"}, {"aaa", "tie.example.com", "active"}},
			opts: DefaultCleanupOptions(),
			want: map[string]string{"aaa": "active", "bbb": "disabled"},
		},
		{
			name: "an extra active copy is deleted when reaping",
			seed: []res{{"web-long-name", "web.example.com", "active"}, {"web", "web.example.com", "active"}},
			opts: reap,
			want: map[string]string{"web": "active"},
		},
		{
			name: "a host with nothing active gets its simplest copy back",
			seed: []res{{"x-long", "x.example.com", "disabled"}, {"x", "x.example.com", "disabled"}},
			opts: verbose(DefaultCleanupOptions()),
			want: map[string]string{"x-long": "disabled", "x": "active"},
		},
		{
			name: "recovering and reaping keeps only the recovered copy",
			seed: []res{{"x-long", "x.example.com", "disabled"}, {"x", "x.example.com", "disabled"}},
			opts: reap,
			want: map[string]string{"x": "active"},
		},
		{
			name: "without recovery a disabled host stays disabled",
			seed: []res{{"x-long", "x.example.com", "disabled"}, {"x", "x.example.com", "disabled"}},
			opts: CleanupOptions{},
			want: map[string]string{"x-long": "disabled", "x": "disabled"},
		},
		{
			name: "reaping removes a disabled copy beside the active one",
			seed: []res{{"k", "k.example.com", "active"}, {"k-old", "k.example.com", "disabled"}},
			opts: reap,
			want: map[string]string{"k": "active"},
		},
		{
			name: "a lone disabled resource is not reaped",
			seed: []res{{"solo", "solo.example.com", "disabled"}},
			opts: reap,
			want: map[string]string{"solo": "disabled"},
		},
		{
			name: "a dry run changes nothing",
			seed: []res{{"web-long-name", "web.example.com", "active"}, {"web", "web.example.com", "active"}},
			opts: CleanupOptions{DryRun: true, ReapDisabled: true},
			want: map[string]string{"web-long-name": "active", "web": "active"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := newTestDB(t)
			t.Cleanup(func() { _ = db.Close() })

			seedService(t, db, "svc")
			mustExec(t, db, `INSERT INTO middlewares (id, name, type, config) VALUES ('mw', 'mw', 'headers', '{}')`)
			for _, r := range tc.seed {
				seedResource(t, db, r.id, r.host, r.status)
				mustExec(t, db, `INSERT INTO resource_services (resource_id, service_id) VALUES (?, 'svc')`, r.id)
				mustExec(t, db, `INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES (?, 'mw', 100)`, r.id)
			}

			if err := db.CleanupDuplicateResources(tc.opts); err != nil {
				t.Fatalf("CleanupDuplicateResources: %v", err)
			}
			if got := resourceStates(t, db); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("resources = %v, want %v", got, tc.want)
			}
			// Nothing may point at a resource that is gone.
			for _, table := range []string{"resource_services", "resource_middlewares"} {
				var n int
				if err := db.QueryRow(`SELECT COUNT(*) FROM ` + table + ` WHERE resource_id NOT IN (SELECT id FROM resources)`).Scan(&n); err != nil {
					t.Fatalf("count %s: %v", table, err)
				}
				if n != 0 {
					t.Errorf("%s has %d rows for removed resources", table, n)
				}
			}
		})
	}
}

func TestPerformFullCleanup(t *testing.T) {
	t.Run("services and resources are both cleaned", func(t *testing.T) {
		db := newTestDB(t)
		t.Cleanup(func() { _ = db.Close() })

		seedService(t, db, "svc@file")
		seedService(t, db, "svc")
		seedResource(t, db, "web-long-name", "web.example.com", "active")
		seedResource(t, db, "web", "web.example.com", "active")
		mustExec(t, db, `INSERT INTO resource_services (resource_id, service_id) VALUES ('web', 'svc@file')`)

		if err := db.PerformFullCleanup(DefaultCleanupOptions()); err != nil {
			t.Fatalf("PerformFullCleanup: %v", err)
		}
		if got := serviceIDs(t, db); !reflect.DeepEqual(got, []string{"svc"}) {
			t.Errorf("services = %v", got)
		}
		if got := assignments(t, db); !reflect.DeepEqual(got, []string{"web->svc"}) {
			t.Errorf("assignments = %v", got)
		}
		want := map[string]string{"web": "active", "web-long-name": "disabled"}
		if got := resourceStates(t, db); !reflect.DeepEqual(got, want) {
			t.Errorf("resources = %v, want %v", got, want)
		}
	})

	t.Run("a failing service step is named", func(t *testing.T) {
		db := newTestDB(t)
		_ = db.Close()
		err := db.PerformFullCleanup(DefaultCleanupOptions())
		if err == nil || !strings.HasPrefix(err.Error(), "service cleanup failed") {
			t.Fatalf("err = %v, want a service cleanup failure", err)
		}
	})

	t.Run("a failing resource step is named", func(t *testing.T) {
		db := newTestDB(t)
		t.Cleanup(func() { _ = db.Close() })
		mustExec(t, db, `ALTER TABLE resources RENAME TO resources_moved`)
		err := db.PerformFullCleanup(DefaultCleanupOptions())
		if err == nil || !strings.HasPrefix(err.Error(), "resource cleanup failed") {
			t.Fatalf("err = %v, want a resource cleanup failure", err)
		}
	})
}

// TestCleanupDuplicateResourcesReadsTheRouter covers resources with ids of
// their own. Switching the data source to Traefik and back, then starting,
// can find a host with two active copies: the one Pangolin's router has
// always used, with the settings, and one Traefik's redirect router made.
// The copy kept is chosen by router, so the generated id, which sorts at
// random, cannot hand the host to the redirect copy.
func TestCleanupDuplicateResourcesReadsTheRouter(t *testing.T) {
	cases := []struct {
		name            string
		authID, otherID string
	}{
		{name: "the redirect copy sorts first", authID: "f6cc1aab-0000-4000-8000-000000000001", otherID: "0e5a0000-0000-4000-8000-000000000002"},
		{name: "the redirect copy sorts last", authID: "0e5a0000-0000-4000-8000-000000000001", otherID: "f6cc1aab-0000-4000-8000-000000000002"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := newTestDB(t)
			t.Cleanup(func() { _ = db.Close() })
			seedService(t, db, "svc")
			for id, router := range map[string]string{tc.authID: "2-app2-router-auth", tc.otherID: "2-app2-router-redirect"} {
				mustExec(t, db, `INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status) VALUES (?, ?, 'app2.example.test', 'svc', 'org', 'site', 'active')`, id, router)
			}
			if err := db.CleanupDuplicateResources(DefaultCleanupOptions()); err != nil {
				t.Fatalf("CleanupDuplicateResources: %v", err)
			}
			want := map[string]string{tc.authID: "active", tc.otherID: "disabled"}
			if got := resourceStates(t, db); !reflect.DeepEqual(got, want) {
				t.Errorf("resources = %v, want %v", got, want)
			}
		})
	}
}
