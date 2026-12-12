package services

import (
	"database/sql"
	"fmt"
	"log"
	"time"

	"github.com/google/uuid"
	"github.com/hhftechnology/middleware-manager/models"
)

// updateExistingResourceByInternalID updates an existing resource using its internal UUID
// Only performs update if the data has actually changed
func (rw *ResourceWatcher) updateExistingResourceByInternalID(internalID, pangolinRouterID string, resource models.Resource) error {
	// First, check if any data has actually changed
	var existingPangolinRouterID, existingHost, existingServiceID, existingSourceType, existingEntrypoints string
	var existingRouterPriority int
	var routerPriorityManual int

	err := rw.db.QueryRow(`
        SELECT COALESCE(pangolin_router_id, ''), host, service_id, COALESCE(source_type, ''),
               COALESCE(entrypoints, ''), COALESCE(router_priority, 0), COALESCE(router_priority_manual, 0)
        FROM resources WHERE id = ?
    `, internalID).Scan(&existingPangolinRouterID, &existingHost, &existingServiceID,
		&existingSourceType, &existingEntrypoints, &existingRouterPriority, &routerPriorityManual)

	if err != nil {
		// If we can't read existing data, proceed with update
		log.Printf("Warning: Could not read existing resource %s: %v - will update", internalID, err)
	} else {
		// Check if essential fields have changed
		essentialFieldsChanged := existingPangolinRouterID != pangolinRouterID ||
			existingHost != resource.Host ||
			existingServiceID != resource.ServiceID ||
			existingSourceType != resource.SourceType ||
			existingEntrypoints != resource.Entrypoints

		// Check if router priority needs update (only if not manually overridden)
		priorityNeedsUpdate := resource.RouterPriority > 0 &&
			routerPriorityManual == 0 &&
			existingRouterPriority != resource.RouterPriority

		// If nothing changed, skip the update entirely
		if !essentialFieldsChanged && !priorityNeedsUpdate {
			return nil
		}
	}

	return rw.db.WithTransaction(func(tx *sql.Tx) error {
		log.Printf("Updating resource (internal: %s, pangolin: %s, host: %s, entrypoints: %s)",
			internalID, pangolinRouterID, resource.Host, resource.Entrypoints)

		// Update essential fields and pangolin_router_id, preserve custom configuration
		_, err := tx.Exec(`
            UPDATE resources
            SET pangolin_router_id = ?, host = ?, service_id = ?,
                status = 'active', source_type = ?, entrypoints = ?,
                tls_domains = ?, tcp_enabled = ?, updated_at = ?
            WHERE id = ?
        `, pangolinRouterID, resource.Host, resource.ServiceID, resource.SourceType,
			resource.Entrypoints, resource.TLSDomains, resource.TCPEnabled,
			time.Now(), internalID)

		if err != nil {
			return fmt.Errorf("failed to update resource %s: %w", internalID, err)
		}

		// Update router_priority from Pangolin only if not manually overridden
		if resource.RouterPriority > 0 {
			_, err = tx.Exec(`
                UPDATE resources
                SET router_priority = ?
                WHERE id = ? AND COALESCE(router_priority_manual, 0) = 0
            `, resource.RouterPriority, internalID)

			if err != nil {
				log.Printf("Warning: failed to update router_priority for resource %s: %v", internalID, err)
			}
		}

		return nil
	})
}

// createNewResourceWithUUID creates a new resource with a stable internal UUID
// The UUID remains constant even if Pangolin changes the router ID
// Returns the new internal UUID
func (rw *ResourceWatcher) createNewResourceWithUUID(resource models.Resource, pangolinRouterID string) (string, error) {
	// Generate a new UUID for internal tracking
	internalID := uuid.New().String()

	// Set default values for new resources
	entrypoints := resource.Entrypoints
	if entrypoints == "" {
		entrypoints = "websecure"
	}

	orgID := resource.OrgID
	if orgID == "" {
		orgID = "unknown"
	}

	siteID := resource.SiteID
	if siteID == "" {
		siteID = "unknown"
	}

	tcpEnabledValue := 0
	if resource.TCPEnabled {
		tcpEnabledValue = 1
	}

	// Use default router priority if not set
	routerPriority := resource.RouterPriority
	if routerPriority == 0 {
		routerPriority = 100 // Default priority
	}

	err := rw.db.WithTransaction(func(tx *sql.Tx) error {
		log.Printf("Creating new resource: internal=%s, pangolin=%s, host=%s",
			internalID, pangolinRouterID, resource.Host)

		_, err := tx.Exec(`
            INSERT INTO resources (
                id, pangolin_router_id, host, service_id, org_id, site_id, status, source_type,
                entrypoints, tls_domains, tcp_enabled, tcp_entrypoints, tcp_sni_rule,
                custom_headers, router_priority, router_priority_manual, created_at, updated_at
            ) VALUES (?, ?, ?, ?, ?, ?, 'active', ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?)
        `, internalID, pangolinRouterID, resource.Host, resource.ServiceID, orgID, siteID,
			resource.SourceType, entrypoints, resource.TLSDomains, tcpEnabledValue,
			resource.TCPEntrypoints, resource.TCPSNIRule, resource.CustomHeaders,
			routerPriority, time.Now(), time.Now())

		if err != nil {
			return fmt.Errorf("failed to create resource (internal=%s, pangolin=%s): %w",
				internalID, pangolinRouterID, err)
		}

		log.Printf("Added new resource: %s (internal: %s, pangolin: %s)",
			resource.Host, internalID, pangolinRouterID)
		return nil
	})

	if err != nil {
		return "", err
	}

	return internalID, nil
}
