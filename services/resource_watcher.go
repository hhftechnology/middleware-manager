package services

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/hhftechnology/middleware-manager/database"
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
	}, nil
}

// Start begins watching for resources
func (rw *ResourceWatcher) Start(interval time.Duration) {
	if !rw.task.begin() {
		return
	}
	defer rw.task.finish()
	log.Printf("Resource watcher started, checking every %v", interval)

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	// Do an initial check
	if err := rw.checkResources(); err != nil {
		log.Printf("Initial resource check failed: %v", err)
	}

	for {
		select {
		case <-ticker.C:
			// Check if data source config has changed
			if err := rw.refreshFetcher(); err != nil {
				log.Printf("Failed to refresh resource fetcher: %v", err)
			}

			if err := rw.checkResources(); err != nil {
				log.Printf("Resource check failed: %v", err)
			}
		case <-rw.task.stopping():
			log.Println("Resource watcher stopped")
			return
		}
	}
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

	// Check if there are any resources
	if len(resources.Resources) == 0 {
		log.Println("No resources found in data source")
		// Mark all existing resources as disabled since there are no active resources
		for _, resourceID := range existingResources {
			log.Printf("No active resources, marking resource %s as disabled", resourceID)
			_, err := rw.db.Exec(
				"UPDATE resources SET status = 'disabled', updated_at = ? WHERE id = ?",
				time.Now(), resourceID,
			)
			if err != nil {
				log.Printf("Error marking resource as disabled: %v", err)
			}
		}
		return nil
	}

	index, err := rw.indexFetch(resources.Resources)
	if err != nil {
		return err
	}

	// Process resources
	for _, resource := range resources.Resources {
		// Skip invalid resources
		if resource.Host == "" || resource.ServiceID == "" {
			continue
		}

		// Process resource and get its internal ID
		internalID, err := rw.updateOrCreateResource(resource, index)
		if err != nil {
			log.Printf("Error processing resource %s: %v", resource.ID, err)
			// Continue processing other resources even if one fails
			continue
		}

		// Mark this internal resource ID as found
		foundInternalIDs[internalID] = true
	}

	// Mark resources as disabled if they no longer exist in the data source
	// Now we compare internal UUIDs, which is correct
	for _, resourceID := range existingResources {
		if !foundInternalIDs[resourceID] {
			log.Printf("Resource %s no longer exists, marking as disabled", resourceID)
			_, err := rw.db.Exec(
				"UPDATE resources SET status = 'disabled', updated_at = ? WHERE id = ?",
				time.Now(), resourceID,
			)
			if err != nil {
				log.Printf("Error marking resource as disabled: %v", err)
			}
		}
	}

	return nil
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
	err = rw.db.QueryRow(`
        SELECT id, status FROM resources
        WHERE id = ? OR pangolin_router_id IS NULL AND host = ?
    `, pangolinRouterID, resource.Host).Scan(&internalID, &status)

	if err == nil {
		// Found legacy resource - update it (only if changed)
		if err := rw.updateExistingResourceByInternalID(internalID, pangolinRouterID, resource); err != nil {
			return "", err
		}
		return internalID, nil
	}

	// Step 4: No existing resource found, create a new one with UUID
	return rw.createNewResourceWithUUID(resource, pangolinRouterID)
}
