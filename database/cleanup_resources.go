package database

import (
	"database/sql"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/hhftechnology/middleware-manager/util"
)

// CleanupDuplicateResources removes resource duplication from the database
func (db *DB) CleanupDuplicateResources(opts CleanupOptions) error {

	// Get all resources
	// Ordered for the same reason as the services: ties are broken by
	// position, and the position has to be the same on every start.
	rows, err := db.Query("SELECT id, COALESCE(pangolin_router_id, ''), host, service_id, status FROM resources ORDER BY id")
	if err != nil {
		return fmt.Errorf("failed to query resources: %w", err)
	}
	defer rows.Close()

	// Map to track resources by normalized ID
	type resourceInfo struct {
		ID string
		// Name is the router the resource stands for: its router id, or
		// for a resource stored before resources had their own ids, the
		// id itself. The choice of which copy to keep reads this, never a
		// generated id, which says nothing about the router.
		Name      string
		Host      string
		ServiceID string
		Status    string
	}

	// Group by host to find multiple resources for the same host
	hostMap := make(map[string][]resourceInfo)

	// Process each resource
	for rows.Next() {
		var id, routerID, host, serviceID, status string
		if err := rows.Scan(&id, &routerID, &host, &serviceID, &status); err != nil {
			return fmt.Errorf("failed to scan resource: %w", err)
		}

		// Add to host map
		name := routerID
		if name == "" {
			name = id
		}
		hostMap[host] = append(hostMap[host], resourceInfo{
			ID:        id,
			Name:      name,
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

		slog.Debug("several resources share a host", "count", len(resources), "host", host)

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
				normalizedID := util.NormalizeID(res.Name)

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
					slog.Debug("duplicate active resource will be disabled", "id", res.ID)
					resourcesToDelete = append(resourcesToDelete, res.ID)
				} else {
					slog.Debug("active resource kept", "id", res.ID)
				}
			}
		} else if len(activeResources) == 0 && len(disabledResources) > 0 && opts.RecoverCorrupted {
			// No active resources, recover one
			bestIdx := 0
			bestID := ""

			for i, res := range disabledResources {
				normalizedID := util.NormalizeID(res.Name)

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
			slog.Debug("resource will be activated", "id", disabledResources[bestIdx].ID)
			resourcesToActivate = append(resourcesToActivate, disabledResources[bestIdx].ID)

			// If reaping disabled resources, delete the rest
			if opts.ReapDisabled {
				for i, res := range disabledResources {
					if i != bestIdx {
						slog.Debug("disabled duplicate resource will be deleted", "id", res.ID)
						resourcesToDelete = append(resourcesToDelete, res.ID)
					}
				}
			}
		} else if opts.ReapDisabled {
			// Delete all disabled resources if ReapDisabled is true
			for _, res := range disabledResources {
				slog.Debug("disabled duplicate resource will be deleted", "id", res.ID)
				resourcesToDelete = append(resourcesToDelete, res.ID)
			}
		}
	}

	if len(resourcesToDelete) == 0 && len(resourcesToActivate) == 0 {
		return nil
	}

	if opts.DryRun {
		slog.Info("dry run: duplicate resources would be cleaned up", "delete", len(resourcesToDelete), "activate", len(resourcesToActivate))
		return nil
	}

	// Process changes in a transaction
	return db.WithTransaction(func(tx *sql.Tx) error {
		// Activate resources that need activation
		for _, id := range resourcesToActivate {
			slog.Info("resource activated, as the only one left for its host", "id", id)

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
				slog.Info("duplicate resource deleted", "id", id)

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
				slog.Info("duplicate resource disabled", "id", id)

				_, err := tx.Exec(
					"UPDATE resources SET status = 'disabled', updated_at = ? WHERE id = ?",
					time.Now(), id,
				)

				if err != nil {
					return fmt.Errorf("failed to disable resource %s: %w", id, err)
				}
			}
		}

		slog.Info("duplicate resources cleaned up", "deleted_or_disabled", len(resourcesToDelete), "activated", len(resourcesToActivate))
		return nil
	})
}
