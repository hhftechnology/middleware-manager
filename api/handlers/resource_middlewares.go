package handlers

import (
	"database/sql"
	"errors"
	"log"
	"net/http"

	"github.com/hhftechnology/middleware-manager/internal/httpjson"
)

// AssignMiddleware assigns a middleware to a resource
func (h *ResourceHandler) AssignMiddleware(w http.ResponseWriter, r *http.Request) {
	resourceID, ok := validParam(w, r, "id", "The resource id")
	if !ok {
		return
	}

	var input struct {
		MiddlewareID string `json:"middleware_id" binding:"required"`
		Priority     int    `json:"priority"`
	}

	if err := httpjson.Decode(r, &input); err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}

	// Default priority is 200 if not specified
	if input.Priority <= 0 {
		input.Priority = 200
	}

	// Verify resource exists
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

	// Don't allow attaching middlewares to disabled resources
	if status == "disabled" {
		ResponseWithError(w, r, http.StatusBadRequest, "Cannot assign middleware to a disabled resource")
		return
	}

	// Verify middleware exists
	err = h.DB.QueryRow("SELECT 1 FROM middlewares WHERE id = ?", input.MiddlewareID).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		ResponseWithError(w, r, http.StatusNotFound, "Middleware not found")
		return
	} else if err != nil {
		log.Printf("Error checking middleware existence: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
		return
	}

	// Insert or update the resource middleware relationship using a transaction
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

	// First delete any existing relationship
	log.Printf("Removing existing middleware relationship: resource=%s, middleware=%s",
		resourceID, input.MiddlewareID)
	_, err = tx.Exec(
		"DELETE FROM resource_middlewares WHERE resource_id = ? AND middleware_id = ?",
		resourceID, input.MiddlewareID,
	)
	if err != nil {
		log.Printf("Error removing existing relationship: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
		return
	}

	// Then insert the new relationship
	log.Printf("Creating new middleware relationship: resource=%s, middleware=%s, priority=%d",
		resourceID, input.MiddlewareID, input.Priority)
	result, err := tx.Exec(
		"INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES (?, ?, ?)",
		resourceID, input.MiddlewareID, input.Priority,
	)
	if err != nil {
		log.Printf("Error assigning middleware: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Failed to assign middleware")
		return
	}

	rowsAffected, err := result.RowsAffected()
	if err == nil {
		log.Printf("Insert affected %d rows", rowsAffected)
	}

	// Commit the transaction
	if err = tx.Commit(); err != nil {
		log.Printf("Error committing transaction: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
		return
	}

	log.Printf("Successfully assigned middleware %s to resource %s with priority %d",
		input.MiddlewareID, resourceID, input.Priority)
	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"resource_id":   resourceID,
		"middleware_id": input.MiddlewareID,
		"priority":      input.Priority,
	})
}

// AssignMultipleMiddlewares assigns multiple middlewares to a resource in one operation
func (h *ResourceHandler) AssignMultipleMiddlewares(w http.ResponseWriter, r *http.Request) {
	resourceID, ok := validParam(w, r, "id", "The resource id")
	if !ok {
		return
	}

	var input struct {
		Middlewares []struct {
			MiddlewareID string `json:"middleware_id" binding:"required"`
			Priority     int    `json:"priority"`
		} `json:"middlewares" binding:"required"`
	}

	if err := httpjson.Decode(r, &input); err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The request body is not valid.", err)
		return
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

	// Don't allow attaching middlewares to disabled resources
	if status == "disabled" {
		ResponseWithError(w, r, http.StatusBadRequest, "Cannot assign middlewares to a disabled resource")
		return
	}

	// Start a transaction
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

	// Process each middleware
	successful := make([]map[string]interface{}, 0)
	log.Printf("Assigning %d middlewares to resource %s", len(input.Middlewares), resourceID)

	for _, mw := range input.Middlewares {
		// Default priority is 200 if not specified
		if mw.Priority <= 0 {
			mw.Priority = 200
		}

		// Verify middleware exists
		var middlewareExists int
		err := h.DB.QueryRow("SELECT 1 FROM middlewares WHERE id = ?", mw.MiddlewareID).Scan(&middlewareExists)
		if errors.Is(err, sql.ErrNoRows) {
			// Skip this middleware but don't fail the entire request
			log.Printf("Middleware %s not found, skipping", mw.MiddlewareID)
			continue
		} else if err != nil {
			log.Printf("Error checking middleware existence: %v", err)
			ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
			return
		}

		// First delete any existing relationship
		log.Printf("Removing existing relationship: resource=%s, middleware=%s",
			resourceID, mw.MiddlewareID)
		_, err = tx.Exec(
			"DELETE FROM resource_middlewares WHERE resource_id = ? AND middleware_id = ?",
			resourceID, mw.MiddlewareID,
		)
		if err != nil {
			log.Printf("Error removing existing relationship: %v", err)
			ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
			return
		}

		// Then insert the new relationship
		log.Printf("Creating new relationship: resource=%s, middleware=%s, priority=%d",
			resourceID, mw.MiddlewareID, mw.Priority)
		result, err := tx.Exec(
			"INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES (?, ?, ?)",
			resourceID, mw.MiddlewareID, mw.Priority,
		)
		if err != nil {
			log.Printf("Error assigning middleware: %v", err)
			ResponseWithError(w, r, http.StatusInternalServerError, "Failed to assign middleware")
			return
		}

		rowsAffected, err := result.RowsAffected()
		if err == nil && rowsAffected > 0 {
			log.Printf("Successfully assigned middleware %s with priority %d",
				mw.MiddlewareID, mw.Priority)
			successful = append(successful, map[string]interface{}{
				"middleware_id": mw.MiddlewareID,
				"priority":      mw.Priority,
			})
		} else {
			log.Printf("Warning: Insertion query succeeded but affected %d rows", rowsAffected)
		}
	}

	// Commit the transaction
	if err = tx.Commit(); err != nil {
		log.Printf("Error committing transaction: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
		return
	}

	log.Printf("Successfully assigned %d middlewares to resource %s", len(successful), resourceID)
	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"resource_id": resourceID,
		"middlewares": successful,
	})
}

// RemoveMiddleware removes a middleware from a resource
func (h *ResourceHandler) RemoveMiddleware(w http.ResponseWriter, r *http.Request) {
	resourceID, ok := validParam(w, r, "id", "The resource id")
	if !ok {
		return
	}
	middlewareID, ok := validParam(w, r, "middlewareId", "The middleware id")
	if !ok {
		return
	}

	log.Printf("Removing middleware %s from resource %s", middlewareID, resourceID)

	// Delete the relationship using a transaction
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
		"DELETE FROM resource_middlewares WHERE resource_id = ? AND middleware_id = ?",
		resourceID, middlewareID,
	)

	if err != nil {
		log.Printf("Error removing middleware: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Failed to remove middleware")
		return
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		log.Printf("Error getting rows affected: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
		return
	}

	if rowsAffected == 0 {
		log.Printf("No relationship found between resource %s and middleware %s", resourceID, middlewareID)
		ResponseWithError(w, r, http.StatusNotFound, "Resource middleware relationship not found")
		return
	}

	log.Printf("Delete affected %d rows", rowsAffected)

	// Commit the transaction
	if err = tx.Commit(); err != nil {
		log.Printf("Error committing transaction: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
		return
	}

	log.Printf("Successfully removed middleware %s from resource %s", middlewareID, resourceID)
	httpjson.Write(w, http.StatusOK, map[string]interface{}{"message": "Middleware removed from resource successfully"})
}
