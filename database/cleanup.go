package database

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"strings"
	"time"
)

// CleanupOptions contains options for controlling cleanup operations
type CleanupOptions struct {
	DryRun           bool // If true, logs what would be done without making changes
	LogLevel         int  // 0=errors only, 1=basic info, 2=verbose
	MaxDeleteBatch   int  // Maximum number of items to delete in one batch
	ReapDisabled     bool // If true, physically delete disabled resources
	RecoverCorrupted bool // If true, attempt to recover corrupted resources
}

// DefaultCleanupOptions returns the default cleanup options
func DefaultCleanupOptions() CleanupOptions {
	return CleanupOptions{
		DryRun:           false,
		LogLevel:         1,
		MaxDeleteBatch:   100,
		ReapDisabled:     false,
		RecoverCorrupted: true,
	}
}

// normalizeID returns the part of a service id before its provider suffix,
// which is what two duplicate services share.
func normalizeID(id string) string {
	// Extract the base name (everything before the first @)
	baseName := id
	if idx := strings.Index(id, "@"); idx > 0 {
		baseName = id[:idx]
	}
	return baseName
}

// CleanupDuplicateServices removes services that differ only by provider
// suffix, keeping one per base name. A resource assigned to a removed
// duplicate is moved to the service that stays.
func (db *DB) CleanupDuplicateServices(opts CleanupOptions) error {
	if opts.LogLevel >= 1 {
		log.Println("Starting cleanup of duplicate services...")
	}

	// Get all services
	// Ordered, so that which of two equally good duplicates is kept does not
	// depend on the order rows happen to come back in.
	rows, err := db.Query("SELECT id, name, type, config FROM services ORDER BY id")
	if err != nil {
		return fmt.Errorf("failed to query services: %w", err)
	}
	defer rows.Close()

	// Map to track unique base names
	type serviceInfo struct {
		ID     string
		Config string
	}
	uniqueServices := make(map[string]serviceInfo)
	var servicesToDelete []string

	// Process each service - COMPLETE the duplicate detection logic
	for rows.Next() {
		var id, name, typ, configStr string
		if err := rows.Scan(&id, &name, &typ, &configStr); err != nil {
			return fmt.Errorf("failed to scan service: %w", err)
		}

		// Get normalized ID
		normalizedID := normalizeID(id)

		// If we've already seen this normalized ID, check which one to keep
		if existing, found := uniqueServices[normalizedID]; found {
			// Determine which one to keep:
			// 1. Prefer versions without provider suffixes or with @file suffix
			// 2. If both have same suffix type, keep the one with simpler/shorter ID
			keepNew := false

			existingHasSuffix := strings.Contains(existing.ID, "@")
			newHasSuffix := strings.Contains(id, "@")

			if existingHasSuffix && !newHasSuffix {
				// Keep the one without suffix
				keepNew = true
			} else if !existingHasSuffix && newHasSuffix {
				// Keep existing without suffix
				keepNew = false
			} else if strings.HasSuffix(id, "@file") && !strings.HasSuffix(existing.ID, "@file") {
				// Prefer @file suffix
				keepNew = true
			} else if !strings.HasSuffix(id, "@file") && strings.HasSuffix(existing.ID, "@file") {
				// Keep existing with @file
				keepNew = false
			} else {
				// Both have same suffix type, keep the one with simpler ID
				if len(existing.ID) > len(id) {
					keepNew = true
				}
			}

			if keepNew {
				// The new one is better, mark the old one for deletion
				if opts.LogLevel >= 2 {
					log.Printf("Duplicate found: keeping %s, will delete %s", id, existing.ID)
				}
				servicesToDelete = append(servicesToDelete, existing.ID)
				uniqueServices[normalizedID] = serviceInfo{id, configStr}
			} else {
				// The existing one is better, mark this one for deletion
				if opts.LogLevel >= 2 {
					log.Printf("Duplicate found: keeping %s, will delete %s", existing.ID, id)
				}
				servicesToDelete = append(servicesToDelete, id)
			}
		} else {
			// First time seeing this normalized ID
			uniqueServices[normalizedID] = serviceInfo{id, configStr}
		}
	}

	if err := rows.Err(); err != nil {
		return fmt.Errorf("error iterating services: %w", err)
	}

	if len(servicesToDelete) == 0 {
		if opts.LogLevel >= 1 {
			log.Println("No duplicate services found.")
		}
		return nil
	}

	if opts.DryRun {
		log.Printf("DRY RUN: Would delete %d duplicate services", len(servicesToDelete))
		for _, id := range servicesToDelete {
			log.Printf("  - %s", id)
		}
		return nil
	}

	// Use timeout transaction to prevent indefinite locks
	ctx := context.Background()
	timeout := 30 * time.Second

	return db.WithTimeoutTransaction(ctx, timeout, func(tx *sql.Tx) error {
		// Process in smaller batches to reduce lock time
		batchSize := opts.MaxDeleteBatch
		if batchSize <= 0 {
			batchSize = 50 // Default batch size
		}

		for i := 0; i < len(servicesToDelete); i += batchSize {
			end := i + batchSize
			if end > len(servicesToDelete) {
				end = len(servicesToDelete)
			}

			batch := servicesToDelete[i:end]

			// Move each assignment to the service that stays before the
			// duplicate goes. OR IGNORE covers a resource already assigned
			// to both; its leftover row is removed with the duplicate.
			for _, id := range batch {
				keeper := uniqueServices[normalizeID(id)].ID
				if _, err := tx.Exec("UPDATE OR IGNORE resource_services SET service_id = ? WHERE service_id = ?", keeper, id); err != nil {
					return fmt.Errorf("failed to move assignments from service %s to %s: %w", id, keeper, err)
				}
			}

			// Use batch DELETE with IN clause for better performance
			if len(batch) > 1 {
				placeholders := strings.Repeat("?,", len(batch)-1) + "?"
				args := make([]interface{}, len(batch))
				for i, id := range batch {
					args[i] = id
				}

				// First remove relationships in batch
				_, err := tx.Exec(
					fmt.Sprintf("DELETE FROM resource_services WHERE service_id IN (%s)", placeholders),
					args...,
				)
				if err != nil {
					return fmt.Errorf("failed to delete service relationships: %w", err)
				}

				// Then delete services in batch
				_, err = tx.Exec(
					fmt.Sprintf("DELETE FROM services WHERE id IN (%s)", placeholders),
					args...,
				)
				if err != nil {
					return fmt.Errorf("failed to delete services: %w", err)
				}

				if opts.LogLevel >= 1 {
					log.Printf("Deleted batch of %d services", len(batch))
				}
			} else {
				// Single item - original logic
				id := batch[0]
				if _, err := tx.Exec("DELETE FROM resource_services WHERE service_id = ?", id); err != nil {
					return fmt.Errorf("failed to delete resource_service references for %s: %w", id, err)
				}
				if _, err := tx.Exec("DELETE FROM services WHERE id = ?", id); err != nil {
					return fmt.Errorf("failed to delete service %s: %w", id, err)
				}
			}
		}

		return nil
	})
}

// PerformFullCleanup runs a comprehensive cleanup of the database
func (db *DB) PerformFullCleanup(opts CleanupOptions) error {
	// First clean up services
	if err := db.CleanupDuplicateServices(opts); err != nil {
		return fmt.Errorf("service cleanup failed: %w", err)
	}

	// Then clean up resources
	if err := db.CleanupDuplicateResources(opts); err != nil {
		return fmt.Errorf("resource cleanup failed: %w", err)
	}

	return nil
}
