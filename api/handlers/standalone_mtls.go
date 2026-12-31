package handlers

import (
	"github.com/hhftechnology/middleware-manager/models"
	"github.com/hhftechnology/middleware-manager/services"
	"net/http"
)

func (h *ConfigHandler) checkStandaloneMTLS(w http.ResponseWriter, r *http.Request, id string, enable bool) bool {
	if h.Sources == nil {
		return true
	}
	ds, err := h.Sources.GetActiveDataSourceConfig()
	if err != nil {
		ResponseWithError(w, r, http.StatusServiceUnavailable, "Could not verify the active data source.")
		return false
	}
	if ds.Type != models.TraefikAPI {
		return true
	}
	var routerID, host string
	if id != "" {
		if err := h.DB.QueryRowContext(r.Context(), "SELECT COALESCE(pangolin_router_id,''), host FROM resources WHERE id=?", id).Scan(&routerID, &host); err != nil {
			ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Could not read the original router.", err)
			return false
		}
	}
	if err := services.CheckStandaloneMTLS(r.Context(), ds, id, routerID, host, enable); err != nil {
		ResponseWithError(w, r, http.StatusConflict, err.Error())
		return false
	}
	return true
}
