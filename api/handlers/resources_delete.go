package handlers

import (
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/hhftechnology/middleware-manager/internal/httpjson"
	"github.com/hhftechnology/middleware-manager/models"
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
		// IncludeDormant also deletes routers of a browser gateway Pangolin
		// still serves, which are disabled only while it is in maintenance.
		IncludeDormant bool `json:"include_dormant"`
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
	query := fmt.Sprintf("SELECT id, status, COALESCE(source_type, ''), COALESCE(pangolin_router_id, '') FROM resources WHERE id IN (%s)", placeholders)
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
	candidates := map[string][2]string{} // id -> source, router
	for rows.Next() {
		var rid, status, source, router string
		if err := rows.Scan(&rid, &status, &source, &router); err != nil {
			ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("scanning resource row: %w", err))
			return
		}
		if status == "disabled" {
			allowed[rid] = struct{}{}
			candidates[rid] = [2]string{source, router}
		}
	}
	// This decides which resources are allowed to be deleted, so a truncated
	// read must not be mistaken for "none of them qualify".
	if err := rows.Err(); err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("reading resource statuses: %w", err))
		return
	}
	_ = rows.Close()

	keptDormant := []string{}
	if !payload.IncludeDormant {
		live, err := liveGatewayRouters(tx)
		if err != nil {
			ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", err)
			return
		}
		for _, id := range payload.IDs {
			c, ok := candidates[id]
			if !ok {
				continue
			}
			if group, gateway := models.ClassifyRouter(c[0], c[1]); gateway && live.gateways[group.Key] && !live.routers[c[1]] {
				delete(allowed, id)
				keptDormant = append(keptDormant, id)
			}
		}
		if len(allowed) == 0 && len(keptDormant) > 0 {
			ResponseWithError(w, r, http.StatusConflict, "These are routers of browser gateways Pangolin still serves, disabled only while "+
				"the gateway is in maintenance mode; they come back with their middlewares. Delete one on its own page, "+
				"or send include_dormant to delete them anyway.")
			return
		}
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
		"deleted":      rowsAffected,
		"ids":          disabledIDs,
		"kept_dormant": keptDormant,
	})
}

// liveGateways is what Pangolin serves now of its browser gateways: the
// gateways with an active router, and the router ids active rows hold.
type liveGateways struct {
	gateways map[string]bool
	routers  map[string]bool
}

// liveGatewayRouters reads which browser gateways are served now. A disabled
// router of one of them, whose router id no active row holds, is dormant: the
// gateway is in maintenance and Pangolin brings the router back. A disabled
// copy of a router an active row serves is not.
func liveGatewayRouters(tx *sql.Tx) (liveGateways, error) {
	live := liveGateways{gateways: map[string]bool{}, routers: map[string]bool{}}
	rows, err := tx.Query(`SELECT COALESCE(source_type, ''), COALESCE(pangolin_router_id, '') FROM resources WHERE status = 'active'`)
	if err != nil {
		return live, fmt.Errorf("listing active routers: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var source, router string
		if err := rows.Scan(&source, &router); err != nil {
			return live, fmt.Errorf("reading an active router: %w", err)
		}
		live.routers[router] = true
		if group, ok := models.ClassifyRouter(source, router); ok {
			live.gateways[group.Key] = true
		}
	}
	if err := rows.Err(); err != nil {
		return live, fmt.Errorf("reading the active routers: %w", err)
	}
	return live, nil
}
