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
)

// MiddlewareHandler handles middleware-related requests
type MiddlewareHandler struct {
	DB *sql.DB
}

// NewMiddlewareHandler creates a new middleware handler
func NewMiddlewareHandler(db *sql.DB) *MiddlewareHandler {
	return &MiddlewareHandler{DB: db}
}

// GetMiddlewares returns all middleware configurations
// Supports pagination via ?page=N&page_size=M query parameters
func (h *MiddlewareHandler) GetMiddlewares(w http.ResponseWriter, r *http.Request) {
	usePagination := IsPaginationRequested(r)
	params, ok := GetPaginationParams(w, r)
	if !ok {
		return
	}

	var total int
	if usePagination {
		err := h.DB.QueryRow("SELECT COUNT(*) FROM middlewares").Scan(&total)
		if err != nil {
			log.Printf("Error counting middlewares: %v", err)
			ResponseWithError(w, r, http.StatusInternalServerError, "Failed to count middlewares")
			return
		}
	}

	query := "SELECT id, name, type, config FROM middlewares ORDER BY name"
	var rows *sql.Rows
	var err error

	if usePagination {
		query += " LIMIT ? OFFSET ?"
		rows, err = h.DB.Query(query, params.PageSize, params.Offset)
	} else {
		rows, err = h.DB.Query(query)
	}

	if err != nil {
		log.Printf("Error fetching middlewares: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Failed to fetch middlewares")
		return
	}
	defer rows.Close()

	middlewares := []map[string]interface{}{}
	for rows.Next() {
		var id, name, typ, configStr string
		if err := rows.Scan(&id, &name, &typ, &configStr); err != nil {
			log.Printf("Error scanning middleware row: %v", err)
			continue
		}

		var config map[string]interface{}
		if err := json.Unmarshal([]byte(configStr), &config); err != nil {
			log.Printf("Error parsing middleware config: %v", err)
			config = map[string]interface{}{}
		}

		middlewares = append(middlewares, map[string]interface{}{
			"id":     id,
			"name":   name,
			"type":   typ,
			"config": config,
		})
	}

	if err := rows.Err(); err != nil {
		log.Printf("Error iterating middleware rows: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error while fetching middlewares")
		return
	}

	if usePagination {
		httpjson.Write(w, http.StatusOK, NewPaginatedResponse(middlewares, total, params))
	} else {
		httpjson.Write(w, http.StatusOK, middlewares)
	}
}

// CreateMiddleware creates a new middleware configuration
func (h *MiddlewareHandler) CreateMiddleware(w http.ResponseWriter, r *http.Request) {
	var middleware struct {
		Name   string                 `json:"name" binding:"required"`
		Type   string                 `json:"type" binding:"required"`
		Config map[string]interface{} `json:"config" binding:"required"`
	}

	if err := httpjson.Decode(r, &middleware); err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}

	// Validate middleware type
	if !isValidMiddlewareType(middleware.Type) {
		ResponseWithError(w, r, http.StatusBadRequest, fmt.Sprintf("Invalid middleware type: %s", middleware.Type))
		return
	}

	// Generate a unique ID
	id, err := generateID()
	if err != nil {
		log.Printf("Error generating ID: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Failed to generate ID")
		return
	}

	// Convert config to JSON string
	configJSON, err := json.Marshal(middleware.Config)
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

	log.Printf("Attempting to insert middleware with ID=%s, name=%s, type=%s",
		id, middleware.Name, middleware.Type)

	result, err := tx.Exec(
		"INSERT INTO middlewares (id, name, type, config) VALUES (?, ?, ?, ?)",
		id, middleware.Name, middleware.Type, string(configJSON),
	)

	if err != nil {
		log.Printf("Error inserting middleware: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Failed to save middleware")
		return
	}

	rowsAffected, err := result.RowsAffected()
	if err == nil {
		log.Printf("Insert affected %d rows", rowsAffected)
	}

	// Remove from deleted_templates if it was previously deleted (user is re-creating it)
	_, _ = tx.Exec("DELETE FROM deleted_templates WHERE id = ? AND type = 'middleware'", id)

	// Commit the transaction
	if err = tx.Commit(); err != nil {
		log.Printf("Error committing transaction: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
		return
	}

	log.Printf("Successfully created middleware %s (%s)", middleware.Name, id)
	httpjson.Write(w, http.StatusCreated, map[string]interface{}{
		"id":     id,
		"name":   middleware.Name,
		"type":   middleware.Type,
		"config": middleware.Config,
	})
}

// GetMiddleware returns a specific middleware configuration
func (h *MiddlewareHandler) GetMiddleware(w http.ResponseWriter, r *http.Request) {
	id, ok := validParam(w, r, "id", "The middleware id")
	if !ok {
		return
	}

	var name, typ, configStr string
	err := h.DB.QueryRow("SELECT name, type, config FROM middlewares WHERE id = ?", id).Scan(&name, &typ, &configStr)
	if errors.Is(err, sql.ErrNoRows) {
		ResponseWithError(w, r, http.StatusNotFound, "Middleware not found")
		return
	} else if err != nil {
		log.Printf("Error fetching middleware: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Failed to fetch middleware")
		return
	}

	var config map[string]interface{}
	if err := json.Unmarshal([]byte(configStr), &config); err != nil {
		log.Printf("Error parsing middleware config: %v", err)
		config = map[string]interface{}{}
	}

	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"id":     id,
		"name":   name,
		"type":   typ,
		"config": config,
	})
}

// UpdateMiddleware updates a middleware configuration
func (h *MiddlewareHandler) UpdateMiddleware(w http.ResponseWriter, r *http.Request) {
	id, ok := validParam(w, r, "id", "The middleware id")
	if !ok {
		return
	}

	var middleware struct {
		Name   string                 `json:"name" binding:"required"`
		Type   string                 `json:"type" binding:"required"`
		Config map[string]interface{} `json:"config" binding:"required"`
	}

	if err := httpjson.Decode(r, &middleware); err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}

	// Validate middleware type
	if !isValidMiddlewareType(middleware.Type) {
		ResponseWithError(w, r, http.StatusBadRequest, fmt.Sprintf("Invalid middleware type: %s", middleware.Type))
		return
	}

	// Check if middleware exists
	var exists int
	err := h.DB.QueryRow("SELECT 1 FROM middlewares WHERE id = ?", id).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		ResponseWithError(w, r, http.StatusNotFound, "Middleware not found")
		return
	} else if err != nil {
		log.Printf("Error checking middleware existence: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
		return
	}

	// Convert config to JSON string
	configJSON, err := json.Marshal(middleware.Config)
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

	log.Printf("Attempting to update middleware %s with name=%s, type=%s",
		id, middleware.Name, middleware.Type)

	_, err = tx.Exec(
		"UPDATE middlewares SET name = ?, type = ?, config = ?, updated_at = ? WHERE id = ?",
		middleware.Name, middleware.Type, string(configJSON), time.Now(), id,
	)

	if err != nil {
		log.Printf("Error updating middleware: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Failed to update middleware")
		return
	}

	// Commit the transaction
	if err = tx.Commit(); err != nil {
		log.Printf("Error committing transaction: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
		return
	}

	// Return the updated middleware
	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"id":     id,
		"name":   middleware.Name,
		"type":   middleware.Type,
		"config": middleware.Config,
	})
}

// DeleteMiddleware deletes a middleware configuration
func (h *MiddlewareHandler) DeleteMiddleware(w http.ResponseWriter, r *http.Request) {
	id, ok := validParam(w, r, "id", "The middleware id")
	if !ok {
		return
	}

	// Check for dependencies first
	var count int
	err := h.DB.QueryRow("SELECT COUNT(*) FROM resource_middlewares WHERE middleware_id = ?", id).Scan(&count)
	if err != nil {
		log.Printf("Error checking middleware dependencies: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
		return
	}

	if count > 0 {
		ResponseWithError(w, r, http.StatusConflict, fmt.Sprintf("Cannot delete middleware because it is used by %d resources", count))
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

	log.Printf("Attempting to delete middleware %s", id)

	result, err := tx.Exec("DELETE FROM middlewares WHERE id = ?", id)
	if err != nil {
		log.Printf("Error deleting middleware: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Failed to delete middleware")
		return
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		log.Printf("Error getting rows affected: %v", err)
		ResponseWithError(w, r, http.StatusInternalServerError, "Database error")
		return
	}

	if rowsAffected == 0 {
		ResponseWithError(w, r, http.StatusNotFound, "Middleware not found")
		return
	}

	// Track deletion to prevent template from being re-created on restart
	_, err = tx.Exec("INSERT OR REPLACE INTO deleted_templates (id, type) VALUES (?, 'middleware')", id)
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

	log.Printf("Successfully deleted middleware %s", id)
	httpjson.Write(w, http.StatusOK, map[string]interface{}{"message": "Middleware deleted successfully"})
}
