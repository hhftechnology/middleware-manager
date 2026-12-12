package handlers

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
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
		log.Printf("Error generating ID: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Failed to generate ID")
		return
	}

	// Process the service configuration based on the type
	service.Config = models.ProcessServiceConfig(service.Type, service.Config)

	// Convert config to JSON string
	configJSON, err := json.Marshal(service.Config)
	if err != nil {
		log.Printf("Error encoding config: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Failed to encode config")
		return
	}

	// Insert into database using a transaction
	tx, err := h.DB.Begin()
	if err != nil {
		log.Printf("Error beginning transaction: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
		return
	}

	// Every way out of the handler that does not commit rolls back, which is
	// what releases the connection and the write lock the transaction holds.
	// After a commit the rollback does nothing.
	defer func() { _ = tx.Rollback() }()

	log.Printf("Attempting to insert service with ID=%s, name=%s, type=%s",
		id, service.Name, service.Type)

	result, err := tx.Exec(
		"INSERT INTO services (id, name, type, config, status, source_type) VALUES (?, ?, ?, ?, 'active', 'manual')",
		id, service.Name, service.Type, string(configJSON),
	)

	if err != nil {
		log.Printf("Error inserting service: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Failed to save service")
		return
	}

	rowsAffected, err := result.RowsAffected()
	if err == nil {
		log.Printf("Insert affected %d rows", rowsAffected)
	}

	// Remove from deleted_templates if it was previously deleted (user is re-creating it)
	_, _ = tx.Exec("DELETE FROM deleted_templates WHERE id = ? AND type = 'service'", id)

	// Commit the transaction
	if err = tx.Commit(); err != nil {
		log.Printf("Error committing transaction: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
		return
	}

	log.Printf("Successfully created service %s (%s)", service.Name, id)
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
		log.Printf("Error checking service existence: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
		return
	}

	// Process the service configuration based on the type
	service.Config = models.ProcessServiceConfig(service.Type, service.Config)

	// Convert config to JSON string
	configJSON, err := json.Marshal(service.Config)
	if err != nil {
		log.Printf("Error encoding config: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Failed to encode config")
		return
	}

	// Update in database using a transaction
	tx, err := h.DB.Begin()
	if err != nil {
		log.Printf("Error beginning transaction: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
		return
	}

	// Every way out of the handler that does not commit rolls back, which is
	// what releases the connection and the write lock the transaction holds.
	// After a commit the rollback does nothing.
	defer func() { _ = tx.Rollback() }()

	log.Printf("Attempting to update service %s with name=%s, type=%s",
		id, service.Name, service.Type)

	_, err = tx.Exec(
		"UPDATE services SET name = ?, type = ?, config = ?, updated_at = ? WHERE id = ?",
		service.Name, service.Type, string(configJSON), time.Now(), rec.ID,
	)

	if err != nil {
		log.Printf("Error updating service: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Failed to update service")
		return
	}

	// Commit the transaction
	if err = tx.Commit(); err != nil {
		log.Printf("Error committing transaction: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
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
		log.Printf("Error fetching service for delete: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
		return
	}

	// Check for dependencies first - resources using this service
	var count int
	err = h.DB.QueryRow("SELECT COUNT(*) FROM resource_services WHERE service_id = ?", rec.ID).Scan(&count)
	if err != nil {
		log.Printf("Error checking service dependencies: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
		return
	}

	if count > 0 {
		ResponseWithError(w, r, http.StatusConflict, fmt.Sprintf("Cannot delete service because it is used by %d resources", count))
		return
	}

	// Delete from database using a transaction
	tx, err := h.DB.Begin()
	if err != nil {
		log.Printf("Error beginning transaction: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
		return
	}

	// Every way out of the handler that does not commit rolls back, which is
	// what releases the connection and the write lock the transaction holds.
	// After a commit the rollback does nothing.
	defer func() { _ = tx.Rollback() }()

	log.Printf("Attempting to delete service %s", rec.ID)

	result, err := tx.Exec("DELETE FROM services WHERE id = ?", rec.ID)
	if err != nil {
		log.Printf("Error deleting service: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Failed to delete service")
		return
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		log.Printf("Error getting rows affected: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
		return
	}

	if rowsAffected == 0 {
		ResponseWithError(w, r, http.StatusNotFound, "Service not found")
		return
	}

	// Track deletion to prevent template from being re-created on restart
	_, err = tx.Exec("INSERT OR REPLACE INTO deleted_templates (id, type) VALUES (?, 'service')", rec.ID)
	if err != nil {
		log.Printf("Warning: Failed to track deleted template: %v", err)
		// Continue anyway - this is not critical
	}

	log.Printf("Delete affected %d rows", rowsAffected)

	// Commit the transaction
	if err = tx.Commit(); err != nil {
		log.Printf("Error committing transaction: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
		return
	}

	log.Printf("Successfully deleted service %s", rec.ID)
	httpjson.Write(w, http.StatusOK, map[string]interface{}{"message": "Service deleted successfully"})
}
