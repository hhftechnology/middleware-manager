package handlers

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/hhftechnology/middleware-manager/internal/httpjson"
	"github.com/hhftechnology/middleware-manager/models"
)

// CreateService creates a new service configuration
func (h *ServiceHandler) CreateService(w http.ResponseWriter, r *http.Request) {
	var service struct {
		Name   string                 `json:"name" binding:"required"`
		Type   string                 `json:"type" binding:"required"`
		Config map[string]interface{} `json:"config" binding:"required"`
	}

	if err := httpjson.Decode(r, &service); err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}

	// Validate service type
	if !models.IsValidServiceType(service.Type) {
		ResponseWithError(w, r, http.StatusBadRequest, fmt.Sprintf("Invalid service type: %s", service.Type))
		return
	}

	// Generate a unique ID
	id, err := generateID()
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to generate ID", fmt.Errorf("generating ID: %w", err))
		return
	}

	// Process the service configuration based on the type
	service.Config = models.ProcessServiceConfig(service.Type, service.Config)

	// Convert config to JSON string
	configJSON, err := json.Marshal(service.Config)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to encode config", fmt.Errorf("encoding config: %w", err))
		return
	}

	// Insert into database using a transaction
	tx, err := h.DB.Begin()
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("beginning transaction: %w", err))
		return
	}

	// Every way out of the handler that does not commit rolls back, which is
	// what releases the connection and the write lock the transaction holds.
	// After a commit the rollback does nothing.
	defer func() { _ = tx.Rollback() }()

	_, err = tx.Exec(
		"INSERT INTO services (id, name, type, config, status, source_type) VALUES (?, ?, ?, ?, 'active', 'manual')",
		id, service.Name, service.Type, string(configJSON),
	)

	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to save service", fmt.Errorf("inserting service: %w", err))
		return
	}

	// Remove from deleted_templates if it was previously deleted (user is re-creating it)
	_, _ = tx.Exec("DELETE FROM deleted_templates WHERE id = ? AND type = 'service'", id)

	// Commit the transaction
	if err = tx.Commit(); err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("committing transaction: %w", err))
		return
	}

	slog.Info("service created", "name", service.Name, "id", id)
	httpjson.Write(w, http.StatusCreated, map[string]interface{}{
		"id":     id,
		"name":   service.Name,
		"type":   service.Type,
		"config": service.Config,
	})
}

// UpdateService updates a service configuration
func (h *ServiceHandler) UpdateService(w http.ResponseWriter, r *http.Request) {
	id, ok := validParam(w, r, "id", "The service id")
	if !ok {
		return
	}

	var service struct {
		Name   string                 `json:"name" binding:"required"`
		Type   string                 `json:"type" binding:"required"`
		Config map[string]interface{} `json:"config" binding:"required"`
	}

	if err := httpjson.Decode(r, &service); err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}

	// Validate service type
	if !models.IsValidServiceType(service.Type) {
		ResponseWithError(w, r, http.StatusBadRequest, fmt.Sprintf("Invalid service type: %s", service.Type))
		return
	}

	rec, err := h.findServiceByID(id)
	if errors.Is(err, sql.ErrNoRows) {
		ResponseWithError(w, r, http.StatusNotFound, "Service not found")
		return
	} else if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("checking service existence: %w", err))
		return
	}

	// Process the service configuration based on the type
	service.Config = models.ProcessServiceConfig(service.Type, service.Config)

	// Convert config to JSON string
	configJSON, err := json.Marshal(service.Config)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to encode config", fmt.Errorf("encoding config: %w", err))
		return
	}

	// Update in database using a transaction
	tx, err := h.DB.Begin()
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("beginning transaction: %w", err))
		return
	}

	// Every way out of the handler that does not commit rolls back, which is
	// what releases the connection and the write lock the transaction holds.
	// After a commit the rollback does nothing.
	defer func() { _ = tx.Rollback() }()

	_, err = tx.Exec(
		"UPDATE services SET name = ?, type = ?, config = ?, updated_at = ? WHERE id = ?",
		service.Name, service.Type, string(configJSON), time.Now(), rec.ID,
	)

	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to update service", fmt.Errorf("updating service: %w", err))
		return
	}

	// Commit the transaction
	if err = tx.Commit(); err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("committing transaction: %w", err))
		return
	}

	// Return the updated service
	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"id":     rec.ID,
		"name":   service.Name,
		"type":   service.Type,
		"config": service.Config,
	})
}

// DeleteService deletes a service configuration
func (h *ServiceHandler) DeleteService(w http.ResponseWriter, r *http.Request) {
	id, ok := validParam(w, r, "id", "The service id")
	if !ok {
		return
	}

	rec, err := h.findServiceByID(id)
	if errors.Is(err, sql.ErrNoRows) {
		ResponseWithError(w, r, http.StatusNotFound, "Service not found")
		return
	} else if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("fetching service for delete: %w", err))
		return
	}

	// Check for dependencies first - resources using this service
	var count int
	err = h.DB.QueryRow("SELECT COUNT(*) FROM resource_services WHERE service_id = ?", rec.ID).Scan(&count)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("checking service dependencies: %w", err))
		return
	}

	if count > 0 {
		ResponseWithError(w, r, http.StatusConflict, fmt.Sprintf("Cannot delete service because it is used by %d resources", count))
		return
	}

	// Delete from database using a transaction
	tx, err := h.DB.Begin()
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("beginning transaction: %w", err))
		return
	}

	// Every way out of the handler that does not commit rolls back, which is
	// what releases the connection and the write lock the transaction holds.
	// After a commit the rollback does nothing.
	defer func() { _ = tx.Rollback() }()

	result, err := tx.Exec("DELETE FROM services WHERE id = ?", rec.ID)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to delete service", fmt.Errorf("deleting service: %w", err))
		return
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("getting rows affected: %w", err))
		return
	}

	if rowsAffected == 0 {
		ResponseWithError(w, r, http.StatusNotFound, "Service not found")
		return
	}

	// Track deletion to prevent template from being re-created on restart
	_, err = tx.Exec("INSERT OR REPLACE INTO deleted_templates (id, type) VALUES (?, 'service')", rec.ID)
	if err != nil {
		slog.Warn("a deleted template could not be recorded, so it comes back the next time templates load; delete it again", "error", err)
		// Continue anyway - this is not critical
	}

	// Commit the transaction
	if err = tx.Commit(); err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("committing transaction: %w", err))
		return
	}

	slog.Info("service deleted", "id", rec.ID)
	httpjson.Write(w, http.StatusOK, map[string]interface{}{"message": "Service deleted successfully"})
}
