package handlers

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/hhftechnology/middleware-manager/internal/httpjson"
)

// DeleteResource deletes a resource from the database
func (h *ResourceHandler) DeleteResource(w http.ResponseWriter, r *http.Request) {
	id, ok := validParam(w, r, "id", "The resource id")
	if !ok {
		return
	}

	// Check if resource exists and its status
	var status string
	err := h.DB.QueryRow("SELECT status FROM resources WHERE id = ?", id).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		ResponseWithError(w, r, http.StatusNotFound, "Resource not found")
		return
	} else if err != nil {
		log.Printf("Error checking resource existence: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
		return
	}

	// Only allow deletion of disabled resources
	if status != "disabled" {
		ResponseWithError(w, r, http.StatusBadRequest, "Only disabled resources can be deleted")
		return
	}

	// Delete the resource using a transaction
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

	// First delete any middleware relationships
	log.Printf("Removing middleware relationships for resource %s", id)
	_, err = tx.Exec("DELETE FROM resource_middlewares WHERE resource_id = ?", id)
	if err != nil {
		log.Printf("Error removing resource middlewares: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Failed to delete resource")
		return
	}

	// Then delete the resource
	log.Printf("Deleting resource %s", id)
	result, err := tx.Exec("DELETE FROM resources WHERE id = ?", id)
	if err != nil {
		log.Printf("Error deleting resource: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Failed to delete resource")
		return
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		log.Printf("Error getting rows affected: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
		return
	}

	if rowsAffected == 0 {
		ResponseWithError(w, r, http.StatusNotFound, "Resource not found")
		return
	}

	log.Printf("Delete affected %d rows", rowsAffected)

	// Commit the transaction
	if err = tx.Commit(); err != nil {
		log.Printf("Error committing transaction: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
		return
	}

	log.Printf("Successfully deleted resource %s", id)
	httpjson.Write(w, http.StatusOK, map[string]interface{}{"message": "Resource deleted successfully"})
}

// DeleteDisabledResources deletes a list of disabled resources (bulk).
func (h *ResourceHandler) DeleteDisabledResources(w http.ResponseWriter, r *http.Request) {
	var payload struct {
		IDs []string `json:"ids" binding:"required"`
	}

	if err := httpjson.Decode(r, &payload); err != nil || len(payload.IDs) == 0 {
		ResponseWithError(w, r, http.StatusBadRequest, "IDs are required")
		return
	}

	// Use a transaction to remove relationships then resources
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

	placeholders := strings.Repeat("?,", len(payload.IDs))
	placeholders = strings.TrimSuffix(placeholders, ",")

	// Ensure all IDs are disabled before deleting
	query := fmt.Sprintf("SELECT id, status FROM resources WHERE id IN (%s)", placeholders)
	args := make([]interface{}, len(payload.IDs))
	for i, v := range payload.IDs {
		args[i] = v
	}

	rows, err := tx.Query(query, args...)
	if err != nil {
		log.Printf("Error checking resource statuses: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
		return
	}
	defer rows.Close()

	allowed := map[string]struct{}{}
	for rows.Next() {
		var rid, status string
		if err := rows.Scan(&rid, &status); err != nil {
			log.Printf("Error scanning resource row: %v", err)
			ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
			return
		}
		if status == "disabled" {
			allowed[rid] = struct{}{}
		}
	}
	// This decides which resources are allowed to be deleted, so a truncated
	// read must not be mistaken for "none of them qualify".
	if err := rows.Err(); err != nil {
		log.Printf("Error reading resource statuses: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
		return
	}

	// Filter IDs to disabled ones
	disabledIDs := make([]string, 0, len(allowed))
	for _, id := range payload.IDs {
		if _, ok := allowed[id]; ok {
			disabledIDs = append(disabledIDs, id)
		}
	}

	if len(disabledIDs) == 0 {
		ResponseWithError(w, r, http.StatusBadRequest, "No disabled resources to delete")
		return
	}

	// Build placeholders for disabled IDs
	dPlaceholders := strings.Repeat("?,", len(disabledIDs))
	dPlaceholders = strings.TrimSuffix(dPlaceholders, ",")
	dArgs := make([]interface{}, len(disabledIDs))
	for i, v := range disabledIDs {
		dArgs[i] = v
	}

	// Delete resource_middlewares first
	rmQuery := fmt.Sprintf("DELETE FROM resource_middlewares WHERE resource_id IN (%s)", dPlaceholders)
	if _, err = tx.Exec(rmQuery, dArgs...); err != nil {
		log.Printf("Error deleting resource_middlewares: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Failed to delete resources")
		return
	}

	// Delete resources
	resQuery := fmt.Sprintf("DELETE FROM resources WHERE id IN (%s) AND status = 'disabled'", dPlaceholders)
	result, err := tx.Exec(resQuery, dArgs...)
	if err != nil {
		log.Printf("Error deleting resources: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Failed to delete resources")
		return
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		log.Printf("Error getting rows affected: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
		return
	}

	if err = tx.Commit(); err != nil {
		log.Printf("Error committing transaction: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
		return
	}

	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"deleted": rowsAffected,
		"ids":     disabledIDs,
	})
}
