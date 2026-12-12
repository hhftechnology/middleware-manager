package handlers

import (
	"database/sql"
	"errors"
	"log"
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

	// Default priority
	if input.Priority <= 0 {
		input.Priority = 100
	}

	// Verify resource exists and is active
	var exists int
	var status string
	err := h.DB.QueryRow("SELECT 1, status FROM resources WHERE id = ?", resourceID).Scan(&exists, &status)
	if errors.Is(err, sql.ErrNoRows) {
		ResponseWithError(w, r, http.StatusNotFound, "Resource not found")
		return
	} else if err != nil {
		log.Printf("Error checking resource existence: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
		return
	}

	if status == "disabled" {
		ResponseWithError(w, r, http.StatusBadRequest, "Cannot assign middleware to a disabled resource")
		return
	}

	// Insert or update using a transaction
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

	// Delete any existing relationship first
	_, err = tx.Exec(
		"DELETE FROM resource_external_middlewares WHERE resource_id = ? AND middleware_name = ?",
		resourceID, input.MiddlewareName,
	)
	if err != nil {
		log.Printf("Error removing existing external middleware: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
		return
	}

	// Insert new relationship
	_, err = tx.Exec(
		"INSERT INTO resource_external_middlewares (resource_id, middleware_name, priority, provider) VALUES (?, ?, ?, ?)",
		resourceID, input.MiddlewareName, input.Priority, input.Provider,
	)
	if err != nil {
		log.Printf("Error assigning external middleware: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Failed to assign external middleware")
		return
	}

	if err = tx.Commit(); err != nil {
		log.Printf("Error committing transaction: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
		return
	}

	log.Printf("Successfully assigned external middleware %s to resource %s with priority %d",
		input.MiddlewareName, resourceID, input.Priority)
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

	log.Printf("Removing external middleware %s from resource %s", middlewareName, resourceID)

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

	result, err := tx.Exec(
		"DELETE FROM resource_external_middlewares WHERE resource_id = ? AND middleware_name = ?",
		resourceID, middlewareName,
	)
	if err != nil {
		log.Printf("Error removing external middleware: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Failed to remove external middleware")
		return
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		log.Printf("Error getting rows affected: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
		return
	}

	if rowsAffected == 0 {
		ResponseWithError(w, r, http.StatusNotFound, "External middleware assignment not found")
		return
	}

	if err = tx.Commit(); err != nil {
		log.Printf("Error committing transaction: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
		return
	}

	log.Printf("Successfully removed external middleware %s from resource %s", middlewareName, resourceID)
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
		log.Printf("Error fetching external middlewares: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Failed to fetch external middlewares")
		return
	}
	defer rows.Close()

	var externalMiddlewares []map[string]interface{}
	for rows.Next() {
		var name, provider string
		var priority int
		var createdAt string
		if err := rows.Scan(&name, &priority, &provider, &createdAt); err != nil {
			log.Printf("Error scanning external middleware row: %v", err)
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
		log.Printf("Error reading external middlewares: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Failed to fetch external middlewares")
		return
	}

	if externalMiddlewares == nil {
		externalMiddlewares = []map[string]interface{}{}
	}

	httpjson.Write(w, http.StatusOK, externalMiddlewares)
}
