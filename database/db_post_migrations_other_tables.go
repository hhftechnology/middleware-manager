package database

import (
	"database/sql"
	"fmt"
	"log/slog"
)

// addMTLSMiddlewareColumns adds the mtlswhitelist middleware settings to mtls_config.
func addMTLSMiddlewareColumns(db *sql.DB) error {
	_, err := addColumns(db, "mtls_config", []column{
		{"middleware_rules", "TEXT DEFAULT ''"},
		{"middleware_request_headers", "TEXT DEFAULT ''"},
		{"middleware_reject_message", "TEXT DEFAULT 'Access denied: Valid client certificate required'"},
		{"middleware_refresh_interval", "INTEGER DEFAULT 300"},
	}, nil)
	return err
}

// addServiceSyncColumns adds the sync status and origin to services, with the index on status.
func addServiceSyncColumns(db *sql.DB) error {
	if _, err := addColumns(db, "services", []column{
		// The sync state.
		{"status", "TEXT NOT NULL DEFAULT 'active'"},
		// Where the service came from.
		{"source_type", "TEXT DEFAULT ''"},
	}, nil); err != nil {
		return err
	}
	if _, err := db.Exec("CREATE INDEX IF NOT EXISTS idx_services_status ON services(status)"); err != nil {
		return fmt.Errorf("failed to create index: %w", err)
	}
	return nil
}

// addSecurityPostQuantumColumn adds the post-quantum-only switch to
// security_config, off, so an upgrade leaves the TLS options this service
// creates as they were apart from the curve list removed in 5.0.0.
func addSecurityPostQuantumColumn(db *sql.DB) error {
	added, err := addColumns(db, "security_config", []column{{"post_quantum_only", "INTEGER DEFAULT 0"}}, nil)
	if err != nil {
		return err
	}
	if added["post_quantum_only"] {
		slog.Info("database upgraded: added the post-quantum-only setting, off")
	}
	return nil
}
