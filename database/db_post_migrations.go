package database

import (
	"database/sql"
	"fmt"
	"log/slog"
)

// Post-migration steps for the resources table. The steps for the other tables
// are in db_post_migrations_other_tables.go.

// addResourceRoutingColumns adds the custom header, priority, source and routing columns to resources.
func addResourceRoutingColumns(db *sql.DB) error {
	// Check if existing resources table is missing any of our columns
	// Check for the custom_headers column
	var hasCustomHeadersColumn bool
	err := db.QueryRow(`
		SELECT COUNT(*) > 0 
		FROM pragma_table_info('resources') 
		WHERE name = 'custom_headers'
	`).Scan(&hasCustomHeadersColumn)

	if err != nil {
		return fmt.Errorf("failed to check if custom_headers column exists: %w", err)
	}

	// If the column doesn't exist, we need to add it to the existing table
	if !hasCustomHeadersColumn {
		slog.Debug("adding a database column", "column", "custom_headers", "table", "resources")

		if _, err := db.Exec("ALTER TABLE resources ADD COLUMN custom_headers TEXT DEFAULT ''"); err != nil {
			return fmt.Errorf("failed to add custom_headers column: %w", err)
		}

	}
	// Check for router_priority column
	var hasRouterPriorityColumn bool
	err = db.QueryRow(`
		SELECT COUNT(*) > 0 
		FROM pragma_table_info('resources') 
		WHERE name = 'router_priority'
	`).Scan(&hasRouterPriorityColumn)

	if err != nil {
		return fmt.Errorf("failed to check if router_priority column exists: %w", err)
	}

	// If the column doesn't exist, add it
	if !hasRouterPriorityColumn {
		slog.Debug("adding a database column", "column", "router_priority", "table", "resources")

		if _, err := db.Exec("ALTER TABLE resources ADD COLUMN router_priority INTEGER DEFAULT 100"); err != nil {
			return fmt.Errorf("failed to add router_priority column: %w", err)
		}

	}
	// Check for entrypoints column as well (from previous migration)
	var hasEntrypointsColumn bool
	err = db.QueryRow(`
		SELECT COUNT(*) > 0 
		FROM pragma_table_info('resources') 
		WHERE name = 'entrypoints'
	`).Scan(&hasEntrypointsColumn)

	if err != nil {
		return fmt.Errorf("failed to check if entrypoints column exists: %w", err)
	}

	// Check for source_type column
	var hasSourceTypeColumn bool
	err = db.QueryRow(`
    SELECT COUNT(*) > 0 
    FROM pragma_table_info('resources') 
    WHERE name = 'source_type'
`).Scan(&hasSourceTypeColumn)

	if err != nil {
		return fmt.Errorf("failed to check if source_type column exists: %w", err)
	}

	// If the column doesn't exist, add it
	if !hasSourceTypeColumn {
		slog.Debug("adding a database column", "column", "source_type", "table", "resources")

		if _, err := db.Exec("ALTER TABLE resources ADD COLUMN source_type TEXT DEFAULT ''"); err != nil {
			return fmt.Errorf("failed to add source_type column: %w", err)
		}

	}

	// If the column doesn't exist, add the routing columns too
	if !hasEntrypointsColumn {
		slog.Debug("adding the routing columns to the resources table")

		// Add columns for HTTP routing
		if _, err := db.Exec("ALTER TABLE resources ADD COLUMN entrypoints TEXT DEFAULT 'websecure'"); err != nil {
			return fmt.Errorf("failed to add entrypoints column: %w", err)
		}

		// Add columns for TLS certificate configuration
		if _, err := db.Exec("ALTER TABLE resources ADD COLUMN tls_domains TEXT DEFAULT ''"); err != nil {
			return fmt.Errorf("failed to add tls_domains column: %w", err)
		}

		// Add columns for TCP SNI routing
		if _, err := db.Exec("ALTER TABLE resources ADD COLUMN tcp_enabled INTEGER DEFAULT 0"); err != nil {
			return fmt.Errorf("failed to add tcp_enabled column: %w", err)
		}

		if _, err := db.Exec("ALTER TABLE resources ADD COLUMN tcp_entrypoints TEXT DEFAULT 'tcp'"); err != nil {
			return fmt.Errorf("failed to add tcp_entrypoints column: %w", err)
		}

		if _, err := db.Exec("ALTER TABLE resources ADD COLUMN tcp_sni_rule TEXT DEFAULT ''"); err != nil {
			return fmt.Errorf("failed to add tcp_sni_rule column: %w", err)
		}

	}
	return nil
}

// addResourceMTLSColumns adds the per-resource mTLS columns to resources.
func addResourceMTLSColumns(db *sql.DB) error {
	var err error
	// Check for mtls_enabled column (for mTLS per-resource)
	var hasMTLSEnabledColumn bool
	err = db.QueryRow(`
		SELECT COUNT(*) > 0
		FROM pragma_table_info('resources')
		WHERE name = 'mtls_enabled'
	`).Scan(&hasMTLSEnabledColumn)

	if err != nil {
		return fmt.Errorf("failed to check if mtls_enabled column exists: %w", err)
	}

	// If the column doesn't exist, add it
	if !hasMTLSEnabledColumn {
		slog.Debug("adding a database column", "column", "mtls_enabled", "table", "resources")

		if _, err := db.Exec("ALTER TABLE resources ADD COLUMN mtls_enabled INTEGER DEFAULT 0"); err != nil {
			return fmt.Errorf("failed to add mtls_enabled column: %w", err)
		}

	}

	// Check for per-resource mtlswhitelist columns
	var hasMTLSRulesColumn bool
	err = db.QueryRow(`
		SELECT COUNT(*) > 0
		FROM pragma_table_info('resources')
		WHERE name = 'mtls_rules'
	`).Scan(&hasMTLSRulesColumn)
	if err != nil {
		return fmt.Errorf("failed to check if mtls_rules column exists: %w", err)
	}
	if !hasMTLSRulesColumn {
		slog.Debug("adding a database column", "column", "mtls_rules", "table", "resources")
		if _, err := db.Exec("ALTER TABLE resources ADD COLUMN mtls_rules TEXT DEFAULT ''"); err != nil {
			return fmt.Errorf("failed to add mtls_rules column: %w", err)
		}
	}

	var hasMTLSRequestHeadersColumn bool
	err = db.QueryRow(`
		SELECT COUNT(*) > 0
		FROM pragma_table_info('resources')
		WHERE name = 'mtls_request_headers'
	`).Scan(&hasMTLSRequestHeadersColumn)
	if err != nil {
		return fmt.Errorf("failed to check if mtls_request_headers column exists: %w", err)
	}
	if !hasMTLSRequestHeadersColumn {
		slog.Debug("adding a database column", "column", "mtls_request_headers", "table", "resources")
		if _, err := db.Exec("ALTER TABLE resources ADD COLUMN mtls_request_headers TEXT DEFAULT ''"); err != nil {
			return fmt.Errorf("failed to add mtls_request_headers column: %w", err)
		}
	}

	var hasMTLSRejectMessageColumn bool
	err = db.QueryRow(`
		SELECT COUNT(*) > 0
		FROM pragma_table_info('resources')
		WHERE name = 'mtls_reject_message'
	`).Scan(&hasMTLSRejectMessageColumn)
	if err != nil {
		return fmt.Errorf("failed to check if mtls_reject_message column exists: %w", err)
	}
	if !hasMTLSRejectMessageColumn {
		slog.Debug("adding a database column", "column", "mtls_reject_message", "table", "resources")
		if _, err := db.Exec("ALTER TABLE resources ADD COLUMN mtls_reject_message TEXT DEFAULT ''"); err != nil {
			return fmt.Errorf("failed to add mtls_reject_message column: %w", err)
		}
	}

	var hasMTLSRejectCodeColumn bool
	err = db.QueryRow(`
		SELECT COUNT(*) > 0
		FROM pragma_table_info('resources')
		WHERE name = 'mtls_reject_code'
	`).Scan(&hasMTLSRejectCodeColumn)
	if err != nil {
		return fmt.Errorf("failed to check if mtls_reject_code column exists: %w", err)
	}
	if !hasMTLSRejectCodeColumn {
		slog.Debug("adding a database column", "column", "mtls_reject_code", "table", "resources")
		if _, err := db.Exec("ALTER TABLE resources ADD COLUMN mtls_reject_code INTEGER DEFAULT 403"); err != nil {
			return fmt.Errorf("failed to add mtls_reject_code column: %w", err)
		}
	}

	var hasMTLSRefreshIntervalColumn bool
	err = db.QueryRow(`
		SELECT COUNT(*) > 0
		FROM pragma_table_info('resources')
		WHERE name = 'mtls_refresh_interval'
	`).Scan(&hasMTLSRefreshIntervalColumn)
	if err != nil {
		return fmt.Errorf("failed to check if mtls_refresh_interval column exists: %w", err)
	}
	if !hasMTLSRefreshIntervalColumn {
		slog.Debug("adding a database column", "column", "mtls_refresh_interval", "table", "resources")
		if _, err := db.Exec("ALTER TABLE resources ADD COLUMN mtls_refresh_interval TEXT DEFAULT ''"); err != nil {
			return fmt.Errorf("failed to add mtls_refresh_interval column: %w", err)
		}
	}

	var hasMTLSExternalDataColumn bool
	err = db.QueryRow(`
		SELECT COUNT(*) > 0
		FROM pragma_table_info('resources')
		WHERE name = 'mtls_external_data'
	`).Scan(&hasMTLSExternalDataColumn)
	if err != nil {
		return fmt.Errorf("failed to check if mtls_external_data column exists: %w", err)
	}
	if !hasMTLSExternalDataColumn {
		slog.Debug("adding a database column", "column", "mtls_external_data", "table", "resources")
		if _, err := db.Exec("ALTER TABLE resources ADD COLUMN mtls_external_data TEXT DEFAULT ''"); err != nil {
			return fmt.Errorf("failed to add mtls_external_data column: %w", err)
		}
	}
	return nil
}

// addResourceSecurityColumns adds the TLS hardening and secure headers switches to resources.
func addResourceSecurityColumns(db *sql.DB) error {
	var err error
	// Check for tls_hardening_enabled column in resources table
	var hasTLSHardeningColumn bool
	err = db.QueryRow(`
		SELECT COUNT(*) > 0
		FROM pragma_table_info('resources')
		WHERE name = 'tls_hardening_enabled'
	`).Scan(&hasTLSHardeningColumn)
	if err != nil {
		return fmt.Errorf("failed to check if tls_hardening_enabled column exists: %w", err)
	}
	if !hasTLSHardeningColumn {
		slog.Debug("adding a database column", "column", "tls_hardening_enabled", "table", "resources")
		if _, err := db.Exec("ALTER TABLE resources ADD COLUMN tls_hardening_enabled INTEGER DEFAULT 0"); err != nil {
			return fmt.Errorf("failed to add tls_hardening_enabled column: %w", err)
		}
	}

	// Check for secure_headers_enabled column in resources table
	var hasSecureHeadersColumn bool
	err = db.QueryRow(`
		SELECT COUNT(*) > 0
		FROM pragma_table_info('resources')
		WHERE name = 'secure_headers_enabled'
	`).Scan(&hasSecureHeadersColumn)
	if err != nil {
		return fmt.Errorf("failed to check if secure_headers_enabled column exists: %w", err)
	}
	if !hasSecureHeadersColumn {
		slog.Debug("adding a database column", "column", "secure_headers_enabled", "table", "resources")
		if _, err := db.Exec("ALTER TABLE resources ADD COLUMN secure_headers_enabled INTEGER DEFAULT 0"); err != nil {
			return fmt.Errorf("failed to add secure_headers_enabled column: %w", err)
		}
	}
	return nil
}

// addResourceRouterIDColumns adds the manual priority flag and the Pangolin router id to resources, with the indexes for the lookups by router id and by host.
func addResourceRouterIDColumns(db *sql.DB) error {
	var err error
	// Check for router_priority_manual column in resources table
	// This tracks whether the priority was manually set by user (1) or from Pangolin (0)
	var hasRouterPriorityManualColumn bool
	err = db.QueryRow(`
		SELECT COUNT(*) > 0
		FROM pragma_table_info('resources')
		WHERE name = 'router_priority_manual'
	`).Scan(&hasRouterPriorityManualColumn)
	if err != nil {
		return fmt.Errorf("failed to check if router_priority_manual column exists: %w", err)
	}
	if !hasRouterPriorityManualColumn {
		slog.Debug("adding a database column", "column", "router_priority_manual", "table", "resources")
		if _, err := db.Exec("ALTER TABLE resources ADD COLUMN router_priority_manual INTEGER DEFAULT 0"); err != nil {
			return fmt.Errorf("failed to add router_priority_manual column: %w", err)
		}
		// Releases before this column (3.x) gave every Pangolin resource the
		// priority 200 and changed it only when the operator did, and a
		// database older still gets 100 from the column added above. Any
		// other value on such a resource is the operator's own, so it is
		// marked manual; otherwise the next sync would replace it with
		// Pangolin's.
		res, err := db.Exec(`UPDATE resources SET router_priority_manual = 1
			WHERE router_priority IS NOT NULL AND router_priority NOT IN (100, 200)
			AND COALESCE(source_type, '') IN ('', 'pangolin')`)
		if err != nil {
			return fmt.Errorf("failed to keep the router priorities set before the upgrade: %w", err)
		}
		if n, _ := res.RowsAffected(); n > 0 {
			slog.Info("router priorities set before the upgrade are kept as manual overrides", "resources", n)
		}
	}

	// Check for pangolin_router_id column in resources table
	// This stores the Pangolin router ID separately from our internal UUID
	var hasPangolinRouterIDColumn bool
	err = db.QueryRow(`
		SELECT COUNT(*) > 0
		FROM pragma_table_info('resources')
		WHERE name = 'pangolin_router_id'
	`).Scan(&hasPangolinRouterIDColumn)
	if err != nil {
		return fmt.Errorf("failed to check if pangolin_router_id column exists: %w", err)
	}
	if !hasPangolinRouterIDColumn {
		slog.Debug("adding a database column", "column", "pangolin_router_id", "table", "resources")
		if err := addPangolinRouterID(db); err != nil {
			return err
		}
	}

	// Indexes for the lookups by Pangolin router id and by host.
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
