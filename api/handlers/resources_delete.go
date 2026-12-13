package handlers

import (
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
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
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("checking resource existence: %w", err))
		return
	}

	// Only allow deletion of disabled resources
	if status != "disabled" {
		ResponseWithError(w, r, http.StatusBadRequest, "Only disabled resources can be deleted")
		return
	}

	// Delete the resource using a transaction
	tx, err := h.DB.BeginTx(r.Context(), nil)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("beginning transaction: %w", err))
		return
	}

	// Every way out of the handler that does not commit rolls back, which is
	// what releases the connection and the write lock the transaction holds.
	// After a commit the rollback does nothing.
	defer func() { _ = tx.Rollback() }()

	// First delete any middleware relationships
	_, err = tx.Exec("DELETE FROM resource_middlewares WHERE resource_id = ?", id)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to delete resource", fmt.Errorf("removing resource middlewares: %w", err))
		return
	}

	// Then delete the resource
	result, err := tx.Exec("DELETE FROM resources WHERE id = ?", id)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to delete resource", fmt.Errorf("deleting resource: %w", err))
		return
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("getting rows affected: %w", err))
		return
	}

	if rowsAffected == 0 {
		ResponseWithError(w, r, http.StatusNotFound, "Resource not found")
		return
	}

	// Commit the transaction
	if err = tx.Commit(); err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("committing transaction: %w", err))
		return
	}

	slog.Info("resource deleted", "id", id)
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
	tx, err := h.DB.BeginTx(r.Context(), nil)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("beginning transaction: %w", err))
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
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("checking resource statuses: %w", err))
		return
	}
	defer rows.Close()

	allowed := map[string]struct{}{}
	for rows.Next() {
		var rid, status string
		if err := rows.Scan(&rid, &status); err != nil {
			ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("scanning resource row: %w", err))
			return
		}
		if status == "disabled" {
			allowed[rid] = struct{}{}
		}
	}
	// This decides which resources are allowed to be deleted, so a truncated
	// read must not be mistaken for "none of them qualify".
	if err := rows.Err(); err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("reading resource statuses: %w", err))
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
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to delete resources", fmt.Errorf("deleting resource_middlewares: %w", err))
		return
	}

	// Delete resources
	resQuery := fmt.Sprintf("DELETE FROM resources WHERE id IN (%s) AND status = 'disabled'", dPlaceholders)
	result, err := tx.Exec(resQuery, dArgs...)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to delete resources", fmt.Errorf("deleting resources: %w", err))
		return
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("getting rows affected: %w", err))
		return
	}

	if err = tx.Commit(); err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("committing transaction: %w", err))
		return
	}

	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"deleted": rowsAffected,
		"ids":     disabledIDs,
	})
}
