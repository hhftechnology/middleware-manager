package services

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hhftechnology/middleware-manager/internal/testutil/faultdb"
	"github.com/hhftechnology/middleware-manager/models"
)

// setActiveDataSource updates the config manager to point to a test data source
func setActiveDataSource(t *testing.T, cm *ConfigManager, name string, url string, username string, password string) {
	t.Helper()
	cfg := models.DataSourceConfig{
		Type: models.DataSourceType(name),
		URL:  url,
	}
	if username != "" || password != "" {
		cfg.BasicAuth.Username = username
		cfg.BasicAuth.Password = password
	}

	if err := cm.UpdateDataSource(name, cfg); err != nil {
		t.Fatalf("failed to update data source: %v", err)
	}
	if err := cm.SetActiveDataSource(name); err != nil {
		t.Fatalf("failed to set active data source: %v", err)
	}
}

// TestNewResourceWatcher tests resource watcher creation
func TestNewResourceWatcher(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)

	// Create a mock server for the data source
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(models.PangolinTraefikConfig{})
	}))
	defer server.Close()

	// Update config manager with test URL
	setActiveDataSource(t, cm, "pangolin", server.URL, "", "")

	watcher, err := NewResourceWatcher(db, cm)
	if err != nil {
		t.Fatalf("NewResourceWatcher() error = %v", err)
	}

	if watcher == nil {
		t.Fatal("NewResourceWatcher() returned nil")
	}
	if watcher.db == nil {
		t.Error("watcher.db is nil")
	}
	if watcher.configManager == nil {
		t.Error("watcher.configManager is nil")
	}
	if taskRunning(watcher.task) {
		t.Error("the watcher should be false initially")
	}
	if watcher.httpClient == nil {
		t.Error("watcher.httpClient is nil")
	}
}

// TestResourceWatcher_Stop tests stopping when not running
func TestResourceWatcher_Stop(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(models.PangolinTraefikConfig{})
	}))
	defer server.Close()

	setActiveDataSource(t, cm, "pangolin", server.URL, "", "")

	watcher, err := NewResourceWatcher(db, cm)
	if err != nil {
		t.Fatalf("NewResourceWatcher() error = %v", err)
	}

	// Should not panic when stopping a non-running watcher
	watcher.Stop()

	if taskRunning(watcher.task) {
		t.Error("the watcher should be false after Stop()")
	}
}

// TestResourceWatcher_RefreshFetcher tests fetcher refresh
func TestResourceWatcher_RefreshFetcher(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(models.PangolinTraefikConfig{})
	}))
	defer server.Close()

	setActiveDataSource(t, cm, "pangolin", server.URL, "", "")

	watcher, err := NewResourceWatcher(db, cm)
	if err != nil {
		t.Fatalf("NewResourceWatcher() error = %v", err)
	}

	// Should not error on refresh
	err = watcher.refreshFetcher()
	if err != nil {
		t.Errorf("refreshFetcher() error = %v", err)
	}
}

// TestResourceWatcher_StartStop tests start/stop lifecycle
func TestResourceWatcher_StartStop(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)

	// fetched is closed by the first upstream request made after armed is set,
	// which is Start's initial checkResources call — strictly after the
	// begin() that claims the task. Arming matters because constructing
	// the watcher also talks to the data source, and that earlier request must
	// not be mistaken for the one Start makes. Synchronising on this instead of
	// on a sleep means the assertions below cannot race the goroutine.
	var armed atomic.Bool
	fetched := make(chan struct{})
	var fetchOnce sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if armed.Load() {
			fetchOnce.Do(func() { close(fetched) })
		}
		json.NewEncoder(w).Encode(models.PangolinTraefikConfig{})
	}))
	defer server.Close()

	setActiveDataSource(t, cm, "pangolin", server.URL, "", "")

	watcher, err := NewResourceWatcher(db, cm)
	if err != nil {
		t.Fatalf("NewResourceWatcher() error = %v", err)
	}

	// An interval long enough that the ticker never fires during the test, so
	// the only armed request is the initial one and the test stays deterministic.
	returned := make(chan struct{})
	armed.Store(true)
	go func() {
		defer close(returned)
		watcher.Start(time.Hour)
	}()

	select {
	case <-fetched:
	case <-time.After(30 * time.Second):
		t.Fatal("Start() did not reach its initial resource check")
	}

	if !taskRunning(watcher.task) {
		t.Error("watcher should be running after Start()")
	}

	watcher.Stop()

	select {
	case <-returned:
	case <-time.After(30 * time.Second):
		t.Fatal("Start() did not return after Stop()")
	}

	if taskRunning(watcher.task) {
		t.Error("watcher should not be running after Stop()")
	}
}

// TestResourceWatcher_CheckResources tests resource checking
func TestResourceWatcher_CheckResources(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)

	// Create a mock server that returns resources via routers
	var config models.PangolinTraefikConfig
	config.HTTP.Routers = map[string]models.PangolinRouter{
		"test-router": {
			Rule:        "Host(`example.com`)",
			Service:     "test-service",
			EntryPoints: []string{"websecure"},
		},
	}
	config.HTTP.Services = map[string]models.PangolinService{
		"test-service": {
			LoadBalancer: map[string]interface{}{
				"servers": []map[string]interface{}{
					{"url": "http://backend:8080"},
				},
			},
		},
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(config)
	}))
	defer server.Close()

	setActiveDataSource(t, cm, "pangolin", server.URL, "", "")

	watcher, err := NewResourceWatcher(db, cm)
	if err != nil {
		t.Fatalf("NewResourceWatcher() error = %v", err)
	}

	// Manually call checkResources
	err = watcher.checkResources()
	if err != nil {
		t.Fatalf("checkResources() error = %v", err)
	}

	// Verify resource was created in database
	var count int
	err = db.QueryRow("SELECT COUNT(*) FROM resources WHERE host = 'example.com'").Scan(&count)
	if err != nil {
		t.Fatalf("failed to query resources: %v", err)
	}
	if count != 1 {
		t.Errorf("expected 1 resource, got %d", count)
	}
}

// TestResourceWatcher_CheckResources_EmptyResult tests handling empty results
func TestResourceWatcher_CheckResources_EmptyResult(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)

	// Create a resource that will be disabled
	_, err := db.Exec(`
		INSERT INTO resources (id, host, service_id, org_id, site_id, status, created_at, updated_at)
		VALUES ('test-id', 'old.example.com', 'old-service', 'org', 'site', 'active', ?, ?)
	`, time.Now(), time.Now())
	if err != nil {
		t.Fatalf("failed to create test resource: %v", err)
	}

	// Create a mock server that returns empty config
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(models.PangolinTraefikConfig{})
	}))
	defer server.Close()

	setActiveDataSource(t, cm, "pangolin", server.URL, "", "")

	watcher, err := NewResourceWatcher(db, cm)
	if err != nil {
		t.Fatalf("NewResourceWatcher() error = %v", err)
	}

	// Should not error on empty result
	err = watcher.checkResources()
	if err != nil {
		t.Errorf("checkResources() should not error on empty result: %v", err)
	}

	// Verify old resource is now disabled
	var status string
	err = db.QueryRow("SELECT status FROM resources WHERE id = 'test-id'").Scan(&status)
	if err != nil {
		t.Fatalf("failed to query resource status: %v", err)
	}
	if status != "disabled" {
		t.Errorf("expected status 'disabled', got %q", status)
	}
}

// TestResourceWatcher_UpdateOrCreateResource_New tests creating new resource
func TestResourceWatcher_UpdateOrCreateResource_New(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(models.PangolinTraefikConfig{})
	}))
	defer server.Close()

	setActiveDataSource(t, cm, "pangolin", server.URL, "", "")

	watcher, err := NewResourceWatcher(db, cm)
	if err != nil {
		t.Fatalf("NewResourceWatcher() error = %v", err)
	}

	// Create a new resource
	resource := models.Resource{
		ID:         "new-router@file",
		Host:       "new.example.com",
		ServiceID:  "new-service",
		SourceType: "pangolin",
	}

	internalID, err := watcher.updateOrCreateResource(resource, indexFor(t, watcher, resource))
	if err != nil {
		t.Fatalf("updateOrCreateResource() error = %v", err)
	}

	if internalID == "" {
		t.Error("expected non-empty internal ID")
	}

	// Verify it was created
	var count int
	err = db.QueryRow("SELECT COUNT(*) FROM resources WHERE host = 'new.example.com'").Scan(&count)
	if err != nil {
		t.Fatalf("failed to query resources: %v", err)
	}
	if count != 1 {
		t.Errorf("expected 1 resource, got %d", count)
	}
}

// TestResourceWatcher_UpdateOrCreateResource_Update tests updating existing resource
func TestResourceWatcher_UpdateOrCreateResource_Update(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(models.PangolinTraefikConfig{})
	}))
	defer server.Close()

	setActiveDataSource(t, cm, "pangolin", server.URL, "", "")

	// Create existing resource
	existingID := "existing-uuid-123"
	_, err := db.Exec(`
		INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, source_type, created_at, updated_at)
		VALUES (?, 'existing-router', 'existing.example.com', 'old-service', 'org', 'site', 'active', 'pangolin', ?, ?)
	`, existingID, time.Now(), time.Now())
	if err != nil {
		t.Fatalf("failed to create existing resource: %v", err)
	}

	watcher, err := NewResourceWatcher(db, cm)
	if err != nil {
		t.Fatalf("NewResourceWatcher() error = %v", err)
	}

	// Update the resource (by pangolin_router_id)
	resource := models.Resource{
		ID:         "existing-router",
		Host:       "existing.example.com",
		ServiceID:  "updated-service",
		SourceType: "pangolin",
	}

	returnedID, err := watcher.updateOrCreateResource(resource, indexFor(t, watcher, resource))
	if err != nil {
		t.Fatalf("updateOrCreateResource() error = %v", err)
	}

	if returnedID != existingID {
		t.Errorf("expected internal ID %q, got %q", existingID, returnedID)
	}

	// Verify service was updated
	var serviceID string
	err = db.QueryRow("SELECT service_id FROM resources WHERE id = ?", existingID).Scan(&serviceID)
	if err != nil {
		t.Fatalf("failed to query resource: %v", err)
	}
	if serviceID != "updated-service" {
		t.Errorf("expected service_id 'updated-service', got %q", serviceID)
	}
}

// TestResourceWatcher_UpdateOrCreateResource_ByHost tests finding by host
func TestResourceWatcher_UpdateOrCreateResource_ByHost(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(models.PangolinTraefikConfig{})
	}))
	defer server.Close()

	setActiveDataSource(t, cm, "pangolin", server.URL, "", "")

	// Create existing resource with old pangolin_router_id
	existingID := "existing-uuid-456"
	_, err := db.Exec(`
		INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, source_type, created_at, updated_at)
		VALUES (?, 'old-router-id', 'findme.example.com', 'service', 'org', 'site', 'active', 'pangolin', ?, ?)
	`, existingID, time.Now(), time.Now())
	if err != nil {
		t.Fatalf("failed to create existing resource: %v", err)
	}

	watcher, err := NewResourceWatcher(db, cm)
	if err != nil {
		t.Fatalf("NewResourceWatcher() error = %v", err)
	}

	// Update the resource with a NEW pangolin_router_id but same host
	resource := models.Resource{
		ID:         "new-router-id", // Pangolin changed the router ID
		Host:       "findme.example.com",
		ServiceID:  "service",
		SourceType: "pangolin",
	}

	returnedID, err := watcher.updateOrCreateResource(resource, indexFor(t, watcher, resource))
	if err != nil {
		t.Fatalf("updateOrCreateResource() error = %v", err)
	}

	// Should have found the existing resource by host and returned its internal ID
	if returnedID != existingID {
		t.Errorf("expected to find existing resource by host, got new ID %q", returnedID)
	}

	// Verify pangolin_router_id was updated
	var pangolinID string
	err = db.QueryRow("SELECT pangolin_router_id FROM resources WHERE id = ?", existingID).Scan(&pangolinID)
	if err != nil {
		t.Fatalf("failed to query resource: %v", err)
	}
	if pangolinID != "new-router-id" {
		t.Errorf("expected pangolin_router_id 'new-router-id', got %q", pangolinID)
	}
}

// TestResourceWatcher_DisablesRemovedResources tests marking removed resources as disabled
func TestResourceWatcher_DisablesRemovedResources(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)

	// Create a resource that will be "removed"
	_, err := db.Exec(`
		INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, created_at, updated_at)
		VALUES ('old-resource', 'old-router', 'old.example.com', 'old-service', 'org', 'site', 'active', ?, ?)
	`, time.Now(), time.Now())
	if err != nil {
		t.Fatalf("failed to create test resource: %v", err)
	}

	// Create a mock server that returns empty routers
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var cfg models.PangolinTraefikConfig
		cfg.HTTP.Routers = map[string]models.PangolinRouter{}
		json.NewEncoder(w).Encode(cfg)
	}))
	defer server.Close()

	setActiveDataSource(t, cm, "pangolin", server.URL, "", "")

	watcher, err := NewResourceWatcher(db, cm)
	if err != nil {
		t.Fatalf("NewResourceWatcher() error = %v", err)
	}

	// Check resources (old-resource should be marked disabled)
	err = watcher.checkResources()
	if err != nil {
		t.Fatalf("checkResources() error = %v", err)
	}

	// Verify old-resource is now disabled
	var status string
	err = db.QueryRow("SELECT status FROM resources WHERE id = 'old-resource'").Scan(&status)
	if err != nil {
		t.Fatalf("failed to query resource status: %v", err)
	}
	if status != "disabled" {
		t.Errorf("expected status 'disabled', got %q", status)
	}
}

// TestResourceWatcher_PreservesRouterPriorityManual tests manual priority preservation
func TestResourceWatcher_PreservesRouterPriorityManual(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)

	// Create existing resource with manual priority
	existingID := "priority-test-uuid"
	_, err := db.Exec(`
		INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, router_priority, router_priority_manual, created_at, updated_at)
		VALUES (?, 'priority-router', 'priority.example.com', 'service', 'org', 'site', 'active', 500, 1, ?, ?)
	`, existingID, time.Now(), time.Now())
	if err != nil {
		t.Fatalf("failed to create existing resource: %v", err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(models.PangolinTraefikConfig{})
	}))
	defer server.Close()

	setActiveDataSource(t, cm, "pangolin", server.URL, "", "")

	watcher, err := NewResourceWatcher(db, cm)
	if err != nil {
		t.Fatalf("NewResourceWatcher() error = %v", err)
	}

	// Try to update with different priority from Pangolin
	resource := models.Resource{
		ID:             "priority-router",
		Host:           "priority.example.com",
		ServiceID:      "service",
		RouterPriority: 100, // Different priority
		SourceType:     "pangolin",
	}

	_, err = watcher.updateOrCreateResource(resource, indexFor(t, watcher, resource))
	if err != nil {
		t.Fatalf("updateOrCreateResource() error = %v", err)
	}

	// Verify manual priority was preserved
	var priority int
	err = db.QueryRow("SELECT router_priority FROM resources WHERE id = ?", existingID).Scan(&priority)
	if err != nil {
		t.Fatalf("failed to query resource: %v", err)
	}
	if priority != 500 {
		t.Errorf("expected router_priority 500 (manual), got %d", priority)
	}
}

// TestResourceWatcher_CreateWithDefaults tests default values for new resources
func TestResourceWatcher_CreateWithDefaults(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(models.PangolinTraefikConfig{})
	}))
	defer server.Close()

	setActiveDataSource(t, cm, "pangolin", server.URL, "", "")

	watcher, err := NewResourceWatcher(db, cm)
	if err != nil {
		t.Fatalf("NewResourceWatcher() error = %v", err)
	}

	// Create resource without optional fields
	resource := models.Resource{
		ID:        "default-router",
		Host:      "default.example.com",
		ServiceID: "default-service",
		// No OrgID, SiteID, Entrypoints, or RouterPriority
	}

	internalID, err := watcher.updateOrCreateResource(resource, indexFor(t, watcher, resource))
	if err != nil {
		t.Fatalf("updateOrCreateResource() error = %v", err)
	}

	// Verify defaults were applied
	var entrypoints, orgID string
	var priority int
	err = db.QueryRow(`
		SELECT entrypoints, org_id, router_priority
		FROM resources WHERE id = ?
	`, internalID).Scan(&entrypoints, &orgID, &priority)
	if err != nil {
		t.Fatalf("failed to query resource: %v", err)
	}

	// Entry points the source does not give stay unknown (CodeRabbit on
	// PR 145): a guessed websecure counted as confirmed entry point coverage.
	if entrypoints != "" {
		t.Errorf("expected no entrypoints stored, got %q", entrypoints)
	}
	if orgID != "unknown" {
		t.Errorf("expected org_id 'unknown', got %q", orgID)
	}
	if priority != 100 {
		t.Errorf("expected router_priority 100, got %d", priority)
	}
}

// TestResourceWatcherActiveResourceIDsFailsClosed covers the list that decides
// which resources get marked disabled. A read that ends early would look like
// a shorter list, so resources the data source no longer mentions would stay
// active and the failure would leave no trace.
func TestResourceWatcherActiveResourceIDsFailsClosed(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(models.PangolinTraefikConfig{})
	}))
	defer server.Close()
	setActiveDataSource(t, cm, "pangolin", server.URL, "", "")

	watcher, err := NewResourceWatcher(db, cm)
	if err != nil {
		t.Fatalf("NewResourceWatcher() error = %v", err)
	}

	if _, err := watcher.activeResourceIDs(); err != nil {
		t.Fatalf("activeResourceIDs() error = %v on a healthy database", err)
	}

	if _, err := db.Exec(`DROP TABLE resources`); err != nil {
		t.Fatalf("drop resources: %v", err)
	}
	if _, err := watcher.activeResourceIDs(); err == nil {
		t.Error("activeResourceIDs() error = nil, want an error when the table cannot be read")
	}
	if err := watcher.checkResources(); err == nil {
		t.Error("checkResources() error = nil, want the failure to reach the caller")
	}
}

// fixedResources is a resource fetcher that answers with the same list every
// time.
type fixedResources []models.Resource

func (f fixedResources) FetchResources(context.Context) (*models.ResourceCollection, error) {
	return &models.ResourceCollection{Resources: f}, nil
}

// TestResourceWatcherUpdateRefused checks that an update or insert the
// database turns down is reported, whichever way the stored resource was
// matched.
func TestResourceWatcherUpdateRefused(t *testing.T) {
	read := models.Resource{ID: "r1", Host: "a.example.com", ServiceID: "svc-new"}
	tests := []struct {
		name      string
		stored    string
		operation string
	}{
		{"matched by router id", `INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status) VALUES ('int-1', 'r1', 'a.example.com', 'svc-old', 'org', 'site', 'active')`, "UPDATE"},
		{"matched by host", `INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status) VALUES ('int-1', 'r0', 'a.example.com', 'svc-old', 'org', 'site', 'active')`, "UPDATE"},
		{"matched as a legacy row", `INSERT INTO resources (id, host, service_id, org_id, site_id, status) VALUES ('r1', 'a.example.com', 'svc-old', 'org', 'site', 'disabled')`, "UPDATE"},
		{"nothing stored", "", "INSERT"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := newTestDB(t)
			if tt.stored != "" {
				if _, err := db.Exec(tt.stored); err != nil {
					t.Fatalf("seeding: %v", err)
				}
			}
			refuseWrites(t, db, tt.operation, "resources")
			rw := &ResourceWatcher{db: db}
			if _, err := rw.updateOrCreateResource(read, indexFor(t, rw, read)); err == nil || !strings.Contains(err.Error(), "write refused") {
				t.Fatalf("updateOrCreateResource() error = %v, want the refusal", err)
			}
		})
	}
}

// TestResourceWatcherUpdatesALegacyRow checks that a resource stored before
// internal ids existed is updated in place and keeps its id.
func TestResourceWatcherUpdatesALegacyRow(t *testing.T) {
	db := newTestDB(t)
	if _, err := db.Exec(`INSERT INTO resources (id, host, service_id, org_id, site_id, status) VALUES ('r1', 'a.example.com', 'svc-old', 'org', 'site', 'disabled')`); err != nil {
		t.Fatalf("seeding: %v", err)
	}
	rw := &ResourceWatcher{db: db}
	read := models.Resource{ID: "r1", Host: "a.example.com", ServiceID: "svc-new"}
	id, err := rw.updateOrCreateResource(read, indexFor(t, rw, read))
	if err != nil {
		t.Fatalf("updateOrCreateResource() error = %v", err)
	}
	if id != "r1" {
		t.Errorf("id = %q, want the legacy row's r1", id)
	}
	var routerID, service, status string
	if err := db.QueryRow(`SELECT pangolin_router_id, service_id, status FROM resources WHERE id = 'r1'`).Scan(&routerID, &service, &status); err != nil {
		t.Fatalf("reading: %v", err)
	}
	if routerID != "r1" || service != "svc-new" || status != "active" {
		t.Errorf("row = %s %s %s, want r1 svc-new active", routerID, service, status)
	}
}

// TestResourceWatcherCheckKeepsWhatItStillReads checks that a partial pass
// does not retire active rows until a complete pass can prove absence.
func TestResourceWatcherCheckKeepsWhatItStillReads(t *testing.T) {
	db := newTestDB(t)
	if _, err := db.Exec(`INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status) VALUES
		('int-kept', 'kept', 'kept.example.com', 'svc', 'org', 'site', 'active'),
		('int-gone', 'gone', 'gone.example.com', 'svc', 'org', 'site', 'active')`); err != nil {
		t.Fatalf("seeding: %v", err)
	}
	refuseWrites(t, db, "INSERT", "resources")
	rw := &ResourceWatcher{db: db, fetcher: fixedResources{
		{ID: "kept", Host: "kept.example.com", ServiceID: "svc"},
		{ID: "no-host", ServiceID: "svc"},
		{ID: "new", Host: "new.example.com", ServiceID: "svc"},
	}}
	if err := rw.checkResources(); err == nil || !strings.Contains(err.Error(), "active resources retained") {
		t.Fatalf("checkResources() error = %v, want incomplete reconciliation", err)
	}
	got := map[string]string{}
	rows, err := db.Query(`SELECT id, status FROM resources`)
	if err != nil {
		t.Fatalf("reading: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, status string
		if err := rows.Scan(&id, &status); err != nil {
			t.Fatalf("scanning: %v", err)
		}
		got[id] = status
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("reading: %v", err)
	}
	want := map[string]string{"int-kept": "active", "int-gone": "active"}
	if len(got) != len(want) || got["int-kept"] != "active" || got["int-gone"] != "active" {
		t.Errorf("resources = %v, want %v", got, want)
	}
}

// A failure to read the exact owner must not fall through to a host match
// or create a new record that is mistaken for an unprotected resource.
func TestResourceWatcherExactOwnerReadFailureRetainsActiveResource(t *testing.T) {
	db := newTestDB(t)
	if _, err := db.Exec(`INSERT INTO resources
		(id, pangolin_router_id, host, service_id, org_id, site_id, status)
		VALUES ('protected', 'known', 'app.example.test', 'svc', 'org', 'site', 'active')`); err != nil {
		t.Fatal(err)
	}
	faulty, faults := faultdb.Wrap(t, db)
	faults.NullRow("SELECT id, status FROM resources", 0)
	rw := &ResourceWatcher{db: faulty, fetcher: fixedResources{
		{ID: "known", Host: "app.example.test", ServiceID: "svc"},
	}}
	if err := rw.checkResources(); err == nil || !strings.Contains(err.Error(), "failed to look up exact router identity") {
		t.Fatalf("checkResources() error = %v, want exact identity lookup failure", err)
	}
	var status string
	if err := db.QueryRow("SELECT status FROM resources WHERE id = 'protected'").Scan(&status); err != nil || status != "active" {
		t.Fatalf("protected resource status = %q, %v, want active", status, err)
	}
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM resources").Scan(&count); err != nil || count != 1 {
		t.Fatalf("resource count = %d, %v, want only the original", count, err)
	}
}
