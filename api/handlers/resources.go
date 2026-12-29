package handlers

import (
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/hhftechnology/middleware-manager/internal/httpjson"
	"github.com/hhftechnology/middleware-manager/models"
	"github.com/hhftechnology/middleware-manager/services"
)

// ResourceHandler handles resource-related requests
type ResourceHandler struct {
	DB *sql.DB
	// Entrypoints, when set, says which middlewares Traefik's entry points
	// already add, so assigning the very same one again is refused.
	Entrypoints func() *services.EntrypointSnapshot
}

// NewResourceHandler creates a new resource handler
func NewResourceHandler(db *sql.DB) *ResourceHandler {
	return &ResourceHandler{DB: db}
}

// GetResources returns all resources and their assigned middlewares
// Supports pagination via ?page=N&page_size=M query parameters
// Supports filtering by source_type via ?source_type=pangolin|traefik
// Supports filtering by status via ?status=active|disabled (default: active)
func (h *ResourceHandler) GetResources(w http.ResponseWriter, r *http.Request) {
	// Check if pagination is requested
	usePagination := IsPaginationRequested(r)
	params, ok := GetPaginationParams(w, r)
	if !ok {
		return
	}

	// Get optional filters. An unknown value is refused rather than filtering
	// everything out: the two sets are closed, and a typo should say so.
	sourceType, ok := validEnumQuery(w, r, "source_type", "", "pangolin", "traefik")
	if !ok {
		return
	}
	statusFilter, ok := validEnumQuery(w, r, "status", "active", "active", "disabled", "all")
	if !ok {
		return
	}

	// Build WHERE clause for filters
	whereClause := ""
	var filterArgs []interface{}

	if statusFilter != "" && statusFilter != "all" {
		whereClause = " WHERE r.status = ?"
		filterArgs = append(filterArgs, statusFilter)
	}

	if sourceType != "" {
		if whereClause == "" {
			whereClause = " WHERE r.source_type = ?"
		} else {
			whereClause += " AND r.source_type = ?"
		}
		filterArgs = append(filterArgs, sourceType)
	}

	var total int
	if usePagination {
		// Get total count for pagination with filters
		countQuery := "SELECT COUNT(*) FROM resources r" + whereClause
		err := h.DB.QueryRow(countQuery, filterArgs...).Scan(&total)
		if err != nil {
			ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to count resources", fmt.Errorf("counting resources: %w", err))
			return
		}
	}

	// Build query with optional pagination and filters
	query := `
		SELECT r.id, COALESCE(r.pangolin_router_id, r.id), r.host, r.service_id, r.org_id, r.site_id, r.status,
		       r.entrypoints, r.tls_domains, r.tcp_enabled, r.tcp_entrypoints, r.tcp_sni_rule,
		       r.custom_headers, r.mtls_enabled, r.router_priority, r.source_type,
		       r.mtls_rules, r.mtls_request_headers, r.mtls_reject_message, r.mtls_reject_code,
		       r.mtls_refresh_interval, r.mtls_external_data,
		       COALESCE(r.tls_hardening_enabled, 0), COALESCE(r.secure_headers_enabled, 0),
		       GROUP_CONCAT(m.id || ':' || m.name || ':' || rm.priority, ',') as middlewares
		FROM resources r
		LEFT JOIN resource_middlewares rm ON r.id = rm.resource_id
		LEFT JOIN middlewares m ON rm.middleware_id = m.id
	` + whereClause + `
		GROUP BY r.id
		ORDER BY r.id
	`

	var rows *sql.Rows
	var err error

	if usePagination {
		query += " LIMIT ? OFFSET ?"
		args := append(filterArgs, params.PageSize, params.Offset)
		rows, err = h.DB.Query(query, args...)
	} else {
		rows, err = h.DB.Query(query, filterArgs...)
	}

	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to fetch resources", fmt.Errorf("fetching resources: %w", err))
		return
	}
	defer rows.Close()

	var resources []map[string]interface{}
	for rows.Next() {
		var id, pangolinRouterID, host, serviceID, orgID, siteID, status, entrypoints, tlsDomains, tcpEntrypoints, tcpSNIRule, customHeaders, sourceType string
		var tcpEnabled int
		var mtlsEnabled int
		var tlsHardeningEnabled, secureHeadersEnabled int
		var routerPriority sql.NullInt64
		var middlewares sql.NullString
		var mtlsRules, mtlsRequestHeaders, mtlsRejectMessage, mtlsRefreshInterval, mtlsExternalData sql.NullString
		var mtlsRejectCode sql.NullInt64

		if err := rows.Scan(&id, &pangolinRouterID, &host, &serviceID, &orgID, &siteID, &status,
			&entrypoints, &tlsDomains, &tcpEnabled, &tcpEntrypoints, &tcpSNIRule,
			&customHeaders, &mtlsEnabled, &routerPriority, &sourceType,
			&mtlsRules, &mtlsRequestHeaders, &mtlsRejectMessage, &mtlsRejectCode,
			&mtlsRefreshInterval, &mtlsExternalData,
			&tlsHardeningEnabled, &secureHeadersEnabled,
			&middlewares); err != nil {
			slog.Warn("a resource row could not be read, so it is left out of the list; check the database file", "error", err)
			continue
		}

		priority := 200
		if routerPriority.Valid {
			priority = int(routerPriority.Int64)
		}

		resource := map[string]interface{}{
			"id":                     id,
			"pangolin_router_id":     pangolinRouterID,
			"host":                   host,
			"service_id":             serviceID,
			"org_id":                 orgID,
			"site_id":                siteID,
			"status":                 status,
			"entrypoints":            entrypoints,
			"tls_domains":            tlsDomains,
			"tcp_enabled":            tcpEnabled > 0,
			"tcp_entrypoints":        tcpEntrypoints,
			"tcp_sni_rule":           tcpSNIRule,
			"custom_headers":         customHeaders,
			"mtls_enabled":           mtlsEnabled > 0,
			"router_priority":        priority,
			"source_type":            sourceType,
			"tls_hardening_enabled":  tlsHardeningEnabled > 0,
			"secure_headers_enabled": secureHeadersEnabled > 0,
		}
		addResourceGroup(resource, sourceType, pangolinRouterID)

		if mtlsRules.Valid {
			resource["mtls_rules"] = mtlsRules.String
		}
		if mtlsRequestHeaders.Valid {
			resource["mtls_request_headers"] = mtlsRequestHeaders.String
		}
		if mtlsRejectMessage.Valid {
			resource["mtls_reject_message"] = mtlsRejectMessage.String
		}
		if mtlsRejectCode.Valid {
			resource["mtls_reject_code"] = mtlsRejectCode.Int64
		}
		if mtlsRefreshInterval.Valid {
			resource["mtls_refresh_interval"] = mtlsRefreshInterval.String
		}
		if mtlsExternalData.Valid {
			resource["mtls_external_data"] = mtlsExternalData.String
		}

		if middlewares.Valid {
			resource["middlewares"] = middlewares.String
		} else {
			resource["middlewares"] = ""
		}

		resource["external_middlewares"] = ""
		resources = append(resources, resource)
	}

	if err := rows.Err(); err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to fetch resources", fmt.Errorf("reading resource rows: %w", err))
		return
	}

	// Batch-load external middlewares for all resources
	if len(resources) > 0 {
		extRows, err := h.DB.Query(
			"SELECT resource_id, middleware_name, priority, provider FROM resource_external_middlewares ORDER BY resource_id, priority DESC",
		)
		if err != nil {
			slog.Warn("external middlewares could not be read, so the resource list shows none; check the database file", "error", err)
		} else {
			defer extRows.Close()
			extMap := make(map[string][]string)
			for extRows.Next() {
				var resID, name, provider string
				var priority int
				if err := extRows.Scan(&resID, &name, &priority, &provider); err != nil {
					slog.Warn("an external middleware row could not be read, so it is left out; check the database file", "error", err)
					continue
				}
				extMap[resID] = append(extMap[resID], fmt.Sprintf("%s:%d:%s", name, priority, provider))
			}
			// A loop that stops early otherwise looks like a resource with no
			// external middlewares, which is indistinguishable from the truth.
			if err := extRows.Err(); err != nil {
				slog.Warn("reading external middlewares stopped early, so some resources may show none; check the database file", "error", err)
			}
			for i, res := range resources {
				if parts, ok := extMap[res["id"].(string)]; ok {
					resources[i]["external_middlewares"] = strings.Join(parts, ",")
				}
			}
		}
	}

	// Return paginated or regular response
	if usePagination {
		httpjson.Write(w, http.StatusOK, NewPaginatedResponse(resources, total, params))
	} else {
		httpjson.Write(w, http.StatusOK, resources)
	}
}

// GetResource returns a specific resource
func (h *ResourceHandler) GetResource(w http.ResponseWriter, r *http.Request) {
	id, ok := validParam(w, r, "id", "The resource id")
	if !ok {
		return
	}

	var pangolinRouterID, host, serviceID, orgID, siteID, status, entrypoints, tlsDomains, tcpEntrypoints, tcpSNIRule, customHeaders, sourceType string
	var tcpEnabled int
	var mtlsEnabled int
	var tlsHardeningEnabled, secureHeadersEnabled int
	var routerPriority sql.NullInt64
	var middlewares sql.NullString
	var mtlsRules, mtlsRequestHeaders, mtlsRejectMessage, mtlsRefreshInterval, mtlsExternalData sql.NullString
	var mtlsRejectCode sql.NullInt64

	err := h.DB.QueryRow(`
        SELECT COALESCE(r.pangolin_router_id, r.id), r.host, r.service_id, r.org_id, r.site_id, r.status,
               r.entrypoints, r.tls_domains, r.tcp_enabled, r.tcp_entrypoints, r.tcp_sni_rule,
               r.custom_headers, r.mtls_enabled, r.router_priority, r.source_type,
               r.mtls_rules, r.mtls_request_headers, r.mtls_reject_message, r.mtls_reject_code,
               r.mtls_refresh_interval, r.mtls_external_data,
               COALESCE(r.tls_hardening_enabled, 0), COALESCE(r.secure_headers_enabled, 0),
               GROUP_CONCAT(m.id || ':' || m.name || ':' || rm.priority, ',') as middlewares
        FROM resources r
        LEFT JOIN resource_middlewares rm ON r.id = rm.resource_id
        LEFT JOIN middlewares m ON rm.middleware_id = m.id
        WHERE r.id = ?
        GROUP BY r.id
    `, id).Scan(&pangolinRouterID, &host, &serviceID, &orgID, &siteID, &status,
		&entrypoints, &tlsDomains, &tcpEnabled, &tcpEntrypoints, &tcpSNIRule,
		&customHeaders, &mtlsEnabled, &routerPriority, &sourceType,
		&mtlsRules, &mtlsRequestHeaders, &mtlsRejectMessage, &mtlsRejectCode,
		&mtlsRefreshInterval, &mtlsExternalData,
		&tlsHardeningEnabled, &secureHeadersEnabled,
		&middlewares)

	if errors.Is(err, sql.ErrNoRows) {
		ResponseWithError(w, r, http.StatusNotFound, fmt.Sprintf("Resource not found: %s", id))
		return
	} else if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to fetch resource", fmt.Errorf("fetching resource: %w", err))
		return
	}

	// Use default priority if null
	priority := 200 // Default value
	if routerPriority.Valid {
		priority = int(routerPriority.Int64)
	}

	resource := map[string]interface{}{
		"id":                     id,
		"pangolin_router_id":     pangolinRouterID,
		"host":                   host,
		"service_id":             serviceID,
		"org_id":                 orgID,
		"site_id":                siteID,
		"status":                 status,
		"entrypoints":            entrypoints,
		"tls_domains":            tlsDomains,
		"tcp_enabled":            tcpEnabled > 0,
		"tcp_entrypoints":        tcpEntrypoints,
		"tcp_sni_rule":           tcpSNIRule,
		"custom_headers":         customHeaders,
		"mtls_enabled":           mtlsEnabled > 0,
		"router_priority":        priority,
		"source_type":            sourceType,
		"tls_hardening_enabled":  tlsHardeningEnabled > 0,
		"secure_headers_enabled": secureHeadersEnabled > 0,
	}
	addResourceGroup(resource, sourceType, pangolinRouterID)

	if mtlsRules.Valid {
		resource["mtls_rules"] = mtlsRules.String
	}
	if mtlsRequestHeaders.Valid {
		resource["mtls_request_headers"] = mtlsRequestHeaders.String
	}
	if mtlsRejectMessage.Valid {
		resource["mtls_reject_message"] = mtlsRejectMessage.String
	}
	if mtlsRejectCode.Valid {
		resource["mtls_reject_code"] = mtlsRejectCode.Int64
	}
	if mtlsRefreshInterval.Valid {
		resource["mtls_refresh_interval"] = mtlsRefreshInterval.String
	}
	if mtlsExternalData.Valid {
		resource["mtls_external_data"] = mtlsExternalData.String
	}

	if middlewares.Valid {
		resource["middlewares"] = middlewares.String
	} else {
		resource["middlewares"] = ""
	}

	// Fetch external (Traefik-native) middlewares assigned to this resource
	extRows, err := h.DB.Query(
		"SELECT middleware_name, priority, provider FROM resource_external_middlewares WHERE resource_id = ? ORDER BY priority DESC",
		id,
	)
	if err != nil {
		slog.Warn("a resource's external middlewares could not be read, so it shows none; check the database file", "resource_id", id, "error", err)
		resource["external_middlewares"] = ""
	} else {
		defer extRows.Close()
		var extParts []string
		for extRows.Next() {
			var name, provider string
			var priority int
			if err := extRows.Scan(&name, &priority, &provider); err != nil {
				slog.Warn("an external middleware row could not be read, so it is left out; check the database file", "error", err)
				continue
			}
			extParts = append(extParts, fmt.Sprintf("%s:%d:%s", name, priority, provider))
		}
		if err := extRows.Err(); err != nil {
			slog.Warn("reading a resource's external middlewares stopped early, so some may be missing; check the database file", "resource_id", id, "error", err)
		}
		resource["external_middlewares"] = strings.Join(extParts, ",")
	}

	httpjson.Write(w, http.StatusOK, resource)
}

// addResourceGroup names the logical resource a stored router belongs to, so
// a list can show a Pangolin browser gateway's routers as one resource. The
// three fields are always present and empty for a router that stands alone;
// they describe the row and change nothing about it.
func addResourceGroup(resource map[string]interface{}, sourceType, routerID string) {
	group, _ := models.ClassifyRouter(sourceType, routerID)
	resource["group_key"] = group.Key
	resource["group_kind"] = group.Kind
	resource["group_role"] = group.Role
}
