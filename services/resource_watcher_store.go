package services

import (
	"database/sql"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/hhftechnology/middleware-manager/models"
)

// updateExistingResourceByInternalID updates an existing resource using its internal UUID
// Only performs update if the data has actually changed
func (rw *ResourceWatcher) updateExistingResourceByInternalID(internalID, pangolinRouterID string, resource models.Resource) error {
	// First, check if any data has actually changed
	var existingPangolinRouterID, existingHost, existingServiceID, existingSourceType, existingEntrypoints, existingStatus string
	var existingRouterPriority int
	var routerPriorityManual int

	err := rw.db.QueryRow(`
        SELECT COALESCE(pangolin_router_id, ''), host, service_id, COALESCE(source_type, ''),
               COALESCE(entrypoints, ''), COALESCE(router_priority, 0), COALESCE(router_priority_manual, 0),
               COALESCE(status, '')
        FROM resources WHERE id = ?
    `, internalID).Scan(&existingPangolinRouterID, &existingHost, &existingServiceID,
		&existingSourceType, &existingEntrypoints, &existingRouterPriority, &routerPriorityManual, &existingStatus)

	if err != nil {
		// If we can't read existing data, proceed with update
		slog.Debug("stored resource could not be read for comparison; updating it", slog.String("resource", internalID), slog.String("error", err.Error()))
	} else {
		// Check if essential fields have changed. A disabled resource whose
		// router is back is always written, so it becomes active again.
		essentialFieldsChanged := existingStatus != "active" ||
			existingPangolinRouterID != pangolinRouterID ||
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
		slog.Info("resource updated from the data source", slog.String("resource", internalID),
			slog.String("router", pangolinRouterID), slog.String("host", resource.Host), slog.String("entrypoints", resource.Entrypoints))

		// Update essential fields and pangolin_router_id, preserve custom
		// configuration. TLS domains are the source's only where the source
		// reads them (Traefik's router TLS); Pangolin supplies none, so a
		// saved value stays. TCP settings are only ever set here, by hand.
		_, err := tx.Exec(`
            UPDATE resources
            SET pangolin_router_id = ?, host = ?, service_id = ?,
                status = 'active', source_type = ?, entrypoints = ?,
                tls_domains = CASE WHEN ? THEN ? ELSE tls_domains END, updated_at = ?
            WHERE id = ?
        `, pangolinRouterID, resource.Host, resource.ServiceID, resource.SourceType,
			resource.Entrypoints, suppliesTLSDomains(resource.SourceType), resource.TLSDomains,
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
				slog.Warn("the router priority from the data source was not stored; the resource keeps its previous priority",
					slog.String("resource", internalID), slog.String("error", err.Error()))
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

	// Set default values for new resources. Entry points the source does not
	// give are stored as unknown, not guessed: a guess would count as Traefik
	// adding a middleware on an entry point the router may not be on.
	entrypoints := resource.Entrypoints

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

		slog.Info("new resource from the data source", slog.String("resource", internalID),
			slog.String("router", pangolinRouterID), slog.String("host", resource.Host))
		return nil
	})

	if err != nil {
		return "", err
	}

	return internalID, nil
}

// suppliesTLSDomains reports whether a data source reads a router's TLS
// domains, so its value replaces the stored one.
func suppliesTLSDomains(sourceType string) bool {
	return sourceType == string(models.TraefikAPI)
}

// Mirror gateway policy on newly stored roles and legacy partially enabled
// gateways. Read and write in one transaction so a concurrent disable wins.
func (rw *ResourceWatcher) syncGatewayMTLS() error {
	return rw.db.WithTransaction(func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT id,COALESCE(pangolin_router_id,id),status,COALESCE(mtls_enabled,0)
			FROM resources WHERE source_type='pangolin' AND COALESCE(pangolin_router_id,id) LIKE 'bg-r%'`)
		if err != nil {
			return err
		}
		defer rows.Close()
		protected := map[string]bool{}
		pending := map[string]string{}
		for rows.Next() {
			var id, router, status string
			var on bool
			if err := rows.Scan(&id, &router, &status, &on); err != nil {
				return err
			}
			group, ok := models.ClassifyRouter(string(models.PangolinAPI), router)
			if !ok {
				continue
			}
			if on {
				protected[group.Key] = true
			} else if status == "active" {
				pending[id] = group.Key
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for id, key := range pending {
			if protected[key] {
				if _, err := tx.Exec("UPDATE resources SET mtls_enabled=1,tls_hardening_enabled=0,updated_at=? WHERE id=?", time.Now(), id); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
