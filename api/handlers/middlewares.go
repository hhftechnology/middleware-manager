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
			ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to count middlewares", fmt.Errorf("counting middlewares: %w", err))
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
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to fetch middlewares", fmt.Errorf("fetching middlewares: %w", err))
		return
	}
	defer rows.Close()

	middlewares := []map[string]interface{}{}
	for rows.Next() {
		var id, name, typ, configStr string
		if err := rows.Scan(&id, &name, &typ, &configStr); err != nil {
			slog.Warn("a middleware row could not be read, so it is left out of the list; check the database file", "error", err)
			continue
		}

		var config map[string]interface{}
		if err := json.Unmarshal([]byte(configStr), &config); err != nil {
			slog.Warn("a middleware's settings could not be read, so they are shown empty; save the middleware again in the middlewares screen", "id", id, "error", err)
			config = map[string]interface{}{}
		}

		middlewares = append(middlewares, map[string]interface{}{
			"id":     id,
			"name":   name,
			"type":   typ,
			"config": hideSecrets(config),
		})
	}

	if err := rows.Err(); err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error while fetching middlewares", fmt.Errorf("iterating middleware rows: %w", err))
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

	// A new middleware has nothing saved to keep.
	if err := keepSecrets(middleware.Config, nil); err != nil {
		ResponseWithError(w, r, http.StatusBadRequest, err.Error())
		return
	}

	// Generate a unique ID
	id := generateID()

	// Convert config to JSON string
	configJSON := mustJSON(middleware.Config)

	// Insert into database using a transaction
	tx, err := h.DB.BeginTx(r.Context(), nil)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("beginning transaction: %w", err))
		return
	}

	// Every way out of the handler that does not commit rolls back, which is
	// what releases the connection and the write lock the transaction holds.
	// After a commit the rollback does nothing.
	defer func() { _ = tx.Rollback() }()

	_, err = tx.Exec(
		"INSERT INTO middlewares (id, name, type, config) VALUES (?, ?, ?, ?)",
		id, middleware.Name, middleware.Type, configJSON,
	)

	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to save middleware", fmt.Errorf("inserting middleware: %w", err))
		return
	}

	// Remove from deleted_templates if it was previously deleted (user is re-creating it)
	if _, err := tx.Exec("DELETE FROM deleted_templates WHERE id = ? AND type = 'middleware'", id); err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to save middleware", fmt.Errorf("clearing the deleted-template mark: %w", err))
		return
	}

	// Commit the transaction
	if err = tx.Commit(); err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("committing transaction: %w", err))
		return
	}

	slog.Info("middleware created", "name", middleware.Name, "id", id)
	httpjson.Write(w, http.StatusCreated, map[string]interface{}{
		"id":     id,
		"name":   middleware.Name,
		"type":   middleware.Type,
		"config": hideSecrets(middleware.Config),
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
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to fetch middleware", fmt.Errorf("fetching middleware: %w", err))
		return
	}

	var config map[string]interface{}
	if err := json.Unmarshal([]byte(configStr), &config); err != nil {
		slog.Warn("a middleware's settings could not be read, so they are shown empty; save the middleware again in the middlewares screen", "id", id, "error", err)
		config = map[string]interface{}{}
	}

	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"id":     id,
		"name":   name,
		"type":   typ,
		"config": hideSecrets(config),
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

	// Check the middleware exists, and read what it has saved so that
	// secrets sent back as SecretKept keep their saved values.
	var savedStr string
	err := h.DB.QueryRow("SELECT config FROM middlewares WHERE id = ?", id).Scan(&savedStr)
	if errors.Is(err, sql.ErrNoRows) {
		ResponseWithError(w, r, http.StatusNotFound, "Middleware not found")
		return
	} else if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("checking middleware existence: %w", err))
		return
	}
	var saved map[string]interface{}
	_ = json.Unmarshal([]byte(savedStr), &saved)
	if err := keepSecrets(middleware.Config, saved); err != nil {
		ResponseWithError(w, r, http.StatusBadRequest, err.Error())
		return
	}

	// Convert config to JSON string
	configJSON := mustJSON(middleware.Config)

	// Update in database using a transaction
	tx, err := h.DB.BeginTx(r.Context(), nil)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("beginning transaction: %w", err))
		return
	}

	// Every way out of the handler that does not commit rolls back, which is
	// what releases the connection and the write lock the transaction holds.
	// After a commit the rollback does nothing.
	defer func() { _ = tx.Rollback() }()

	_, err = tx.Exec(
		"UPDATE middlewares SET name = ?, type = ?, config = ?, updated_at = ? WHERE id = ?",
		middleware.Name, middleware.Type, configJSON, time.Now(), id,
	)

	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to update middleware", fmt.Errorf("updating middleware: %w", err))
		return
	}

	// Commit the transaction
	if err = tx.Commit(); err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("committing transaction: %w", err))
		return
	}

	// Return the updated middleware
	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"id":     id,
		"name":   middleware.Name,
		"type":   middleware.Type,
		"config": hideSecrets(middleware.Config),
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
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("checking middleware dependencies: %w", err))
		return
	}

	if count > 0 {
		ResponseWithError(w, r, http.StatusConflict, fmt.Sprintf("Cannot delete middleware because it is used by %d resources", count))
		return
	}

	// Delete from database using a transaction
	tx, err := h.DB.BeginTx(r.Context(), nil)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("beginning transaction: %w", err))
		return
	}

	// Every way out of the handler that does not commit rolls back, which is
	// what releases the connection and the write lock the transaction holds.
	// After a commit the rollback does nothing.
	defer func() { _ = tx.Rollback() }()

	result, err := tx.Exec("DELETE FROM middlewares WHERE id = ?", id)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to delete middleware", fmt.Errorf("deleting middleware: %w", err))
		return
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("getting rows affected: %w", err))
		return
	}

	if rowsAffected == 0 {
		ResponseWithError(w, r, http.StatusNotFound, "Middleware not found")
		return
	}

	// Track deletion to prevent template from being re-created on restart
	_, err = tx.Exec("INSERT OR REPLACE INTO deleted_templates (id, type) VALUES (?, 'middleware')", id)
	if err != nil {
		slog.Warn("a deleted template could not be recorded, so it comes back the next time templates load; delete it again", "error", err)
		// Continue anyway - this is not critical
	}

	// Commit the transaction
	if err = tx.Commit(); err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("committing transaction: %w", err))
		return
	}

	slog.Info("middleware deleted", "id", id)
	httpjson.Write(w, http.StatusOK, map[string]interface{}{"message": "Middleware deleted successfully"})
}
