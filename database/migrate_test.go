package database

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// olderSchema is the shape of a database written by an earlier release,
// before the columns runPostMigrationUpdates adds existed.
const olderSchema = `
CREATE TABLE resources (
    id TEXT PRIMARY KEY,
    host TEXT NOT NULL,
    service_id TEXT NOT NULL,
    org_id TEXT NOT NULL,
    site_id TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'active',
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE services (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    type TEXT NOT NULL,
    config TEXT NOT NULL,
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE mtls_config (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    enabled INTEGER DEFAULT 0,
    ca_cert TEXT DEFAULT '',
    ca_key TEXT DEFAULT '',
    ca_cert_path TEXT DEFAULT '',
    ca_subject TEXT DEFAULT '',
    ca_expiry TIMESTAMP,
    certs_base_path TEXT DEFAULT '/etc/traefik/certs',
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);
INSERT INTO resources (id, host, service_id, org_id, site_id) VALUES ('r1', 'app.example.com', 's1', 'org', 'site');
INSERT INTO services (id, name, type, config) VALUES ('s1', 's1', 'loadBalancer', '{}');
CREATE TABLE security_config (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    tls_hardening_enabled INTEGER DEFAULT 0,
    secure_headers_enabled INTEGER DEFAULT 0,
    secure_headers_x_content_type_options TEXT DEFAULT 'nosniff',
    secure_headers_x_frame_options TEXT DEFAULT 'SAMEORIGIN',
    secure_headers_x_xss_protection TEXT DEFAULT '1; mode=block',
    secure_headers_hsts TEXT DEFAULT 'max-age=31536000; includeSubDomains',
    secure_headers_referrer_policy TEXT DEFAULT 'strict-origin-when-cross-origin',
    secure_headers_csp TEXT DEFAULT '',
    secure_headers_permissions_policy TEXT DEFAULT '',
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);
INSERT INTO mtls_config (id) VALUES (1);
INSERT INTO security_config (id, tls_hardening_enabled) VALUES (1, 1);
`

// writeOlderDatabase creates a database at path as an earlier release left
// it, plus any extra statements.
func writeOlderDatabase(t *testing.T, path string, extra string) {
	t.Helper()
	raw, err := sql.Open("sqlite3", sqliteDSN(path))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer raw.Close()
	if _, err := raw.Exec(olderSchema + extra); err != nil {
		t.Fatalf("write older schema: %v", err)
	}
}

func columnsOf(t *testing.T, db *DB, table string) map[string]bool {
	t.Helper()
	rows, err := db.Query(`SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		t.Fatalf("table info %s: %v", table, err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan column: %v", err)
		}
		out[name] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate columns: %v", err)
	}
	return out
}

func TestInitDB_UpgradesAnOlderSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "older.db")
	writeOlderDatabase(t, path, "")

	added := map[string][]string{
		"resources": {
			"custom_headers", "router_priority", "router_priority_manual", "source_type",
			"entrypoints", "tls_domains", "tcp_enabled", "tcp_entrypoints", "tcp_sni_rule",
			"mtls_enabled", "mtls_rules", "mtls_request_headers", "mtls_reject_message",
			"mtls_reject_code", "mtls_refresh_interval", "mtls_external_data",
			"tls_hardening_enabled", "secure_headers_enabled", "pangolin_router_id",
		},
		"services":        {"status", "source_type"},
		"mtls_config":     {"middleware_rules", "middleware_request_headers", "middleware_reject_message", "middleware_refresh_interval"},
		"security_config": {"post_quantum_only"},
	}

	// The second start finds everything in place and must change nothing.
	for _, start := range []string{"first start", "second start"} {
		t.Run(start, func(t *testing.T) {
			db, err := InitDB(path)
			if err != nil {
				t.Fatalf("InitDB: %v", err)
			}
			defer db.Close()

			for table, cols := range added {
				have := columnsOf(t, db, table)
				for _, c := range cols {
					if !have[c] {
						t.Errorf("%s.%s is missing", table, c)
					}
				}
			}

			var routerID string
			var priority int
			var entrypoints string
			if err := db.QueryRow(`SELECT pangolin_router_id, router_priority, entrypoints FROM resources WHERE id = 'r1'`).
				Scan(&routerID, &priority, &entrypoints); err != nil {
				t.Fatalf("read r1: %v", err)
			}
			if routerID != "r1" || priority != 100 || entrypoints != "websecure" {
				t.Errorf("r1 = (%q, %d, %q), want (r1, 100, websecure)", routerID, priority, entrypoints)
			}
			var manual int
			if err := db.QueryRow(`SELECT router_priority_manual FROM resources WHERE id = 'r1'`).Scan(&manual); err != nil || manual != 0 {
				t.Errorf("r1 router_priority_manual = %d (%v), want 0: a default priority is not an override", manual, err)
			}
			var status string
			if err := db.QueryRow(`SELECT status FROM services WHERE id = 's1'`).Scan(&status); err != nil {
				t.Fatalf("read s1: %v", err)
			}
			if status != "active" {
				t.Errorf("s1 status = %q, want active", status)
			}
			// The switch starts off, and the settings already there are kept.
			var hardening, pqOnly int
			if err := db.QueryRow(`SELECT tls_hardening_enabled, post_quantum_only FROM security_config WHERE id = 1`).
				Scan(&hardening, &pqOnly); err != nil {
				t.Fatalf("read security_config: %v", err)
			}
			if hardening != 1 || pqOnly != 0 {
				t.Errorf("security_config = (%d, %d), want (1, 0)", hardening, pqOnly)
			}

			for _, index := range []string{"idx_resources_pangolin_router_id", "idx_resources_host", "idx_services_status"} {
				var n int
				if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, index).Scan(&n); err != nil {
					t.Fatalf("look up %s: %v", index, err)
				}
				if n != 1 {
					t.Errorf("index %s is missing", index)
				}
			}
		})
	}
}

func TestInitDB_StopsWhenTheUpgradeFails(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "older.db")
	// Refuse the one UPDATE the upgrade makes, copying ids into the new
	// pangolin_router_id column.
	writeOlderDatabase(t, path, `CREATE TRIGGER refuse_updates BEFORE UPDATE ON resources BEGIN SELECT RAISE(ABORT, 'refused'); END;`)

	db, err := InitDB(path)
	if err == nil {
		_ = db.Close()
		t.Fatal("InitDB succeeded on a database whose upgrade failed")
	}
	if !strings.HasPrefix(err.Error(), "failed to upgrade the database schema") || !strings.Contains(err.Error(), "refused") {
		t.Errorf("err = %v, want the upgrade failure and its cause", err)
	}
	// The column must not be left behind empty, or the next start would
	// skip filling it.
	raw, err := sql.Open("sqlite3", sqliteDSN(path))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer raw.Close()
	if cols := columnsOf(t, &DB{raw}, "resources"); cols["pangolin_router_id"] {
		t.Error("pangolin_router_id was added although filling it failed")
	}
	// The copy taken before migrating is what the operator goes back to.
	if backups := listBackups(t, dir); len(backups) != 1 {
		t.Errorf("backups = %v, want the one taken before migrating", backups)
	}
}

func TestInitDB_CannotOpen(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a-file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, path, wantPrefix string
	}{
		{"a parent that is a file", filepath.Join(file, "db.sqlite"), "failed to create directory"},
		{"a path that is a directory", dir, "failed to ping database"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db, err := InitDB(tc.path)
			if err == nil {
				_ = db.Close()
				t.Fatalf("InitDB(%s) succeeded", tc.path)
			}
			if !strings.HasPrefix(err.Error(), tc.wantPrefix) {
				t.Errorf("err = %v, want prefix %q", err, tc.wantPrefix)
			}
		})
	}
}

// TestInitDB_MigrationsFile covers the schema file the service is shipped
// with: without it, or with one that does not run, nothing may start.
func TestInitDB_MigrationsFile(t *testing.T) {
	cases := []struct {
		name       string
		contents   *string
		wantSuffix string
	}{
		{name: "no schema file anywhere", wantSuffix: "migrations file not found"},
		{name: "a schema file that does not run", contents: ptr("CREATE TABLE ("), wantSuffix: "failed to execute migrations"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			work := t.TempDir()
			t.Chdir(work)
			if tc.contents != nil {
				if err := os.WriteFile(filepath.Join(work, "migrations.sql"), []byte(*tc.contents), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			db, err := InitDB(filepath.Join(t.TempDir(), "fresh.db"))
			if err == nil {
				_ = db.Close()
				t.Fatal("InitDB succeeded without a usable schema")
			}
			if !strings.HasPrefix(err.Error(), "failed to run migrations") || !strings.Contains(err.Error(), tc.wantSuffix) {
				t.Errorf("err = %v, want a migrations failure naming %q", err, tc.wantSuffix)
			}
		})
	}
}

func ptr(s string) *string { return &s }

// TestAddSecurityPostQuantumColumnFailures covers the two ways adding the
// switch can fail: the check cannot run, or the table is not there to alter.
func TestAddSecurityPostQuantumColumnFailures(t *testing.T) {
	tests := []struct {
		name  string
		close bool
		want  string
	}{
		{name: "database closed", close: true, want: "failed to begin the security_config upgrade"},
		{name: "no security_config table", want: "failed to add security_config.post_quantum_only"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw, err := sql.Open("sqlite3", sqliteDSN(filepath.Join(t.TempDir(), "empty.db")))
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			defer raw.Close()
			if tt.close {
				_ = raw.Close()
			}
			err = addSecurityPostQuantumColumn(raw)
			if err == nil || !strings.HasPrefix(err.Error(), tt.want) {
				t.Errorf("err = %v, want %q", err, tt.want)
			}
		})
	}
}

// TestInitDB_KeepsPrioritiesSetIn3x covers an upgrade from 3.x, which had
// router_priority but no manual flag and gave every Pangolin resource 200.
// A priority the operator changed must come through as a manual override, or
// the first sync replaces it with Pangolin's value.
func TestInitDB_KeepsPrioritiesSetIn3x(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v3.db")
	writeOlderDatabase(t, path, `
ALTER TABLE resources ADD COLUMN router_priority INTEGER DEFAULT 200;
ALTER TABLE resources ADD COLUMN source_type TEXT DEFAULT '';
UPDATE resources SET router_priority = 200 WHERE id = 'r1';
INSERT INTO resources (id, host, service_id, org_id, site_id, router_priority, source_type) VALUES
  ('changed', 'b.example.com', 's1', 'org', 'site', 333, 'pangolin'),
  ('changed-no-source', 'c.example.com', 's1', 'org', 'site', 50, ''),
  ('from-traefik', 'd.example.com', 's1', 'org', 'site', 333, 'traefik'),
  ('set-to-100', 'e.example.com', 's1', 'org', 'site', 100, 'pangolin');
`)
	db, err := InitDB(path)
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	want := map[string]int{"r1": 0, "changed": 1, "changed-no-source": 1, "from-traefik": 0, "set-to-100": 0}
	for id, manual := range want {
		var got, priority int
		if err := db.QueryRow(`SELECT router_priority_manual, router_priority FROM resources WHERE id = ?`, id).Scan(&got, &priority); err != nil {
			t.Fatalf("read %s: %v", id, err)
		}
		if got != manual {
			t.Errorf("%s (priority %d): router_priority_manual = %d, want %d", id, priority, got, manual)
		}
	}
}

// TestAddColumnsIsAllOrNothing covers an upgrade interrupted inside a step:
// a backfill that fails takes back the columns of its step, so the next
// start sees them missing and does the whole step again.
func TestAddColumnsIsAllOrNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "older.db")
	writeOlderDatabase(t, path, `ALTER TABLE resources ADD COLUMN router_priority INTEGER DEFAULT 200;
ALTER TABLE resources ADD COLUMN source_type TEXT DEFAULT '';
INSERT INTO resources (id, host, service_id, org_id, site_id, router_priority, source_type) VALUES
  ('changed', 'b.example.com', 's1', 'org', 'site', 333, 'pangolin');`)
	raw, err := sql.Open("sqlite3", sqliteDSN(path))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer raw.Close()

	stopped := errors.New("stopped")
	_, err = addColumns(raw, "resources", []column{{"router_priority_manual", "INTEGER DEFAULT 0"}, {"pangolin_router_id", "TEXT"}},
		func(tx *sql.Tx, added map[string]bool) error {
			if err := backfillRouterColumns(tx, added); err != nil {
				return err
			}
			return stopped
		})
	if !errors.Is(err, stopped) {
		t.Fatalf("err = %v, want the stop", err)
	}
	db := &DB{DB: raw}
	if got := columnsOf(t, db, "resources"); got["router_priority_manual"] || got["pangolin_router_id"] {
		t.Fatalf("columns after a failed step = %v, want neither router column", got)
	}

	if err := addResourceRouterIDColumns(raw); err != nil {
		t.Fatalf("the step run again: %v", err)
	}
	var manual int
	var routerID string
	if err := raw.QueryRow(`SELECT router_priority_manual, pangolin_router_id FROM resources WHERE id = 'changed'`).Scan(&manual, &routerID); err != nil {
		t.Fatalf("read: %v", err)
	}
	if manual != 1 || routerID != "changed" {
		t.Errorf("after the step ran again: manual %d, router id %q; want 1 and the resource id", manual, routerID)
	}
}

// TestAddColumnsChecksEachColumn covers a database left with only some of a
// step's columns: each missing one is added, and a backfill runs only for the
// columns this run added.
func TestAddColumnsChecksEachColumn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "partial.db")
	writeOlderDatabase(t, path, `ALTER TABLE resources ADD COLUMN entrypoints TEXT DEFAULT 'websecure';
ALTER TABLE resources ADD COLUMN tls_domains TEXT DEFAULT '';
ALTER TABLE resources ADD COLUMN router_priority INTEGER DEFAULT 200;
ALTER TABLE resources ADD COLUMN source_type TEXT DEFAULT '';
ALTER TABLE resources ADD COLUMN router_priority_manual INTEGER DEFAULT 0;
INSERT INTO resources (id, host, service_id, org_id, site_id, router_priority, source_type) VALUES
  ('changed', 'b.example.com', 's1', 'org', 'site', 333, 'pangolin');`)
	raw, err := sql.Open("sqlite3", sqliteDSN(path))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer raw.Close()
	db := &DB{DB: raw}

	if err := addResourceRoutingColumns(raw); err != nil {
		t.Fatalf("routing columns: %v", err)
	}
	got := columnsOf(t, db, "resources")
	for _, name := range []string{"custom_headers", "tcp_enabled", "tcp_entrypoints", "tcp_sni_rule"} {
		if !got[name] {
			t.Errorf("column %s was not added next to the routing columns already there", name)
		}
	}

	if err := addResourceRouterIDColumns(raw); err != nil {
		t.Fatalf("router columns: %v", err)
	}
	var manual int
	var routerID string
	if err := raw.QueryRow(`SELECT router_priority_manual, pangolin_router_id FROM resources WHERE id = 'changed'`).Scan(&manual, &routerID); err != nil {
		t.Fatalf("read: %v", err)
	}
	if manual != 0 || routerID != "changed" {
		t.Errorf("manual %d, router id %q; want the existing flag left alone and the router id filled", manual, routerID)
	}
}

// TestDropStoredMTLSSecrets covers the upgrade that removes the root CA key
// and the .p12 password hints earlier releases kept.
func TestDropStoredMTLSSecrets(t *testing.T) {
	db := newTestDB(t)
	mustExec(t, db, `UPDATE mtls_config SET ca_root_key = 'old root key' WHERE id = 1`)
	mustExec(t, db, `INSERT INTO mtls_clients (id, name, cert, key, p12_password_hint) VALUES ('c1', 'laptop', '', '', 'p***d')`)
	for _, drop := range []func(*sql.DB) error{dropMTLSRootKey, dropMTLSPasswordHints} {
		if err := drop(db.DB); err != nil {
			t.Fatal(err)
		}
		// A second run changes nothing.
		if err := drop(db.DB); err != nil {
			t.Fatal(err)
		}
	}
	var rootKey, hint string
	if err := db.QueryRow(`SELECT ca_root_key FROM mtls_config WHERE id = 1`).Scan(&rootKey); err != nil || rootKey != "" {
		t.Errorf("ca_root_key = %q, %v; want it removed", rootKey, err)
	}
	if err := db.QueryRow(`SELECT p12_password_hint FROM mtls_clients WHERE id = 'c1'`).Scan(&hint); err != nil || hint != "" {
		t.Errorf("p12_password_hint = %q, %v; want it removed", hint, err)
	}

	raw, err := sql.Open("sqlite3", sqliteDSN(filepath.Join(t.TempDir(), "empty.db")))
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if err := dropMTLSRootKey(raw); err == nil || !strings.Contains(err.Error(), "root CA key") {
		t.Errorf("dropMTLSRootKey() with no table: error = %v", err)
	}
	if err := dropMTLSPasswordHints(raw); err == nil || !strings.Contains(err.Error(), "password hints") {
		t.Errorf("dropMTLSPasswordHints() with no table: error = %v", err)
	}
}
