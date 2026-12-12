package services

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/hhftechnology/middleware-manager/database"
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
