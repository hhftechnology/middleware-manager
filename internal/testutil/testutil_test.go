package testutil

import (
	"net/http"
	"strings"
	"testing"
)

func TestNewTempDBAppliesMigrationsAndRunsStatements(t *testing.T) {
	db := NewTempDB(t)

	MustExec(t, db, "INSERT INTO middlewares (id, name, type, config) VALUES (?, ?, ?, ?)",
		"probe", "probe", "headers", "{}")

	var name string
	if err := db.QueryRow("SELECT name FROM middlewares WHERE id = ?", "probe").Scan(&name); err != nil {
		t.Fatalf("reading the inserted row: %v", err)
	}
	if name != "probe" {
		t.Errorf("name = %q, want %q", name, "probe")
	}
}

func TestNewTestConfigManagerStartsFromDefaults(t *testing.T) {
	cm := NewTestConfigManager(t)

	if _, err := cm.GetActiveDataSourceConfig(); err != nil {
		t.Errorf("active data source on a fresh manager: %v", err)
	}
}

func TestNewTestConfigManagerAtPointsPangolinThere(t *testing.T) {
	cm := NewTestConfigManagerAt(t, "http://pangolin-under-test:3001/api/v1")

	ds, err := cm.GetDataSource("pangolin")
	if err != nil {
		t.Fatalf("reading the Pangolin data source: %v", err)
	}
	if ds.URL != "http://pangolin-under-test:3001/api/v1" {
		t.Errorf("Pangolin URL = %q, want the address given", ds.URL)
	}
}

func TestNewRequestPairsARequestWithARecorder(t *testing.T) {
	tests := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"read", http.MethodGet, "/api/resources", ""},
		{"write", http.MethodPost, "/api/middlewares", `{"name":"a"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, rec := NewRequest(t, tt.method, tt.path, strings.NewReader(tt.body))
			if req.Method != tt.method || req.URL.Path != tt.path {
				t.Errorf("request = %s %s, want %s %s", req.Method, req.URL.Path, tt.method, tt.path)
			}
			if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
				t.Errorf("recorder starts at %d with %d bytes, want 200 and empty", rec.Code, rec.Body.Len())
			}
		})
	}
}
