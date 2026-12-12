package database

import (
	"database/sql"
	"fmt"
	"log"
	"log/slog"
)

// addMTLSMiddlewareColumns adds the mtlswhitelist middleware settings to mtls_config.
func addMTLSMiddlewareColumns(db *sql.DB) error {
	var err error
	// Check for middleware config columns in mtls_config table
	var hasMTLSMiddlewareRulesColumn bool
	err = db.QueryRow(`
		SELECT COUNT(*) > 0
		FROM pragma_table_info('mtls_config')
		WHERE name = 'middleware_rules'
	`).Scan(&hasMTLSMiddlewareRulesColumn)

	if err != nil {
		return fmt.Errorf("failed to check if middleware_rules column exists: %w", err)
	}

	// If middleware config columns don't exist, add them
	if !hasMTLSMiddlewareRulesColumn {
		log.Println("Adding middleware config columns to mtls_config table")

		if _, err := db.Exec("ALTER TABLE mtls_config ADD COLUMN middleware_rules TEXT DEFAULT ''"); err != nil {
			return fmt.Errorf("failed to add middleware_rules column: %w", err)
		}
		if _, err := db.Exec("ALTER TABLE mtls_config ADD COLUMN middleware_request_headers TEXT DEFAULT ''"); err != nil {
			return fmt.Errorf("failed to add middleware_request_headers column: %w", err)
		}
		if _, err := db.Exec("ALTER TABLE mtls_config ADD COLUMN middleware_reject_message TEXT DEFAULT 'Access denied: Valid client certificate required'"); err != nil {
			return fmt.Errorf("failed to add middleware_reject_message column: %w", err)
		}
		if _, err := db.Exec("ALTER TABLE mtls_config ADD COLUMN middleware_refresh_interval INTEGER DEFAULT 300"); err != nil {
			return fmt.Errorf("failed to add middleware_refresh_interval column: %w", err)
		}

		log.Println("Successfully added middleware config columns")
	}
	return nil
}

// addServiceSyncColumns adds the sync status and origin to services, with the index on status.
func addServiceSyncColumns(db *sql.DB) error {
	var err error
	// Check for status column in services table (for tracking sync state)
	var hasServicesStatusColumn bool
	err = db.QueryRow(`
		SELECT COUNT(*) > 0
		FROM pragma_table_info('services')
		WHERE name = 'status'
	`).Scan(&hasServicesStatusColumn)
	if err != nil {
		return fmt.Errorf("failed to check if services.status column exists: %w", err)
	}
	if !hasServicesStatusColumn {
		log.Println("Adding status column to services table")
		if _, err := db.Exec("ALTER TABLE services ADD COLUMN status TEXT NOT NULL DEFAULT 'active'"); err != nil {
			return fmt.Errorf("failed to add status column to services: %w", err)
		}
		log.Println("Successfully added status column to services table")
	}

	// Check for source_type column in services table (for tracking sync origin)
	var hasServicesSourceTypeColumn bool
	err = db.QueryRow(`
		SELECT COUNT(*) > 0
		FROM pragma_table_info('services')
		WHERE name = 'source_type'
	`).Scan(&hasServicesSourceTypeColumn)
	if err != nil {
		return fmt.Errorf("failed to check if services.source_type column exists: %w", err)
	}
	if !hasServicesSourceTypeColumn {
		log.Println("Adding source_type column to services table")
		if _, err := db.Exec("ALTER TABLE services ADD COLUMN source_type TEXT DEFAULT ''"); err != nil {
			return fmt.Errorf("failed to add source_type column to services: %w", err)
		}
		log.Println("Successfully added source_type column to services table")
	}

	// Create index on services status for faster filtering
	if _, err := db.Exec("CREATE INDEX IF NOT EXISTS idx_services_status ON services(status)"); err != nil {
		return fmt.Errorf("failed to create index: %w", err)
	}
	return nil
}

// addSecurityPostQuantumColumn adds the post-quantum-only switch to
// security_config, off, so an upgrade leaves the TLS options this service
// creates as they were apart from the curve list removed in 5.0.0.
func addSecurityPostQuantumColumn(db *sql.DB) error {
	var has bool
	if err := db.QueryRow(`
		SELECT COUNT(*) > 0
		FROM pragma_table_info('security_config')
		WHERE name = 'post_quantum_only'
	`).Scan(&has); err != nil {
		return fmt.Errorf("failed to check if security_config.post_quantum_only exists: %w", err)
	}
	if has {
		return nil
	}
	if _, err := db.Exec("ALTER TABLE security_config ADD COLUMN post_quantum_only INTEGER DEFAULT 0"); err != nil {
		return fmt.Errorf("failed to add security_config.post_quantum_only: %w", err)
	}
	slog.Info("database upgraded: added the post-quantum-only setting, off")
	return nil
}
