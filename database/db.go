package database

import (
	"database/sql"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/hhftechnology/middleware-manager/internal/buildinfo"
)

// DB is a wrapper around sql.DB
type DB struct {
	*sql.DB
}

// TraefikConfig represents the structure of the Traefik configuration
type TraefikConfig struct {
	HTTP struct {
		Middlewares map[string]interface{} `yaml:"middlewares,omitempty"`
		Routers     map[string]interface{} `yaml:"routers,omitempty"`
		Services    map[string]interface{} `yaml:"services,omitempty"`
	} `yaml:"http"`

	TCP struct {
		Routers  map[string]interface{} `yaml:"routers,omitempty"`
		Services map[string]interface{} `yaml:"services,omitempty"`
	} `yaml:"tcp,omitempty"`

	UDP struct {
		Services map[string]interface{} `yaml:"services,omitempty"`
	} `yaml:"udp,omitempty"`
}

// sqliteDSN builds the connection string for dbPath.
//
// Three things here are easy to get wrong and are all load-bearing.
//
// The "file:" prefix is required. Without it the driver treats the whole string
// as a bare filename and silently discards the query string, leaving the
// database in its default rollback journal mode. A bare path with "?_pragma=..."
// appended looks correct and does nothing.
//
// The settings are passed as DSN pragmas rather than executed as PRAGMA
// statements after opening, because busy_timeout and synchronous are
// per-connection. database/sql keeps a pool, so a PRAGMA issued once through
// db.Exec configures whichever single connection happened to serve it and
// leaves the rest on their defaults. DSN pragmas are applied to every
// connection the pool opens.
//
// The pragma names are this driver's spelling. Other SQLite drivers spell them
// differently -- the CGO-based one takes "_journal" and "_busy_timeout" as
// separate parameters -- so a DSN written for a different driver is accepted
// and ignored rather than rejected. TestInitDB_ConnectionPragmas asserts the
// values that actually take effect, across several pooled connections, so a
// driver change cannot quietly undo this.
func sqliteDSN(dbPath string) string {
	// url.URL renders the path safely, so a path containing a space, "?" or "#"
	// cannot terminate the path early or be read as part of the query.
	u := url.URL{Scheme: "file", Opaque: (&url.URL{Path: dbPath}).EscapedPath()}
	u.RawQuery = url.Values{"_pragma": []string{
		"busy_timeout(5000)",
		"journal_mode(wal)",
		"synchronous(normal)",
	}}.Encode()
	return u.String()
}

// InitDB initializes the database connection
func InitDB(dbPath string) (*DB, error) {
	// Create parent directory if it doesn't exist
	dir := filepath.Dir(dbPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create directory %s: %w", dir, err)
	}

	// Open the database with the connection pragmas this application relies on.
	db, err := sql.Open("sqlite3", sqliteDSN(dbPath))
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}

	// Test the connection
	if err := db.Ping(); err != nil {
		db.Close() // Close the connection on failure
		return nil, fmt.Errorf("failed to ping database: %w", err)
	}

	// Set connection limits
	db.SetMaxOpenConns(25)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(30 * time.Minute)

	slog.Info("database opened", "file", dbPath)

	// Copy the database aside before this release's migrations touch it. A
	// migration that cannot be undone is not run: the backup is the only way
	// back to 4.x data if something about the upgrade turns out to be wrong.
	if _, err := backupBeforeMigrating(db, dbPath, buildinfo.Version); err != nil {
		db.Close()
		return nil, err
	}

	// Run migrations
	if err := runMigrations(db); err != nil {
		db.Close() // Close the connection on failure
		return nil, fmt.Errorf("failed to run migrations: %w", err)
	}

	// Create a DB wrapper
	dbWrapper := &DB{db}

	// Add the columns an older database is missing. A database left half
	// upgraded would fail later on whichever query needed the missing column,
	// so stop here with the reason instead; the copy taken above is intact.
	if err := runPostMigrationUpdates(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to upgrade the database schema: %w", err)
	}

	// Note which release this database has been migrated for, so the next
	// start does not copy it aside again.
	if err := recordMigratedVersion(db, buildinfo.Version); err != nil {
		slog.Warn("the database upgrade could not be recorded, so the next start backs the database up again; check that the database file is writable", "error", err)
	}

	return dbWrapper, nil
}

// runMigrations executes the database migrations
func runMigrations(db *sql.DB) error {
	// Try to find migrations file in different locations
	migrationsFile := findMigrationsFile()
	if migrationsFile == "" {
		return fmt.Errorf("migrations file not found")
	}

	// Read migrations file
	migrations, err := os.ReadFile(migrationsFile)
	if err != nil {
		return fmt.Errorf("failed to read migrations file: %w", err)
	}

	// Execute migrations in a transaction
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}

	// If something goes wrong, rollback
	defer func() {
		if err != nil {
			tx.Rollback()
		}
	}()

	// Execute migrations
	if _, err = tx.Exec(string(migrations)); err != nil {
		return fmt.Errorf("failed to execute migrations: %w", err)
	}

	// Commit the transaction
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}

	slog.Debug("database schema applied")
	return nil
}

// runPostMigrationUpdates handles migrations that SQLite can't do easily in schema migrations
func runPostMigrationUpdates(db *sql.DB) error {
	for _, update := range []func(*sql.DB) error{
		addResourceRoutingColumns,
		addResourceMTLSColumns,
		addResourceSecurityColumns,
		addMTLSMiddlewareColumns,
		addResourceRouterIDColumns,
		addServiceSyncColumns,
		addSecurityPostQuantumColumn,
	} {
		if err := update(db); err != nil {
			return err
		}
	}
	return nil
}

// addPangolinRouterID adds the pangolin_router_id column and fills it with
// each existing resource's id, which is the router id it was created from.
// Both happen in one transaction: a column added but left empty would never
// be filled, because the next start sees the column and skips this step,
// and the watcher would then not recognise any existing resource.
func addPangolinRouterID(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	if _, err := tx.Exec("ALTER TABLE resources ADD COLUMN pangolin_router_id TEXT"); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("failed to add pangolin_router_id column: %w", err)
	}
	if _, err := tx.Exec("UPDATE resources SET pangolin_router_id = id WHERE pangolin_router_id IS NULL"); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("failed to copy resource ids into pangolin_router_id: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit pangolin_router_id: %w", err)
	}
	return nil
}

// findMigrationsFile tries to find the migrations file in different locations
func findMigrationsFile() string {
	possiblePaths := []string{
		"database/migrations.sql",
		"migrations.sql",
		"../database/migrations.sql",
		"../../database/migrations.sql",
		"/app/database/migrations.sql",
		"/app/migrations.sql",
	}

	for _, path := range possiblePaths {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}

	return ""
}
