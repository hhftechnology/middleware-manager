package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/internal/logging"
	"github.com/hhftechnology/middleware-manager/models"
	"github.com/hhftechnology/middleware-manager/util"
)

// ResourceWatcher watches for resources using configured data source
type ResourceWatcher struct {
	db            *database.DB
	fetcher       ResourceFetcher
	configManager *ConfigManager
	task          *backgroundTask
	httpClient    *http.Client

	// source names the data source in log lines: its type and address.
	source []any
	// failures and reports keep the log to what changed between passes.
	failures logging.Failures
	reports  logging.Changes
}

// NewResourceWatcher creates a new resource watcher
func NewResourceWatcher(db *database.DB, configManager *ConfigManager) (*ResourceWatcher, error) {
	// Get the active data source config
	dsConfig, err := configManager.GetActiveDataSourceConfig()
	if err != nil {
		return nil, fmt.Errorf("failed to get active data source config: %w", err)
	}

	// Create the fetcher
	fetcher, err := NewResourceFetcher(dsConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to create resource fetcher: %w", err)
	}

	// Use the shared HTTP client pool for better connection reuse
	httpClient := GetHTTPClient()

	return &ResourceWatcher{
		db:            db,
		fetcher:       fetcher,
		configManager: configManager,
		task:          newBackgroundTask(),
		httpClient:    httpClient,
		source:        dataSourceAttrs(dsConfig),
	}, nil
}

// Start begins watching for resources
func (rw *ResourceWatcher) Start(interval time.Duration) {
	if !rw.task.begin() {
		return
	}
	defer rw.task.finish()
	slog.Info("resource watcher started", slog.Duration("interval", interval))

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	rw.pass()
	for {
		select {
		case <-ticker.C:
			logOutcome(context.Background(), &rw.failures, "refresh", rw.refreshFetcher(),
				"the resource watcher could not read the active data source setting; it keeps using the previous one",
				"the resource watcher reads the active data source setting again")
			rw.pass()
		case <-rw.task.stopping():
			slog.Info("resource watcher stopped")
			return
		}
	}
}

// pass runs one check and logs how it went: a failure once until it changes,
// and the first pass that works after one.
func (rw *ResourceWatcher) pass() {
	logOutcome(context.Background(), &rw.failures, "check", rw.checkResources(),
		"resources could not be read from the data source; the stored resources are kept until a check works",
		"resources are read from the data source again",
		rw.source...)
}

// refreshFetcher updates the fetcher if the data source config has changed
func (rw *ResourceWatcher) refreshFetcher() error {
	dsConfig, err := rw.configManager.GetActiveDataSourceConfig()
	if err != nil {
		return fmt.Errorf("failed to get data source config: %w", err)
	}

	// Create a new fetcher with the updated config
	fetcher, err := NewResourceFetcher(dsConfig)
	if err != nil {
		return fmt.Errorf("failed to create resource fetcher: %w", err)
	}

	// Update the fetcher
	rw.fetcher = fetcher
	rw.source = dataSourceAttrs(dsConfig)
	return nil
}

// Stop asks the watcher to stop and waits for its current pass to finish, so
// the database is not closed under a write.
func (rw *ResourceWatcher) Stop() {
	rw.task.halt("resource watcher")
}

// checkResources fetches resources from the configured data source and updates the database
// activeResourceIDs lists the ids of the resources currently marked active.
//
// The list decides which resources get marked disabled when the data source no
// longer mentions them, so a read that ends early must not be mistaken for a
// shorter list: every failure is returned rather than logged and skipped.
func (rw *ResourceWatcher) activeResourceIDs() ([]string, error) {
	rows, err := rw.db.Query("SELECT id FROM resources WHERE status = 'active'")
	if err != nil {
		return nil, fmt.Errorf("failed to query existing resources: %w", err)
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("failed to scan resource id: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read existing resources: %w", err)
	}
	return ids, nil
}

func (rw *ResourceWatcher) checkResources() error {

	// Create a context with timeout for the operation
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Fetch resources using the configured fetcher
	resources, err := rw.fetcher.FetchResources(ctx)
	if err != nil {
		return fmt.Errorf("failed to fetch resources: %w", err)
	}

	// Get all existing resources from the database
	existingResources, err := rw.activeResourceIDs()
	if err != nil {
		return err
	}

	// Keep track of resources we find (by internal ID)
	foundInternalIDs := make(map[string]bool)

	count := len(resources.Resources)
	slog.Log(ctx, rw.reports.Level("resources", strconv.Itoa(count), slog.LevelInfo),
		"resources read from the data source", append([]any{slog.Int("resources", count)}, rw.source...)...)

	// Check if there are any resources
	if count == 0 {
		// Mark all existing resources as disabled since there are no active resources
		for _, resourceID := range existingResources {
			rw.disable(resourceID, "the data source lists no resources")
		}
		return nil
	}

	index, err := rw.indexFetch(resources.Resources)
	if err != nil {
		return err
	}

	// Process resources
	var storeErr error
	for _, resource := range resources.Resources {
		// Skip invalid resources
		if resource.Host == "" || resource.ServiceID == "" {
			continue
		}

		// Process resource and get its internal ID
		internalID, err := rw.updateOrCreateResource(resource, index)
		logOutcome(context.Background(), &rw.failures, "resource:"+resource.ID, err,
			"a resource from the data source could not be stored; the others are processed",
			"a resource from the data source is stored again",
			slog.String("router", resource.ID), slog.String("host", resource.Host))
		if errors.Is(err, errAmbiguousDormant) {
			continue
		}
		if err != nil {
			if storeErr == nil {
				storeErr = err
			}
			continue
		}

		// Mark this internal resource ID as found
		foundInternalIDs[internalID] = true
	}

	// A partial reconciliation cannot prove which active policies disappeared.
	// Keep them until a complete pass can distinguish missing from failed.
	if storeErr != nil {
		return fmt.Errorf("resource reconciliation incomplete; active resources retained: %w", storeErr)
	}
	if err := rw.syncGatewayMTLS(); err != nil {
		return fmt.Errorf("reconciling gateway mutual TLS: %w", err)
	}

	// Mark resources as disabled if they no longer exist in the data source
	// Now we compare internal UUIDs, which is correct
	for _, resourceID := range existingResources {
		if !foundInternalIDs[resourceID] {
			rw.disable(resourceID, "the data source no longer lists it")
		}
	}

	return nil
}

// dormantResourceFor returns the disabled resource a returning router takes
// back, by pickDormant's rule over the resources of the router's own source
// stored under exactly its id, or "" when there is none. It returns
// errAmbiguousDormant when several with policies could be meant.
func (rw *ResourceWatcher) dormantResourceFor(resource models.Resource, pangolinRouterID string) (string, error) {
	if !revivableSource(resource.SourceType, resource.ID) {
		return "", nil
	}
	rows, err := rw.db.Query(`
        SELECT r.id, (`+storedSettings+`) FROM resources r
        WHERE r.pangolin_router_id = ? AND r.status = 'disabled' AND r.source_type = ?
        ORDER BY r.updated_at DESC, r.id DESC`, pangolinRouterID, resource.SourceType)
	if err != nil {
		return "", fmt.Errorf("failed to look up a disabled resource for router %s: %w", pangolinRouterID, err)
	}
	defer rows.Close()
	var candidates []dormantCandidate
	for rows.Next() {
		var c dormantCandidate
		if err := rows.Scan(&c.ID, &c.HasPolicy); err != nil {
			return "", fmt.Errorf("failed to read a disabled resource for router %s: %w", pangolinRouterID, err)
		}
		candidates = append(candidates, c)
	}
	if err := rows.Err(); err != nil {
		return "", fmt.Errorf("failed to read the disabled resources for router %s: %w", pangolinRouterID, err)
	}
	id, err := pickDormant(candidates)
	if err != nil {
		return "", fmt.Errorf("router %s: %w", pangolinRouterID, err)
	}
	return id, nil
}

// disable marks a stored resource disabled and logs why. A disabled resource
// keeps its settings and comes back if the data source lists it again.
func (rw *ResourceWatcher) disable(resourceID, reason string) {
	_, err := rw.db.Exec(
		"UPDATE resources SET status = 'disabled', updated_at = ? WHERE id = ?",
		time.Now(), resourceID,
	)
	if err != nil {
		slog.Warn("a resource the data source no longer lists could not be marked disabled; the next check tries again",
			slog.String("resource", resourceID), slog.String("error", err.Error()))
		return
	}
	slog.Info("resource disabled; its settings are kept in case it comes back",
		slog.String("resource", resourceID), slog.String("reason", reason))
}

// updateOrCreateResource updates an existing resource or creates a new one
// Uses internal UUID for stable tracking, pangolin_router_id for Pangolin reference
// Returns the internal UUID of the resource
func (rw *ResourceWatcher) updateOrCreateResource(resource models.Resource, index fetchIndex) (string, error) {
	pangolinRouterID := util.NormalizeID(resource.ID)

	// Step 1: Try to find existing resource by pangolin_router_id
	var internalID, status string
	err := rw.db.QueryRow(`
        SELECT id, status FROM resources
        WHERE pangolin_router_id = ? AND status = 'active'
    `, pangolinRouterID).Scan(&internalID, &status)

	if err == nil {
		// Found by pangolin_router_id - update it (only if changed)
		if err := rw.updateExistingResourceByInternalID(internalID, pangolinRouterID, resource); err != nil {
			return "", err
		}
		return internalID, nil
	}

	if !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("failed to look up exact router identity: %w", err)
	}

	// Step 1b: the same router came back after it was disabled, as a browser
	// gateway's routers do when Pangolin takes it out of maintenance mode. Its
	// exact name and source prove its identity, so the stored resource is
	// made active again with its assignments, rather than a second, empty
	// one being made. When several stored resources with policies could be
	// meant, none is taken and no new one is made: the proxy holds the
	// router back until the person removes the ones that no longer apply.
	internalID, err = rw.dormantResourceFor(resource, pangolinRouterID)
	if err != nil {
		return "", err
	}
	if internalID != "" {
		if err := rw.updateExistingResourceByInternalID(internalID, pangolinRouterID, resource); err != nil {
			return "", err
		}
		slog.Info("a disabled resource is active again; its router is back", slog.String("resource", internalID),
			slog.String("router", pangolinRouterID), slog.String("host", resource.Host))
		return internalID, nil
	}

	// Step 2: the router may have been renamed in Pangolin, so look for its
	// resource by host. Only an unambiguous rename moves a resource (#113).
	internalID, err = rw.renamedResource(resource.Host, index)
	if err != nil {
		return "", err
	}
	if internalID != "" {
		if err := rw.updateExistingResourceByInternalID(internalID, pangolinRouterID, resource); err != nil {
			return "", err
		}
		return internalID, nil
	}

	// Step 3: Check for legacy resources (where id = pangolin_router_id, no internal UUID yet)
	var hasPolicy bool
	err = rw.db.QueryRow(`
        SELECT r.id, r.status, (`+storedSecurityPolicy+`)
        FROM resources r WHERE r.id = ? OR r.pangolin_router_id IS NULL AND r.host = ?
        ORDER BY r.id = ? DESC, r.id
    `, pangolinRouterID, resource.Host, pangolinRouterID).Scan(&internalID, &status, &hasPolicy)

	if err == nil {
		if internalID != pangolinRouterID && hasPolicy {
			return "", fmt.Errorf("cannot rebind legacy resource %s: the host does not prove the identity of its protected route", internalID)
		}
		// Found legacy resource - update it (only if changed)
		if err := rw.updateExistingResourceByInternalID(internalID, pangolinRouterID, resource); err != nil {
			return "", err
		}
		return internalID, nil
	}

	if !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("failed to look up legacy router identity: %w", err)
	}

	// Step 4: No existing resource found, create a new one with UUID
	return rw.createNewResourceWithUUID(resource, pangolinRouterID)
}
