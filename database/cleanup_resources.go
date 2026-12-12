package database

import (
	"database/sql"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/hhftechnology/middleware-manager/util"
)

// CleanupDuplicateResources removes resource duplication from the database
func (db *DB) CleanupDuplicateResources(opts CleanupOptions) error {
	if opts.LogLevel >= 1 {
		log.Println("Starting cleanup of duplicate resources...")
	}

	// Get all resources
	// Ordered for the same reason as the services: ties are broken by
	// position, and the position has to be the same on every start.
	rows, err := db.Query("SELECT id, host, service_id, status FROM resources ORDER BY id")
	if err != nil {
		return fmt.Errorf("failed to query resources: %w", err)
	}
	defer rows.Close()

	// Map to track resources by normalized ID
	type resourceInfo struct {
		ID        string
		Host      string
		ServiceID string
		Status    string
	}

	// Group by host to find multiple resources for the same host
	hostMap := make(map[string][]resourceInfo)

	// Process each resource
	for rows.Next() {
		var id, host, serviceID, status string
		if err := rows.Scan(&id, &host, &serviceID, &status); err != nil {
			return fmt.Errorf("failed to scan resource: %w", err)
		}

		// Add to host map
		hostMap[host] = append(hostMap[host], resourceInfo{
			ID:        id,
			Host:      host,
			ServiceID: serviceID,
			Status:    status,
		})
	}

	if err := rows.Err(); err != nil {
		return fmt.Errorf("error iterating resources: %w", err)
	}

	// Find hosts with multiple resources
	var resourcesToDelete []string
	var resourcesToActivate []string

	for host, resources := range hostMap {
		if len(resources) <= 1 {
			continue // No duplicates
		}

		if opts.LogLevel >= 2 {
			log.Printf("Found %d resources for host %s", len(resources), host)
		}

		// Sort resources by status (active first) and then by ID complexity
		// We'll keep the active one with the simplest ID
		activeResources := make([]resourceInfo, 0)
		disabledResources := make([]resourceInfo, 0)

		for _, res := range resources {
			if res.Status == "active" {
				activeResources = append(activeResources, res)
			} else {
				disabledResources = append(disabledResources, res)
			}
		}

		// If there are multiple active resources, disable extras
		if len(activeResources) > 1 {
			// Sort to find the one to keep (prioritize simpler IDs)
			bestID := ""
			bestIdx := 0

			for i, res := range activeResources {
				normalizedID := util.NormalizeID(res.ID)

				if bestID == "" {
					bestID = normalizedID
					bestIdx = i
				} else {
					// Prefer router-auth pattern for consistency
					if strings.Contains(normalizedID, "-router-auth") &&
						!strings.Contains(bestID, "-router-auth") {
						bestID = normalizedID
						bestIdx = i
					} else if !strings.Contains(normalizedID, "-router-auth") &&
						strings.Contains(bestID, "-router-auth") {
						// Keep current best
					} else if len(normalizedID) < len(bestID) {
						// Prefer shorter/simpler IDs
						bestID = normalizedID
						bestIdx = i
					}
				}
			}

			// Keep the best one, mark others for deletion
			for i, res := range activeResources {
				if i != bestIdx {
					if opts.LogLevel >= 2 {
						log.Printf("  - Will disable duplicate active resource: %s", res.ID)
					}
					resourcesToDelete = append(resourcesToDelete, res.ID)
				} else if opts.LogLevel >= 2 {
					log.Printf("  - Keeping active resource: %s", res.ID)
				}
			}
		} else if len(activeResources) == 0 && len(disabledResources) > 0 && opts.RecoverCorrupted {
			// No active resources, recover one
			bestIdx := 0
			bestID := ""

			for i, res := range disabledResources {
				normalizedID := util.NormalizeID(res.ID)

				if bestID == "" {
					bestID = normalizedID
					bestIdx = i
				} else if len(normalizedID) < len(bestID) {
					// Prefer shorter/simpler IDs
					bestID = normalizedID
					bestIdx = i
				}
			}

			// Activate the best one
			if opts.LogLevel >= 2 {
				log.Printf("  - Will activate resource: %s", disabledResources[bestIdx].ID)
			}
			resourcesToActivate = append(resourcesToActivate, disabledResources[bestIdx].ID)

			// If reaping disabled resources, delete the rest
			if opts.ReapDisabled {
				for i, res := range disabledResources {
					if i != bestIdx {
						if opts.LogLevel >= 2 {
							log.Printf("  - Will delete disabled resource: %s", res.ID)
						}
						resourcesToDelete = append(resourcesToDelete, res.ID)
					}
				}
			}
		} else if opts.ReapDisabled {
			// Delete all disabled resources if ReapDisabled is true
			for _, res := range disabledResources {
				if opts.LogLevel >= 2 {
					log.Printf("  - Will delete disabled resource: %s", res.ID)
				}
				resourcesToDelete = append(resourcesToDelete, res.ID)
			}
		}
	}

	if len(resourcesToDelete) == 0 && len(resourcesToActivate) == 0 {
		if opts.LogLevel >= 1 {
			log.Println("No resources need cleanup.")
		}
		return nil
	}

	if opts.DryRun {
		log.Printf("DRY RUN: Would delete %d resources and activate %d resources",
			len(resourcesToDelete), len(resourcesToActivate))
		return nil
	}

	// Process changes in a transaction
	return db.WithTransaction(func(tx *sql.Tx) error {
		// Activate resources that need activation
		for _, id := range resourcesToActivate {
			if opts.LogLevel >= 1 {
				log.Printf("Activating resource: %s", id)
			}

			_, err := tx.Exec(
				"UPDATE resources SET status = 'active', updated_at = ? WHERE id = ?",
				time.Now(), id,
			)

			if err != nil {
				return fmt.Errorf("failed to activate resource %s: %w", id, err)
			}
		}

		// Delete or disable resources
		for _, id := range resourcesToDelete {
			if opts.ReapDisabled {
				// Physically delete the resource
				if opts.LogLevel >= 1 {
					log.Printf("Deleting resource: %s", id)
				}

				// First delete any middleware relationships
				if _, err := tx.Exec("DELETE FROM resource_middlewares WHERE resource_id = ?", id); err != nil {
					return fmt.Errorf("failed to delete resource_middlewares for %s: %w", id, err)
				}

				// Then delete any service relationships
				if _, err := tx.Exec("DELETE FROM resource_services WHERE resource_id = ?", id); err != nil {
					return fmt.Errorf("failed to delete resource_services for %s: %w", id, err)
				}

				// Finally delete the resource
				if _, err := tx.Exec("DELETE FROM resources WHERE id = ?", id); err != nil {
					return fmt.Errorf("failed to delete resource %s: %w", id, err)
				}
			} else {
				// Just mark as disabled
				if opts.LogLevel >= 1 {
					log.Printf("Disabling resource: %s", id)
				}

				_, err := tx.Exec(
					"UPDATE resources SET status = 'disabled', updated_at = ? WHERE id = ?",
					time.Now(), id,
				)

				if err != nil {
					return fmt.Errorf("failed to disable resource %s: %w", id, err)
				}
			}
		}

		if opts.LogLevel >= 1 {
			log.Printf("Resource cleanup complete. Deleted/disabled %d resources, activated %d resources",
				len(resourcesToDelete), len(resourcesToActivate))
		}
		return nil
	})
}
