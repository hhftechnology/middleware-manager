package handlers

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/hhftechnology/middleware-manager/internal/httpjson"
)

// AssignServiceToResource assigns a service to a resource
func (h *ServiceHandler) AssignServiceToResource(w http.ResponseWriter, r *http.Request) {
	resourceID, ok := validParam(w, r, "id", "The resource id")
	if !ok {
		return
	}

	var input struct {
		ServiceID string `json:"service_id" binding:"required"`
	}

	if err := httpjson.Decode(r, &input); err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}

	// Verify resource exists
	var exists int
	var status string
	err := h.DB.QueryRow("SELECT 1, status FROM resources WHERE id = ?", resourceID).Scan(&exists, &status)
	if errors.Is(err, sql.ErrNoRows) {
		ResponseWithError(w, r, http.StatusNotFound, "Resource not found")
		return
	} else if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("checking resource existence: %w", err))
		return
	}

	// Don't allow attaching services to disabled resources
	if status == "disabled" {
		ResponseWithError(w, r, http.StatusBadRequest, "Cannot assign service to a disabled resource")
		return
	}

	// Verify service exists (supports normalized IDs / provider suffixes)
	serviceRec, err := h.findServiceByID(input.ServiceID)
	if errors.Is(err, sql.ErrNoRows) {
		ResponseWithError(w, r, http.StatusNotFound, "Service not found")
		return
	} else if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("checking service existence: %w", err))
		return
	}

	// Insert or update the resource service relationship using a transaction
	tx, err := h.DB.BeginTx(r.Context(), nil)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("beginning transaction: %w", err))
		return
	}

	// Every way out of the handler that does not commit rolls back, which is
	// what releases the connection and the write lock the transaction holds.
	// After a commit the rollback does nothing.
	defer func() { _ = tx.Rollback() }()

	// First delete any existing relationship
	_, err = tx.Exec(
		"DELETE FROM resource_services WHERE resource_id = ?",
		resourceID,
	)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("removing existing relationship: %w", err))
		return
	}

	// Then insert the new relationship
	_, err = tx.Exec(
		"INSERT INTO resource_services (resource_id, service_id) VALUES (?, ?)",
		resourceID, serviceRec.ID,
	)

	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to assign service", fmt.Errorf("assigning service: %w", err))
		return
	}

	// Commit the transaction
	if err = tx.Commit(); err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("committing transaction: %w", err))
		return
	}

	slog.Info("service assigned", "service_id", serviceRec.ID, "resource_id", resourceID)
	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"resource_id": resourceID,
		"service_id":  serviceRec.ID,
	})
}

// RemoveServiceFromResource removes a service from a resource
func (h *ServiceHandler) RemoveServiceFromResource(w http.ResponseWriter, r *http.Request) {
	resourceID, ok := validParam(w, r, "id", "The resource id")
	if !ok {
		return
	}

	// Delete the relationship using a transaction
	tx, err := h.DB.BeginTx(r.Context(), nil)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("beginning transaction: %w", err))
		return
	}

	// Every way out of the handler that does not commit rolls back, which is
	// what releases the connection and the write lock the transaction holds.
	// After a commit the rollback does nothing.
	defer func() { _ = tx.Rollback() }()

	result, err := tx.Exec(
		"DELETE FROM resource_services WHERE resource_id = ?",
		resourceID,
	)

	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to remove service", fmt.Errorf("removing service: %w", err))
		return
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("getting rows affected: %w", err))
		return
	}

	if rowsAffected == 0 {
		ResponseWithError(w, r, http.StatusNotFound, "Resource service relationship not found")
		return
	}

	// Commit the transaction
	if err = tx.Commit(); err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("committing transaction: %w", err))
		return
	}

	slog.Info("service removed from resource", "resource_id", resourceID)
	httpjson.Write(w, http.StatusOK, map[string]interface{}{"message": "Service removed from resource successfully"})
}

// GetResourceService returns the service associated with a resource
func (h *ServiceHandler) GetResourceService(w http.ResponseWriter, r *http.Request) {
	resourceID, ok := validParam(w, r, "id", "The resource id")
	if !ok {
		return
	}

	var serviceID string
	err := h.DB.QueryRow("SELECT service_id FROM resource_services WHERE resource_id = ?", resourceID).Scan(&serviceID)
	if errors.Is(err, sql.ErrNoRows) {
		ResponseWithError(w, r, http.StatusNotFound, "No service assigned to this resource")
		return
	} else if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to fetch resource service", fmt.Errorf("fetching resource service: %w", err))
		return
	}

	// Get service details
	var name, typ, configStr string
	err = h.DB.QueryRow("SELECT name, type, config FROM services WHERE id = ?", serviceID).Scan(&name, &typ, &configStr)
	if errors.Is(err, sql.ErrNoRows) {
		ResponseWithError(w, r, http.StatusNotFound, "Service not found")
		return
	} else if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to fetch service", fmt.Errorf("fetching service: %w", err))
		return
	}

	var config map[string]interface{}
	if err := json.Unmarshal([]byte(configStr), &config); err != nil {
		slog.Warn("a service's settings could not be read, so they are shown empty; save the service again in the services screen", "id", serviceID, "error", err)
		config = map[string]interface{}{}
	}

	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"resource_id": resourceID,
		"service": map[string]interface{}{
			"id":     serviceID,
			"name":   name,
			"type":   typ,
			"config": config,
		},
	})
}
