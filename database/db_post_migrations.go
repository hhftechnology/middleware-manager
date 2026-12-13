package database

import (
	"database/sql"
	"fmt"
	"log/slog"
)

// Post-migration steps for the resources table. The steps for the other tables
// are in db_post_migrations_other_tables.go. Each step is one call to
// addColumns, which checks every column on its own and adds the missing ones
// together with any backfill in one transaction, so an interrupted upgrade
// leaves either all of a step or none of it.

// column is a column a post-migration step makes sure exists.
type column struct {
	name       string
	definition string
}

// columnBackfill fills new columns in the same transaction that added them.
// added holds the names of the columns this run added.
type columnBackfill func(tx *sql.Tx, added map[string]bool) error

// addColumns adds each column the table does not have yet and runs backfill,
// all in one transaction. It returns the columns it added. table and the
// columns are fixed strings in this package, never input.
func addColumns(db *sql.DB, table string, columns []column, backfill columnBackfill) (map[string]bool, error) {
	tx, err := db.Begin()
	if err != nil {
		return nil, fmt.Errorf("failed to begin the %s upgrade: %w", table, err)
	}
	defer func() { _ = tx.Rollback() }()

	added := map[string]bool{}
	for _, col := range columns {
		var has bool
		if err := tx.QueryRow(`SELECT COUNT(*) > 0 FROM pragma_table_info(?) WHERE name = ?`, table, col.name).Scan(&has); err != nil {
			return nil, fmt.Errorf("failed to check if %s.%s exists: %w", table, col.name, err)
		}
		if has {
			continue
		}
		slog.Debug("adding a database column", "column", col.name, "table", table)
		if _, err := tx.Exec("ALTER TABLE " + table + " ADD COLUMN " + col.name + " " + col.definition); err != nil {
			return nil, fmt.Errorf("failed to add %s.%s: %w", table, col.name, err)
		}
		added[col.name] = true
	}
	if backfill != nil && len(added) > 0 {
		if err := backfill(tx, added); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to commit the %s upgrade: %w", table, err)
	}
	return added, nil
}

// addResourceRoutingColumns adds the custom header, priority, source and routing columns to resources.
func addResourceRoutingColumns(db *sql.DB) error {
	_, err := addColumns(db, "resources", []column{
		{"custom_headers", "TEXT DEFAULT ''"},
		{"router_priority", "INTEGER DEFAULT 100"},
		{"source_type", "TEXT DEFAULT ''"},
		{"entrypoints", "TEXT DEFAULT 'websecure'"},
		{"tls_domains", "TEXT DEFAULT ''"},
		{"tcp_enabled", "INTEGER DEFAULT 0"},
		{"tcp_entrypoints", "TEXT DEFAULT 'tcp'"},
		{"tcp_sni_rule", "TEXT DEFAULT ''"},
	}, nil)
	return err
}

// addResourceMTLSColumns adds the per-resource mTLS columns to resources.
func addResourceMTLSColumns(db *sql.DB) error {
	_, err := addColumns(db, "resources", []column{
		{"mtls_enabled", "INTEGER DEFAULT 0"},
		{"mtls_rules", "TEXT DEFAULT ''"},
		{"mtls_request_headers", "TEXT DEFAULT ''"},
		{"mtls_reject_message", "TEXT DEFAULT ''"},
		{"mtls_reject_code", "INTEGER DEFAULT 403"},
		{"mtls_refresh_interval", "TEXT DEFAULT ''"},
		{"mtls_external_data", "TEXT DEFAULT ''"},
	}, nil)
	return err
}

// addResourceSecurityColumns adds the TLS hardening and secure headers switches to resources.
func addResourceSecurityColumns(db *sql.DB) error {
	_, err := addColumns(db, "resources", []column{
		{"tls_hardening_enabled", "INTEGER DEFAULT 0"},
		{"secure_headers_enabled", "INTEGER DEFAULT 0"},
	}, nil)
	return err
}

// addResourceRouterIDColumns adds the manual priority flag and the Pangolin
// router id to resources, each with its backfill, then the indexes for the
// lookups by router id and by host.
func addResourceRouterIDColumns(db *sql.DB) error {
	added, err := addColumns(db, "resources", []column{
		// Whether the priority was set by the operator (1) or comes from Pangolin (0).
		{"router_priority_manual", "INTEGER DEFAULT 0"},
		// The Pangolin router id, apart from this service's own id.
		{"pangolin_router_id", "TEXT"},
	}, backfillRouterColumns)
	if err != nil {
		return err
	}
	if added["router_priority_manual"] {
		slog.Debug("router priorities set before the upgrade are kept as manual overrides")
	}

	for _, stmt := range []string{
		"CREATE INDEX IF NOT EXISTS idx_resources_pangolin_router_id ON resources(pangolin_router_id)",
		"CREATE INDEX IF NOT EXISTS idx_resources_host ON resources(host)",
	} {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("failed to create index: %w", err)
		}
	}
	return nil
}

// backfillRouterColumns fills the two router columns when they are new.
//
// Releases before router_priority_manual (3.x) gave every Pangolin resource
// the priority 200 and changed it only when the operator did, and a database
// older still got 100 from router_priority. Any other value on such a
// resource is the operator's own, so it is marked manual; otherwise the next
// sync would replace it with Pangolin's.
//
// Each existing resource's id is the router id it was created from, so it is
// copied into pangolin_router_id; left empty, the watcher would not recognise
// any existing resource.
func backfillRouterColumns(tx *sql.Tx, added map[string]bool) error {
	if added["router_priority_manual"] {
		res, err := tx.Exec(`UPDATE resources SET router_priority_manual = 1
			WHERE router_priority IS NOT NULL AND router_priority NOT IN (100, 200)
			AND COALESCE(source_type, '') IN ('', 'pangolin')`)
		if err != nil {
			return fmt.Errorf("failed to keep the router priorities set before the upgrade: %w", err)
		}
		if n, _ := res.RowsAffected(); n > 0 {
			slog.Info("router priorities set before the upgrade are kept as manual overrides", "resources", n)
		}
	}
	if added["pangolin_router_id"] {
		if _, err := tx.Exec("UPDATE resources SET pangolin_router_id = id WHERE pangolin_router_id IS NULL"); err != nil {
			return fmt.Errorf("failed to copy resource ids into pangolin_router_id: %w", err)
		}
	}
	return nil
}
