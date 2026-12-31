package handlers

import (
	"net/http"
	"time"

	"github.com/hhftechnology/middleware-manager/internal/httpjson"
	"github.com/hhftechnology/middleware-manager/models"
)

// UpdateGatewayMTLS previews or applies one policy to all gateway roles.
func (h *ConfigHandler) UpdateGatewayMTLS(w http.ResponseWriter, r *http.Request) {
	id, ok := gatewayID(w, r)
	if !ok {
		return
	}
	var input struct {
		Enabled  *bool  `json:"mtls_enabled"`
		Revision string `json:"revision"`
	}
	if err := httpjson.Decode(r, &input); err != nil || input.Enabled == nil {
		ResponseWithError(w, r, http.StatusBadRequest, "Provide mtls_enabled as true or false.")
		return
	}
	h.changeMTLS(w, r, "", id, *input.Enabled, input.Revision)
}

// Resolve membership and check global mTLS in the same transaction as the
// writes. A watcher pass or CA deletion cannot interleave with the change.
func (h *ConfigHandler) changeMTLS(w http.ResponseWriter, r *http.Request, id string, gateway int, on bool, revision string) {
	fail := func(err error) {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Could not update mutual TLS. No router was changed.", err)
	}
	tx, err := h.DB.BeginTx(r.Context(), nil)
	if err != nil {
		fail(err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	if id != "" {
		var source, router, status string
		if err := tx.QueryRow("SELECT COALESCE(source_type,''),COALESCE(pangolin_router_id,id),status FROM resources WHERE id=?", id).Scan(&source, &router, &status); err != nil {
			fail(err)
			return
		}
		if status != "active" {
			ResponseWithError(w, r, http.StatusConflict, "This router is no longer active.")
			return
		}
		if group, ok := models.ClassifyRouter(source, router); ok {
			gateway = group.PangolinResourceID
		}
	}
	if on {
		var enabled int
		if err := tx.QueryRow("SELECT enabled FROM mtls_config WHERE id = 1").Scan(&enabled); err != nil {
			fail(err)
			return
		}
		if enabled != 1 {
			ResponseWithError(w, r, http.StatusBadRequest, "Cannot enable mTLS on resource: global mTLS is not enabled")
			return
		}
	}

	change := gatewayChange{GatewayID: gateway, DryRun: id == "" && r.URL.Query().Get("dry_run") == "true",
		Changed: []gatewayRouter{}, Skipped: []gatewayRouter{}}
	if gateway == 0 {
		change.Changed = append(change.Changed, gatewayRouter{ResourceID: id})
	} else {
		routers, err := gatewayRouters(tx, gateway, true)
		if err != nil {
			fail(err)
			return
		}
		active := false
		for _, router := range routers {
			active = active || router.Status == "active"
			if router.mtls == on && (!on || !router.hardening) {
				router.Reason = "unchanged"
				change.Skipped = append(change.Skipped, router)
			} else {
				change.Changed = append(change.Changed, router)
			}
		}
		if !active {
			ResponseWithError(w, r, http.StatusNotFound, "No active router for this gateway.")
			return
		}
		change.Revision = revisionOf(change, on)
		if revision != "" && revision != change.Revision {
			ResponseWithError(w, r, http.StatusConflict, "The gateway changed. Review the current routers and try again.")
			return
		}
		if change.DryRun {
			httpjson.Write(w, http.StatusOK, change)
			return
		}
	}
	now := time.Now()
	for _, router := range change.Changed {
		if _, err := tx.Exec(`UPDATE resources SET mtls_enabled=?,
			tls_hardening_enabled=CASE WHEN ? THEN 0 ELSE tls_hardening_enabled END,updated_at=? WHERE id=?`,
			on, on, now, router.ResourceID); err != nil {
			fail(err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		fail(err)
		return
	}
	for _, router := range change.Changed {
		logResourceUpdate(w, r, router.ResourceID, "mtls")
	}
	if id == "" {
		httpjson.Write(w, http.StatusOK, change)
		return
	}
	answer := map[string]any{"id": id, "mtls_enabled": on}
	if on {
		answer["tls_hardening_enabled"] = false
		answer["message"] = "mTLS enabled. TLS hardening automatically disabled (mTLS includes TLS hardening)."
	}
	if gateway != 0 {
		answer["gateway_id"] = gateway
	}
	httpjson.Write(w, http.StatusOK, answer)
}
