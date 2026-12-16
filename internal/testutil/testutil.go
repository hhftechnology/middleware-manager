package testutil

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/services"
)

// NewTempDB returns a SQLite database initialized with the project's migrations.
func NewTempDB(t *testing.T) *database.DB {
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

// MustExec is a helper that fails the test if the statement errors.
func MustExec(t *testing.T, db *database.DB, query string, args ...interface{}) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatalf("exec failed: %v", err)
	}
}

// NewTestConfigManager creates a ConfigManager backed by a temp file.
func NewTestConfigManager(t *testing.T) *services.ConfigManager {
	t.Helper()

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cm, err := services.NewConfigManager(cfgPath)
	if err != nil {
		t.Fatalf("failed to create config manager: %v", err)
	}
	return cm
}

// NewTestConfigManagerAt returns a config manager whose Pangolin data source
// points at url, which is where the config proxy fetches from.
func NewTestConfigManagerAt(t *testing.T, url string) *services.ConfigManager {
	t.Helper()
	cm := NewTestConfigManager(t)
	ds, err := cm.GetDataSource("pangolin")
	if err != nil {
		t.Fatalf("reading the Pangolin data source: %v", err)
	}
	ds.URL = url
	if err := cm.UpdateDataSource("pangolin", ds); err != nil {
		t.Fatalf("pointing the Pangolin data source at %s: %v", url, err)
	}
	return cm
}

// NewRequest returns a request for a handler under test and the recorder its
// response is written to. Path parameters are set on the request with
// SetPathValue, as the server's router would set them.
func NewRequest(t *testing.T, method, path string, body io.Reader) (*http.Request, *httptest.ResponseRecorder) {
	t.Helper()

	return httptest.NewRequest(method, path, body), httptest.NewRecorder()
}
