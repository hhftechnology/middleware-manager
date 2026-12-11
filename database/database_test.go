package database

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestDB(t *testing.T) *DB {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	db, err := InitDB(dbPath)
	if err != nil {
		t.Fatalf("failed to init temp db: %v", err)
	}
	return db
}

func mustExec(t *testing.T, db *DB, query string, args ...interface{}) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatalf("exec failed: %v", err)
	}
}

func TestWithTransactionCommitAndRollback(t *testing.T) {
	db := newTestDB(t)
	defer db.Close()

	mustExec(t, db, `CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT)`)

	if err := db.WithTransaction(func(tx *sql.Tx) error {
		_, err := tx.Exec("INSERT INTO items (name) VALUES (?)", "ok")
		return err
	}); err != nil {
		t.Fatalf("commit transaction failed: %v", err)
	}

	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM items").Scan(&count); err != nil {
		t.Fatalf("count query failed: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 row after commit, got %d", count)
	}

	// Force a rollback by returning an error from the TxFn.
	_ = db.WithTransaction(func(tx *sql.Tx) error {
		if _, err := tx.Exec("INSERT INTO items (name) VALUES (?)", "rollback"); err != nil {
			return err
		}
		return errors.New("boom")
	})

	if err := db.QueryRow("SELECT COUNT(*) FROM items").Scan(&count); err != nil {
		t.Fatalf("count query failed: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected rollback to keep 1 row, got %d", count)
	}
}

func TestWithTimeoutTransaction(t *testing.T) {
	db := newTestDB(t)
	defer db.Close()

	err := db.WithTimeoutTransaction(context.Background(), 10*time.Millisecond, func(tx *sql.Tx) error {
		time.Sleep(50 * time.Millisecond)
		_, execErr := tx.Exec("SELECT 1")
		return execErr
	})

	if err == nil || !strings.Contains(err.Error(), "transaction timed out") {
		t.Fatalf("expected timeout error, got %v", err)
	}
}

func TestCleanupDuplicateServices(t *testing.T) {
	db := newTestDB(t)
	defer db.Close()

	// Seed duplicate services and a relationship.
	mustExec(t, db, `INSERT INTO services (id, name, type, config) VALUES (?, ?, ?, ?)`,
		"svc@file", "svc", "loadBalancer", "{}")
	mustExec(t, db, `INSERT INTO services (id, name, type, config) VALUES (?, ?, ?, ?)`,
		"svc", "svc", "loadBalancer", "{}")
	mustExec(t, db, `INSERT INTO services (id, name, type, config) VALUES (?, ?, ?, ?)`,
		"other", "other", "loadBalancer", "{}")

	mustExec(t, db, `INSERT INTO resources (id, host, service_id, org_id, site_id, status) VALUES (?, ?, ?, ?, ?, ?)`,
		"res1", "example.com", "svc@file", "org", "site", "active")
	mustExec(t, db, `INSERT INTO resource_services (resource_id, service_id) VALUES (?, ?)`,
		"res1", "svc@file")

	if err := db.CleanupDuplicateServices(DefaultCleanupOptions()); err != nil {
		t.Fatalf("cleanup failed: %v", err)
	}

	// Only the unsuffixed service should remain.
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM services WHERE id LIKE 'svc%'`).Scan(&count); err != nil {
		t.Fatalf("count query failed: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 svc* row after cleanup, got %d", count)
	}

	var remainingID string
	if err := db.QueryRow(`SELECT id FROM services WHERE id LIKE 'svc%'`).Scan(&remainingID); err != nil {
		t.Fatalf("select failed: %v", err)
	}
	if remainingID != "svc" {
		t.Fatalf("expected svc to remain, got %s", remainingID)
	}

	// Relationship to deleted service should be gone.
	if err := db.QueryRow(`SELECT COUNT(*) FROM resource_services`).Scan(&count); err != nil {
		t.Fatalf("resource_services count failed: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected relationships cleaned up, got %d", count)
	}
}

// TestSQLiteDSN checks the shape of the connection string, because two of its
// details are silently load-bearing: the "file:" scheme, without which the
// driver discards the query string, and this driver's "_pragma(value)"
// spelling, which another driver would accept and ignore.
func TestSQLiteDSN(t *testing.T) {
	tests := []struct {
		name    string
		path    string
		wantHas []string
	}{
		{
			name:    "absolute path",
			path:    "/data/middleware.db",
			wantHas: []string{"file:/data/middleware.db?", "_pragma=busy_timeout%285000%29", "_pragma=journal_mode%28wal%29", "_pragma=synchronous%28normal%29"},
		},
		{
			name:    "relative path",
			path:    "middleware.db",
			wantHas: []string{"file:middleware.db?"},
		},
		{
			// A space, "?" or "#" in the path must not terminate the path or be
			// read as query, which is why the DSN is built through url.URL
			// rather than string concatenation.
			name:    "path needing escaping",
			path:    "/var/my data/db?x#y.db",
			wantHas: []string{"%20", "%3F", "%23"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := sqliteDSN(tt.path)
			if !strings.HasPrefix(got, "file:") {
				t.Errorf("sqliteDSN(%q) = %q, must start with the file: scheme", tt.path, got)
			}
			for _, want := range tt.wantHas {
				if !strings.Contains(got, want) {
					t.Errorf("sqliteDSN(%q) = %q, want it to contain %q", tt.path, got, want)
				}
			}
		})
	}
}

// TestInitDB_ConnectionPragmas asserts the settings that actually take effect on
// a live connection, not the ones the DSN asks for.
//
// This guards two regressions that both present as a working database:
// swapping the SQLite driver, which changes how pragmas are spelled and makes a
// stale DSN a no-op, and moving the settings to a PRAGMA statement issued after
// opening, which configures one pooled connection and leaves the others on
// their defaults. It therefore samples several connections held open at once
// and requires them to agree.
func TestInitDB_ConnectionPragmas(t *testing.T) {
	db := newTestDB(t)

	const conns = 4
	db.SetMaxOpenConns(conns)

	type sample struct {
		journalMode string
		busyTimeout int
		synchronous int
	}

	// Hold every connection open simultaneously so the pool is forced to create
	// distinct ones rather than handing back the same configured connection.
	ctx := context.Background()
	held := make([]*sql.Conn, 0, conns)
	t.Cleanup(func() {
		for _, c := range held {
			_ = c.Close()
		}
	})
	for range conns {
		c, err := db.Conn(ctx)
		if err != nil {
			t.Fatalf("db.Conn() error = %v", err)
		}
		held = append(held, c)
	}

	samples := make([]sample, 0, conns)
	for i, c := range held {
		var s sample
		if err := c.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&s.journalMode); err != nil {
			t.Fatalf("conn %d: reading journal_mode: %v", i, err)
		}
		if err := c.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&s.busyTimeout); err != nil {
			t.Fatalf("conn %d: reading busy_timeout: %v", i, err)
		}
		if err := c.QueryRowContext(ctx, "PRAGMA synchronous").Scan(&s.synchronous); err != nil {
			t.Fatalf("conn %d: reading synchronous: %v", i, err)
		}
		samples = append(samples, s)
	}

	for i, s := range samples {
		if !strings.EqualFold(s.journalMode, "wal") {
			t.Errorf("conn %d: journal_mode = %q, want wal; the DSN pragmas are not being applied", i, s.journalMode)
		}
		if s.busyTimeout != 5000 {
			t.Errorf("conn %d: busy_timeout = %d, want 5000; this connection did not get the DSN pragmas", i, s.busyTimeout)
		}
		// PRAGMA synchronous reports an integer: 1 is NORMAL, 2 is FULL.
		if s.synchronous != 1 {
			t.Errorf("conn %d: synchronous = %d, want 1 (NORMAL)", i, s.synchronous)
		}
	}
}
