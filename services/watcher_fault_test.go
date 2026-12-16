package services

import (
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/internal/testutil/faultdb"
	"github.com/hhftechnology/middleware-manager/models"
)

// setActive points the config manager's active data source at name, with
// the given type, without the checks a saved setting goes through.
func setActive(cm *ConfigManager, name string, kind models.DataSourceType) {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	cm.config.ActiveDataSource = name
	if kind != "" {
		cm.config.DataSources[name] = models.DataSourceConfig{Type: kind, URL: "http://127.0.0.1:1"}
	}
}

func TestWatchersRefuseAnUnusableDataSource(t *testing.T) {
	tests := []struct {
		name   string
		source string
		kind   models.DataSourceType
		want   string
	}{
		{"no such data source", "missing", "", "active data source not found"},
		{"a type no fetcher reads", "odd", "odd-type", "unknown data source type"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := newTestDB(t)
			cm := newTestConfigManager(t)
			rw, err := NewResourceWatcher(db, cm)
			if err != nil {
				t.Fatal(err)
			}
			sw, err := NewServiceWatcher(db, cm)
			if err != nil {
				t.Fatal(err)
			}

			setActive(cm, tt.source, tt.kind)
			if _, err := NewResourceWatcher(db, cm); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("NewResourceWatcher() = %v, want %q", err, tt.want)
			}
			if _, err := NewServiceWatcher(db, cm); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("NewServiceWatcher() = %v, want %q", err, tt.want)
			}
			// A running watcher keeps its fetcher when the setting cannot be used.
			before := rw.fetcher
			if err := rw.refreshFetcher(); err == nil || rw.fetcher != before {
				t.Errorf("resource refreshFetcher() = %v, fetcher kept = %v", err, rw.fetcher == before)
			}
			sbefore := sw.fetcher
			if err := sw.refreshFetcher(); err == nil || sw.fetcher != sbefore {
				t.Errorf("service refreshFetcher() = %v, fetcher kept = %v", err, sw.fetcher == sbefore)
			}
		})
	}
}

func TestWatchersReportAnUnreadableList(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)
	faulty, faults := faultdb.Wrap(t, db)
	faults.BreakRows("FROM resources WHERE status = 'active'", 0)
	faults.BreakRows("FROM services WHERE status = 'active'", 0)

	rw, err := NewResourceWatcher(faulty, cm)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rw.activeResourceIDs(); err == nil || !strings.Contains(err.Error(), "failed to read existing resources") {
		t.Errorf("activeResourceIDs() = %v, want the read error", err)
	}
	sw, err := NewServiceWatcher(faulty, cm)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sw.activeSyncedServiceIDs(); err == nil || !strings.Contains(err.Error(), "failed to read existing services") {
		t.Errorf("activeSyncedServiceIDs() = %v, want the read error", err)
	}
}

func TestDisablingAResourceThatCannotBeWrittenIsRetriedLater(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)
	rw, err := NewResourceWatcher(db, cm)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints)
		VALUES ('r1', 'r1', 'a.example.test', 's1', 'o1', 'site1', 'active', 'websecure')`); err != nil {
		t.Fatal(err)
	}
	unblock := blockWrites(t, db.DB, "UPDATE", "resources")
	rw.disable("r1", "the data source no longer lists it")
	unblock()
	var status string
	if err := db.QueryRow(`SELECT status FROM resources WHERE id = 'r1'`).Scan(&status); err != nil || status != "active" {
		t.Errorf("status after a failed write = %q, %v; want it left active for the next check", status, err)
	}
}
