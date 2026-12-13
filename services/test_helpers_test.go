package services

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/models"
)

// newTestDB takes a testing.TB so a fuzz target can use it as well as a test.
func newTestDB(t testing.TB) *database.DB {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	db, err := database.InitDB(dbPath)
	if err != nil {
		t.Fatalf("failed to init temp db: %v", err)
	}
	t.Cleanup(func() {
		db.Close()
	})
	return db
}

// newTestSQLDB returns the underlying *sql.DB for tests that require it
func newTestSQLDB(t testing.TB) *sql.DB {
	t.Helper()
	return newTestDB(t).DB
}

func newTestConfigManager(t testing.TB) *ConfigManager {
	t.Helper()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cm, err := NewConfigManager(cfgPath)
	if err != nil {
		t.Fatalf("failed to create config manager: %v", err)
	}
	return cm
}

// newConfigManagerWith returns a config manager loaded from exactly cfg,
// rather than the defaults, which always include a Traefik source.
func newConfigManagerWith(t testing.TB, cfg models.SystemConfig) *ConfigManager {
	t.Helper()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	if err := os.WriteFile(cfgPath, data, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	cm, err := NewConfigManager(cfgPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	return cm
}

// refuseWrites makes the database turn down every operation of the given
// kind ("INSERT", "UPDATE" or "DELETE") on table, as a failing disk or a
// locked file would.
func refuseWrites(t testing.TB, db *database.DB, operation, table string) {
	t.Helper()
	statement := "CREATE TRIGGER refuse_" + strings.ToLower(operation) + "_" + table +
		" BEFORE " + operation + " ON " + table +
		" BEGIN SELECT RAISE(ABORT, 'write refused'); END"
	if _, err := db.Exec(statement); err != nil {
		t.Fatalf("refusing %s on %s: %v", operation, table, err)
	}
}

// newProxyAt returns a proxy that fetches Pangolin's configuration from url.
// The proxy takes the address from the active Pangolin data source, so the
// data source is pointed at url too.
func newProxyAt(t testing.TB, db *database.DB, cm *ConfigManager, url string) *ConfigProxy {
	t.Helper()
	if cm != nil && url != "" {
		ds, err := cm.GetDataSource("pangolin")
		if err == nil {
			ds.URL = url
			if err := cm.UpdateDataSource("pangolin", ds); err != nil {
				t.Fatalf("pointing the Pangolin data source at %s: %v", url, err)
			}
		}
	}
	return NewConfigProxy(db, cm, url)
}
