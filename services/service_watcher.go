package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/models"
	"github.com/hhftechnology/middleware-manager/util"
)

// ServiceWatcher watches for services using configured data source
type ServiceWatcher struct {
	db            *database.DB
	fetcher       ServiceFetcher
	configManager *ConfigManager
	task          *backgroundTask
}

// NewServiceWatcher creates a new service watcher
func NewServiceWatcher(db *database.DB, configManager *ConfigManager) (*ServiceWatcher, error) {
	// Get the active data source config
	dsConfig, err := configManager.GetActiveDataSourceConfig()
	if err != nil {
		return nil, fmt.Errorf("failed to get active data source config: %w", err)
	}

	// Create the fetcher
	fetcher, err := NewServiceFetcher(dsConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to create service fetcher: %w", err)
	}

	return &ServiceWatcher{
		db:            db,
		fetcher:       fetcher,
		configManager: configManager,
		task:          newBackgroundTask(),
	}, nil
}

// Start begins watching for services
func (sw *ServiceWatcher) Start(interval time.Duration) {
	if !sw.task.begin() {
		return
	}
	defer sw.task.finish()
	log.Printf("Service watcher started, checking every %v", interval)

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	// Do an initial check
	if err := sw.checkServices(); err != nil {
		log.Printf("Initial service check failed: %v", err)
	}

	for {
		select {
		case <-ticker.C:
			// Check if data source config has changed
			if err := sw.refreshFetcher(); err != nil {
				log.Printf("Failed to refresh service fetcher: %v", err)
			}

			if err := sw.checkServices(); err != nil {
				log.Printf("Service check failed: %v", err)
			}
		case <-sw.task.stopping():
			log.Println("Service watcher stopped")
			return
		}
	}
}

// refreshFetcher updates the fetcher if the data source config has changed
func (sw *ServiceWatcher) refreshFetcher() error {
	dsConfig, err := sw.configManager.GetActiveDataSourceConfig()
	if err != nil {
		return fmt.Errorf("failed to get data source config: %w", err)
	}

	// Create a new fetcher with the updated config
	fetcher, err := NewServiceFetcher(dsConfig)
	if err != nil {
		return fmt.Errorf("failed to create service fetcher: %w", err)
	}

	// Update the fetcher
	sw.fetcher = fetcher
	return nil
}

// Stop asks the watcher to stop and waits for its current pass to finish. The
// test-then-set it used to do could close the same channel twice, which is a
// panic, if two goroutines stopped it at once.
func (sw *ServiceWatcher) Stop() {
	sw.task.halt("service watcher")
}

// checkServices fetches services from the configured data source and updates the database
// activeSyncedServiceIDs lists the ids of the active services that came from
// the upstream data source. Only those are tracked for cleanup, so a service
// created by hand is never removed because the data source does not mention
// it. As with the resource watcher, a read that ends early is an error rather
// than a shorter list.
func (sw *ServiceWatcher) activeSyncedServiceIDs() ([]string, error) {
	rows, err := sw.db.Query("SELECT id FROM services WHERE status = 'active' AND source_type = 'pangolin'")
	if err != nil {
		return nil, fmt.Errorf("failed to query existing services: %w", err)
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("failed to scan service id: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read existing services: %w", err)
	}
	return ids, nil
}

func (sw *ServiceWatcher) checkServices() error {

	// Create a context with timeout for the operation
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Fetch services using the configured fetcher
	services, err := sw.fetcher.FetchServices(ctx)
	if err != nil {
		return fmt.Errorf("failed to fetch services: %w", err)
	}

	// Get all existing active Pangolin-synced services from the database
	existingServices, err := sw.activeSyncedServiceIDs()
	if err != nil {
		return err
	}

	// Keep track of services we find
	foundServices := make(map[string]bool)

	// An empty list still runs the pass below, so services the data source no
	// longer has are disabled, as the resource watcher does for resources.
	if len(services.Services) == 0 {
		log.Println("No services found in data source")
	}

	// Process services
	for _, service := range services.Services {
		// Skip invalid services
		if service.ID == "" || service.Type == "" {
			continue
		}

		// Process service
		if err := sw.updateOrCreateService(service); err != nil {
			log.Printf("Error processing service %s: %v", service.ID, err)
			// Continue processing other services even if one fails
			continue
		}

		// Mark normalized version of this service as found
		normalizedID := util.NormalizeID(service.ID)
		foundServices[normalizedID] = true
	}

	// Mark Pangolin-synced services as disabled if they no longer exist in the data source
	// Only affects services with source_type = 'pangolin' (already filtered in the query above)
	for _, serviceID := range existingServices {
		normalizedID := util.NormalizeID(serviceID)
		if !foundServices[normalizedID] {
			log.Printf("Service %s no longer exists in Pangolin, marking as disabled", serviceID)
			_, err := sw.db.Exec(
				"UPDATE services SET status = 'disabled', updated_at = ? WHERE id = ?",
				time.Now(), serviceID,
			)
			if err != nil {
				log.Printf("Error marking service as disabled: %v", err)
			}
		}
	}

	return nil
}

// updateOrCreateService updates the stored copy of a service read from the
// source, or creates it.
//
// The stored copy is the one under the service's normalized id, or failing
// that under that id with a provider suffix such as @file, the first by id.
// Nothing else counts: matching on a prefix alone would take a different
// service whose id merely starts the same way.
func (sw *ServiceWatcher) updateOrCreateService(service models.Service) error {
	normalizedID := util.NormalizeID(service.ID)

	var existingID string
	err := sw.db.QueryRow(
		`SELECT id FROM services WHERE id = ? OR id LIKE ? ESCAPE '\' ORDER BY id <> ?, id LIMIT 1`,
		normalizedID, util.ProviderSuffixPattern(normalizedID), normalizedID,
	).Scan(&existingID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		service.ID = normalizedID
		return sw.createService(service)
	case err != nil:
		return fmt.Errorf("error checking if service exists: %w", err)
	}

	if !shouldUpdateService(sw.db, service, existingID) {
		return nil
	}
	log.Printf("Updating existing service: %s (read as %s)", existingID, service.ID)
	return sw.updateService(service, existingID)
}
