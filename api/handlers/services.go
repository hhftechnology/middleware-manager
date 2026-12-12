package handlers

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/hhftechnology/middleware-manager/internal/httpjson"
	"github.com/hhftechnology/middleware-manager/util"
)

// ServiceHandler handles service-related requests
type ServiceHandler struct {
	DB *sql.DB
}

// NewServiceHandler creates a new service handler
func NewServiceHandler(db *sql.DB) *ServiceHandler {
	return &ServiceHandler{DB: db}
}

// GetServices returns all service configurations
// Supports pagination via ?page=N&page_size=M query parameters
// By default only returns active services; use ?status=all to include disabled
func (h *ServiceHandler) GetServices(w http.ResponseWriter, r *http.Request) {
	usePagination := IsPaginationRequested(r)
	params, ok := GetPaginationParams(w, r)
	if !ok {
		return
	}

	// Filter by status - default to active only
	statusFilter, ok := validEnumQuery(w, r, "status", "active", "active", "disabled", "all")
	if !ok {
		return
	}
	statusCondition := "WHERE status = 'active'"
	switch statusFilter {
	case "all":
		statusCondition = ""
	case "disabled":
		statusCondition = "WHERE status = 'disabled'"
	}

	var total int
	if usePagination {
		countQuery := "SELECT COUNT(*) FROM services " + statusCondition
		err := h.DB.QueryRow(countQuery).Scan(&total)
		if err != nil {
			ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to count services", fmt.Errorf("counting services: %w", err))
			return
		}
	}

	query := "SELECT id, name, type, config, COALESCE(status, 'active') as status, COALESCE(source_type, '') as source_type FROM services " + statusCondition + " ORDER BY name"
	var rows *sql.Rows
	var err error

	if usePagination {
		query += " LIMIT ? OFFSET ?"
		rows, err = h.DB.Query(query, params.PageSize, params.Offset)
	} else {
		rows, err = h.DB.Query(query)
	}

	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to fetch services", fmt.Errorf("fetching services: %w", err))
		return
	}
	defer rows.Close()

	services := []map[string]interface{}{}
	for rows.Next() {
		var id, name, typ, configStr, status, sourceType string
		if err := rows.Scan(&id, &name, &typ, &configStr, &status, &sourceType); err != nil {
			slog.Warn("a service row could not be read, so it is left out of the list; check the database file", "error", err)
			continue
		}

		var config map[string]interface{}
		if err := json.Unmarshal([]byte(configStr), &config); err != nil {
			slog.Warn("a service's settings could not be read, so they are shown empty; save the service again in the services screen", "id", id, "error", err)
			config = map[string]interface{}{}
		}

		services = append(services, map[string]interface{}{
			"id":          id,
			"name":        name,
			"type":        typ,
			"config":      config,
			"status":      status,
			"source_type": sourceType,
		})
	}

	if err := rows.Err(); err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error while fetching services", fmt.Errorf("iterating service rows: %w", err))
		return
	}

	if usePagination {
		httpjson.Write(w, http.StatusOK, NewPaginatedResponse(services, total, params))
	} else {
		httpjson.Write(w, http.StatusOK, services)
	}
}

// GetService returns a specific service configuration
func (h *ServiceHandler) GetService(w http.ResponseWriter, r *http.Request) {
	id, ok := validParam(w, r, "id", "The service id")
	if !ok {
		return
	}

	rec, err := h.findServiceByID(id)
	if errors.Is(err, sql.ErrNoRows) {
		ResponseWithError(w, r, http.StatusNotFound, "Service not found")
		return
	} else if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to fetch service", fmt.Errorf("fetching service: %w", err))
		return
	}

	var config map[string]interface{}
	if err := json.Unmarshal([]byte(rec.Config), &config); err != nil {
		slog.Warn("a service's settings could not be read, so they are shown empty; save the service again in the services screen", "id", id, "error", err)
		config = map[string]interface{}{}
	}

	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"id":          rec.ID,
		"name":        rec.Name,
		"type":        rec.Type,
		"config":      config,
		"status":      rec.Status,
		"source_type": rec.SourceType,
	})
}

type serviceRecord struct {
	ID         string
	Name       string
	Type       string
	Config     string
	Status     string
	SourceType string
}

// findServiceByID resolves a service by its exact id, then its normalized id,
// then that id under a provider suffix such as @file, the first by id. Only
// the suffix lookup is a pattern; the ids themselves always match literally.
func (h *ServiceHandler) findServiceByID(id string) (serviceRecord, error) {
	const columns = "SELECT id, name, type, config, COALESCE(status, 'active'), COALESCE(source_type, '') FROM services "
	type lookup struct{ where, arg string }

	lookups := []lookup{{"WHERE id = ?", id}}
	normalized := util.NormalizeID(id)
	if normalized != id {
		lookups = append(lookups, lookup{"WHERE id = ?", normalized})
	}
	if !strings.Contains(normalized, "@") {
		lookups = append(lookups, lookup{`WHERE id LIKE ? ESCAPE '\' ORDER BY id LIMIT 1`, util.ProviderSuffixPattern(normalized)})
	}

	var rec serviceRecord
	for _, l := range lookups {
		err := h.DB.QueryRow(columns+l.where, l.arg).
			Scan(&rec.ID, &rec.Name, &rec.Type, &rec.Config, &rec.Status, &rec.SourceType)
		if err == nil {
			return rec, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return serviceRecord{}, err
		}
	}

	return serviceRecord{}, sql.ErrNoRows
}
