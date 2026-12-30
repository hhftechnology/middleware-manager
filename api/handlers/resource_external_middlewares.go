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

// AssignExternalMiddleware assigns a Traefik-native middleware to a resource by name
func (h *ResourceHandler) AssignExternalMiddleware(w http.ResponseWriter, r *http.Request) {
	resourceID, ok := validParam(w, r, "id", "The resource id")
	if !ok {
		return
	}

	var input struct {
		MiddlewareName string `json:"middleware_name" binding:"required"`
		Priority       int    `json:"priority"`
		Provider       string `json:"provider"`
	}

	if err := httpjson.Decode(r, &input); err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}

	// Validate middleware name is not empty after trimming
	input.MiddlewareName = strings.TrimSpace(input.MiddlewareName)
	if input.MiddlewareName == "" {
		ResponseWithError(w, r, http.StatusBadRequest, "Middleware name is required")
		return
	}
	if !removableName(input.MiddlewareName) {
		ResponseWithError(w, r, http.StatusBadRequest, fmt.Sprintf("Middleware name may be at most %d characters of letters, digits, '.', '_', '-' and '@'.", maxParamLength))
		return
	}

	// Default priority
	if input.Priority <= 0 {
		input.Priority = 100
	}

	// Verify resource exists and is active
	var exists int
	var status, entrypoints string
	err := h.DB.QueryRow("SELECT 1, status, COALESCE(entrypoints, '') FROM resources WHERE id = ?", resourceID).Scan(&exists, &status, &entrypoints)
	if errors.Is(err, sql.ErrNoRows) {
		ResponseWithError(w, r, http.StatusNotFound, "Resource not found")
		return
	} else if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("checking resource existence: %w", err))
		return
	}

	if status == "disabled" {
		ResponseWithError(w, r, http.StatusBadRequest, "Cannot assign middleware to a disabled resource")
		return
	}

	if entrypoint, added := h.entrypointAdds(entrypoints, input.MiddlewareName); added {
		ResponseWithError(w, r, http.StatusConflict, entrypointRepeatMessage(input.MiddlewareName, entrypoint))
		return
	}

	// Insert or update using a transaction
	tx, err := h.DB.BeginTx(r.Context(), nil)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("beginning transaction: %w", err))
		return
	}

	// Every way out of the handler that does not commit rolls back, which is
	// what releases the connection and the write lock the transaction holds.
	// After a commit the rollback does nothing.
	defer func() { _ = tx.Rollback() }()

	// Delete any existing relationship first
	_, err = tx.Exec(
		"DELETE FROM resource_external_middlewares WHERE resource_id = ? AND middleware_name = ?",
		resourceID, input.MiddlewareName,
	)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("removing existing external middleware: %w", err))
		return
	}

	// Insert new relationship
	_, err = tx.Exec(
		"INSERT INTO resource_external_middlewares (resource_id, middleware_name, priority, provider) VALUES (?, ?, ?, ?)",
		resourceID, input.MiddlewareName, input.Priority, input.Provider,
	)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to assign external middleware", fmt.Errorf("assigning external middleware: %w", err))
		return
	}

	if err = tx.Commit(); err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("committing transaction: %w", err))
		return
	}

	slog.Info("external middleware assigned", "middleware", input.MiddlewareName, "resource_id", resourceID, "priority", input.Priority)
	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"resource_id":     resourceID,
		"middleware_name": input.MiddlewareName,
		"priority":        input.Priority,
		"provider":        input.Provider,
	})
}

// RemoveExternalMiddleware removes a Traefik-native middleware from a resource
func (h *ResourceHandler) RemoveExternalMiddleware(w http.ResponseWriter, r *http.Request) {
	resourceID, ok := validParam(w, r, "id", "The resource id")
	if !ok {
		return
	}
	middlewareName, ok := validParam(w, r, "name", "The middleware name")
	if !ok {
		return
	}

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
		"DELETE FROM resource_external_middlewares WHERE resource_id = ? AND middleware_name = ?",
		resourceID, middlewareName,
	)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to remove external middleware", fmt.Errorf("removing external middleware: %w", err))
		return
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("getting rows affected: %w", err))
		return
	}

	if rowsAffected == 0 {
		ResponseWithError(w, r, http.StatusNotFound, "External middleware assignment not found")
		return
	}

	if err = tx.Commit(); err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("committing transaction: %w", err))
		return
	}

	slog.Info("external middleware removed", "middleware", middlewareName, "resource_id", resourceID)
	httpjson.Write(w, http.StatusOK, map[string]interface{}{"message": "External middleware removed from resource successfully"})
}

// GetExternalMiddlewares returns all external middlewares assigned to a resource
func (h *ResourceHandler) GetExternalMiddlewares(w http.ResponseWriter, r *http.Request) {
	resourceID, ok := validParam(w, r, "id", "The resource id")
	if !ok {
		return
	}

	rows, err := h.DB.Query(
		"SELECT middleware_name, priority, provider, created_at FROM resource_external_middlewares WHERE resource_id = ? ORDER BY priority DESC",
		resourceID,
	)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to fetch external middlewares", fmt.Errorf("fetching external middlewares: %w", err))
		return
	}
	defer rows.Close()

	var externalMiddlewares []map[string]interface{}
	for rows.Next() {
		var name, provider string
		var priority int
		var createdAt string
		if err := rows.Scan(&name, &priority, &provider, &createdAt); err != nil {
			slog.Warn("an external middleware row could not be read, so it is left out; check the database file", "error", err)
			continue
		}
		externalMiddlewares = append(externalMiddlewares, map[string]interface{}{
			"resource_id":     resourceID,
			"middleware_name": name,
			"priority":        priority,
			"provider":        provider,
			"created_at":      createdAt,
		})
	}
	if err := rows.Err(); err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to fetch external middlewares", fmt.Errorf("reading external middlewares: %w", err))
		return
	}

	if externalMiddlewares == nil {
		externalMiddlewares = []map[string]interface{}{}
	}

	httpjson.Write(w, http.StatusOK, externalMiddlewares)
}
