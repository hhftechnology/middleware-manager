package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/hhftechnology/middleware-manager/models"
)

type middlewareWithPriority struct {
	ID       string
	Name     string
	Priority int
}

type externalMiddlewareRef struct {
	Name     string
	Priority int
}

type mtlsConfigData struct {
	CACertPath      string
	Rules           []interface{}
	RequestHeaders  map[string]string
	RejectMessage   string
	RejectCode      int
	RefreshInterval string
	// RevokedSerials are the serial numbers, in decimal, of the revoked
	// client certificates the middleware refuses.
	RevokedSerials []string
}

type resourceData struct {
	ID               string // Internal UUID (stable)
	PangolinRouterID string // Pangolin's router ID (can change)
	Host             string
	ServiceID        string
	Entrypoints      string
	TLSDomains       string
	CustomHeaders    string
	RouterPriority   int
	// RouterPriorityManual is set when the operator chose the priority. Any
	// other stored value is a copy of what the upstream sent.
	RouterPriorityManual bool
	SourceType           string
	MTLSEnabled          bool
	MTLSRules            sql.NullString
	MTLSRequestHdrs      sql.NullString
	MTLSRejectMsg        sql.NullString
	MTLSRejectCode       sql.NullInt64
	MTLSRefresh          sql.NullString
	MTLSExternal         sql.NullString
	TLSHardeningEnabled  bool
	SecureHeadersEnabled bool
	Middlewares          []middlewareWithPriority
	ExternalMiddlewares  []externalMiddlewareRef
	CustomServiceID      sql.NullString
}

// securityConfigData holds global security settings from the database
type securityConfigData struct {
	TLSHardeningEnabled  bool
	SecureHeadersEnabled bool
	PostQuantumOnly      bool
	SecureHeaders        models.SecureHeadersConfig
}

// fetchResourceData loads active resources and their middleware assignments
func (cp *ConfigProxy) fetchResourceData() ([]*resourceData, error) {
	return cp.loadResources(cp.db, "active")
}

// fetchResourceSnapshot loads the active and the disabled resources from one
// read of the database. Read apart, the watcher could make a resource active
// between the two reads, and it would be in neither list: its router would be
// served for that one build without the settings stored for it.
func (cp *ConfigProxy) fetchResourceSnapshot(ctx context.Context) (active, disabled []*resourceData, err error) {
	tx, err := cp.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, nil, fmt.Errorf("failed to start reading the resources: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if active, err = cp.loadResources(tx, "active"); err != nil {
		return nil, nil, err
	}
	if betweenResourceReads != nil {
		betweenResourceReads()
	}
	if disabled, err = cp.loadResources(tx, "disabled"); err != nil {
		return nil, nil, err
	}
	return active, disabled, nil
}

// betweenResourceReads, when set by a test, runs between the two reads of
// fetchResourceSnapshot, where a watcher pass could land.
var betweenResourceReads func()

// resourceQueryer is what loadResources reads through: the database, or a
// transaction for one consistent read.
type resourceQueryer interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

// loadResources loads the resources with this status and their middleware
// assignments.
func (cp *ConfigProxy) loadResources(q resourceQueryer, status string) ([]*resourceData, error) {
	query := `
		SELECT r.id, COALESCE(r.pangolin_router_id, r.id), r.host, r.service_id, r.entrypoints, r.tls_domains,
		       r.custom_headers, r.router_priority, COALESCE(r.router_priority_manual, 0), r.source_type, r.mtls_enabled,
		       r.mtls_rules, r.mtls_request_headers, r.mtls_reject_message, r.mtls_reject_code,
		       r.mtls_refresh_interval, r.mtls_external_data,
		       COALESCE(r.tls_hardening_enabled, 0), COALESCE(r.secure_headers_enabled, 0),
		       rm.middleware_id, rm.priority, m.name as middleware_name,
		       rs.service_id as custom_service_id
		FROM resources r
		LEFT JOIN resource_middlewares rm ON r.id = rm.resource_id
		LEFT JOIN middlewares m ON rm.middleware_id = m.id
		LEFT JOIN resource_services rs ON r.id = rs.resource_id
		WHERE r.status = ?
		ORDER BY r.id, rm.priority DESC
	`
	rows, err := q.Query(query, status)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	resourceMap := make(map[string]*resourceData)

	for rows.Next() {
		var rID, pangolinRouterID, host, serviceID, entrypoints, tlsDomains, customHeaders, sourceType string
		var routerPriority sql.NullInt64
		var priorityManual, mtlsEnabled, tlsHardeningEnabled, secureHeadersEnabled int
		var middlewareID sql.NullString
		var middlewarePriority sql.NullInt64
		var middlewareName sql.NullString
		var customServiceID sql.NullString
		var mtlsRules, mtlsRequestHeaders, mtlsRejectMessage, mtlsRefreshInterval, mtlsExternalData sql.NullString
		var mtlsRejectCode sql.NullInt64

		err := rows.Scan(
			&rID, &pangolinRouterID, &host, &serviceID, &entrypoints, &tlsDomains,
			&customHeaders, &routerPriority, &priorityManual, &sourceType, &mtlsEnabled,
			&mtlsRules, &mtlsRequestHeaders, &mtlsRejectMessage, &mtlsRejectCode,
			&mtlsRefreshInterval, &mtlsExternalData,
			&tlsHardeningEnabled, &secureHeadersEnabled,
			&middlewareID, &middlewarePriority, &middlewareName, &customServiceID,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan resource policy: %w", err)
		}

		data, exists := resourceMap[rID]
		if !exists {
			priority := 100
			if routerPriority.Valid {
				priority = int(routerPriority.Int64)
			}
			data = &resourceData{
				ID:                   rID,
				PangolinRouterID:     pangolinRouterID,
				Host:                 host,
				ServiceID:            serviceID,
				Entrypoints:          entrypoints,
				TLSDomains:           tlsDomains,
				CustomHeaders:        customHeaders,
				RouterPriority:       priority,
				RouterPriorityManual: priorityManual == 1,
				SourceType:           sourceType,
				MTLSEnabled:          mtlsEnabled == 1,
				TLSHardeningEnabled:  tlsHardeningEnabled == 1,
				SecureHeadersEnabled: secureHeadersEnabled == 1,
				CustomServiceID:      customServiceID,
				MTLSRules:            mtlsRules,
				MTLSRequestHdrs:      mtlsRequestHeaders,
				MTLSRejectMsg:        mtlsRejectMessage,
				MTLSRejectCode:       mtlsRejectCode,
				MTLSRefresh:          mtlsRefreshInterval,
				MTLSExternal:         mtlsExternalData,
			}
			resourceMap[rID] = data
		}

		if middlewareID.Valid {
			mwPriority := 100
			if middlewarePriority.Valid {
				mwPriority = int(middlewarePriority.Int64)
			}
			mwName := middlewareID.String // fallback to ID if name not available
			if middlewareName.Valid && middlewareName.String != "" {
				mwName = middlewareName.String
			}
			data.Middlewares = append(data.Middlewares, middlewareWithPriority{
				ID:       middlewareID.String,
				Name:     mwName,
				Priority: mwPriority,
			})
		}
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Load external (Traefik-native) middleware assignments
	extRows, err := q.Query(
		"SELECT resource_id, middleware_name, priority FROM resource_external_middlewares ORDER BY resource_id, priority DESC",
	)
	// These assignments are failed closed. An incomplete read would emit a
	// router with some of its middlewares missing, and a dropped middleware is
	// often the one enforcing an allowlist or an auth step, so the caller gets
	// an error and serves the last good config instead of a weakened one.
	if err != nil {
		return nil, fmt.Errorf("failed to fetch external middlewares: %w", err)
	}
	defer extRows.Close()
	for extRows.Next() {
		var resID, name string
		var priority int
		if err := extRows.Scan(&resID, &name, &priority); err != nil {
			return nil, fmt.Errorf("failed to scan external middleware: %w", err)
		}
		if data, ok := resourceMap[resID]; ok {
			data.ExternalMiddlewares = append(data.ExternalMiddlewares, externalMiddlewareRef{
				Name:     name,
				Priority: priority,
			})
		}
	}
	if err := extRows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read external middlewares: %w", err)
	}

	resources := make([]*resourceData, 0, len(resourceMap))
	for _, id := range slices.Sorted(maps.Keys(resourceMap)) {
		resources = append(resources, resourceMap[id])
	}
	return resources, nil
}

// loadSecurityConfig loads global security configuration from the database
func (cp *ConfigProxy) loadSecurityConfig() (*securityConfigData, error) {
	var tlsHardeningEnabled, secureHeadersEnabled, postQuantumOnly int
	var xContentTypeOptions, xFrameOptions, xXSSProtection, hsts, referrerPolicy, csp, permissionsPolicy string

	err := cp.db.QueryRow(`
		SELECT tls_hardening_enabled, secure_headers_enabled,
		       secure_headers_x_content_type_options, secure_headers_x_frame_options,
		       secure_headers_x_xss_protection, secure_headers_hsts,
		       secure_headers_referrer_policy, secure_headers_csp,
		       secure_headers_permissions_policy, COALESCE(post_quantum_only, 0)
		FROM security_config WHERE id = 1
	`).Scan(
		&tlsHardeningEnabled, &secureHeadersEnabled,
		&xContentTypeOptions, &xFrameOptions,
		&xXSSProtection, &hsts,
		&referrerPolicy, &csp,
		&permissionsPolicy, &postQuantumOnly,
	)

	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			// Return defaults
			return &securityConfigData{
				TLSHardeningEnabled:  false,
				SecureHeadersEnabled: false,
				SecureHeaders:        models.DefaultSecureHeaders(),
			}, nil
		}
		return nil, fmt.Errorf("failed to load security config: %w", err)
	}

	return &securityConfigData{
		TLSHardeningEnabled:  tlsHardeningEnabled == 1,
		SecureHeadersEnabled: secureHeadersEnabled == 1,
		PostQuantumOnly:      postQuantumOnly == 1,
		SecureHeaders: models.SecureHeadersConfig{
			XContentTypeOptions: xContentTypeOptions,
			XFrameOptions:       xFrameOptions,
			XXSSProtection:      xXSSProtection,
			HSTS:                hsts,
			ReferrerPolicy:      referrerPolicy,
			CSP:                 csp,
			PermissionsPolicy:   permissionsPolicy,
		},
	}, nil
}
