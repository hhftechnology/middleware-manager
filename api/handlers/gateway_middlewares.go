package handlers

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/hhftechnology/middleware-manager/internal/httpjson"
	"github.com/hhftechnology/middleware-manager/models"
	"github.com/hhftechnology/middleware-manager/util"
)

// A Pangolin browser gateway is served as several routers (see
// models.ClassifyRouter), each stored as its own resource with its own
// middlewares. These two routes act on every active router of one gateway in
// a single transaction, so a person can protect the whole gateway at once.
// Per-router assignment through /api/resources/{id}/middlewares is unchanged.
//
// Both are explicit about scope: the answer lists every router changed and
// every router left alone with the reason, and ?dry_run=true answers the same
// without changing anything, so the interface can show the list before the
// change is made.

// gatewayRouter is one stored router of a browser gateway.
type gatewayRouter struct {
	ResourceID      string `json:"resource_id"`
	Router          string `json:"router"`
	Role            string `json:"role"`
	Status          string `json:"status,omitempty"`
	Host            string `json:"host,omitempty"`
	mtls, hardening bool
	entrypoints     string
	// Reason is set on a router that was left alone.
	Reason string `json:"reason,omitempty"`
}

// Reasons a gateway router is left alone.
const (
	gatewaySkipAlreadyAssigned = "already_assigned"
	gatewaySkipNotAssigned     = "not_assigned"
	// The router's entry point already adds the middleware.
	gatewaySkipEntrypoint = "entrypoint"
)

// gatewayChange is the answer of both routes.
type gatewayChange struct {
	GatewayID int `json:"gateway_id"`
	// MiddlewareID names a middleware made here; MiddlewareName one from
	// another provider ("crowdsec@file"). One of the two is set.
	MiddlewareID   string          `json:"middleware_id"`
	MiddlewareName string          `json:"middleware_name,omitempty"`
	Priority       int             `json:"priority,omitempty"`
	DryRun         bool            `json:"dry_run"`
	Changed        []gatewayRouter `json:"changed"`
	Skipped        []gatewayRouter `json:"skipped"`
	// Revision fingerprints this answer: the routers, what each would get and
	// why. Sent back with the change, it makes the change refused with 409
	// when the gateway no longer matches the preview the person saw.
	Revision string `json:"revision"`
}

// gatewayTarget is the middleware a gateway change is about: one made here
// (resource_middlewares) or one from another provider
// (resource_external_middlewares), named as Traefik resolves it.
type gatewayTarget struct {
	ID       string // a middleware made here
	External string // "name@provider"
}

func (t gatewayTarget) ref() string {
	if t.External != "" {
		return t.External
	}
	return util.TraefikObjectName(t.ID)
}

func (t gatewayTarget) has(tx *sql.Tx, resourceID string) (bool, error) {
	var n int
	var err error
	if t.External != "" {
		err = tx.QueryRow(`SELECT COUNT(*) FROM resource_external_middlewares WHERE resource_id = ? AND middleware_name = ?`, resourceID, t.External).Scan(&n)
	} else {
		err = tx.QueryRow(`SELECT COUNT(*) FROM resource_middlewares WHERE resource_id = ? AND middleware_id = ?`, resourceID, t.ID).Scan(&n)
	}
	return n > 0, err
}

func (t gatewayTarget) add(tx *sql.Tx, resourceID string, priority int) error {
	if t.External != "" {
		_, provider, _ := strings.Cut(t.External, "@")
		_, err := tx.Exec("INSERT INTO resource_external_middlewares (resource_id, middleware_name, priority, provider) VALUES (?, ?, ?, ?)",
			resourceID, t.External, priority, provider)
		return err
	}
	_, err := tx.Exec("INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES (?, ?, ?)", resourceID, t.ID, priority)
	return err
}

func (t gatewayTarget) remove(tx *sql.Tx, resourceID string) error {
	if t.External != "" {
		_, err := tx.Exec("DELETE FROM resource_external_middlewares WHERE resource_id = ? AND middleware_name = ?", resourceID, t.External)
		return err
	}
	_, err := tx.Exec("DELETE FROM resource_middlewares WHERE resource_id = ? AND middleware_id = ?", resourceID, t.ID)
	return err
}

// validExternalName reports whether name is one Traefik middleware from
// another provider, "name@provider", that the removal routes also take: no
// longer than a path parameter and only the characters one may hold.
func validExternalName(name string) bool {
	local, provider, found := strings.Cut(name, "@")
	return found && local != "" && provider != "" && !strings.Contains(provider, "@") && removableName(name)
}

// removableName reports whether a removal route, which takes the name as a
// path parameter (validParam), would accept it.
func removableName(name string) bool {
	return len(name) <= maxParamLength && isParamSafe(name) && name != "." && name != ".."
}

// revisionOf fingerprints a gateway change as previewed.
func revisionOf(answer gatewayChange, assign bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "v1|%d|%s|%s|%t|%d\n", answer.GatewayID, answer.MiddlewareID, answer.MiddlewareName, assign, answer.Priority)
	for _, list := range [][]gatewayRouter{answer.Changed, answer.Skipped} {
		for _, router := range list {
			fmt.Fprintf(&b, "%s|%s|%s|%s\n", router.ResourceID, router.Router, router.Role, router.Reason)
			if router.Status != "" {
				fmt.Fprintf(&b, "tls|%s|%q|%t|%t\n", router.Status, router.Host, router.mtls, router.hardening)
			}
		}
		b.WriteString("--\n")
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:16])
}

// gatewayID reads the {gatewayId} path parameter: Pangolin's resource id.
func gatewayID(w http.ResponseWriter, r *http.Request) (int, bool) {
	raw, ok := validParam(w, r, "gatewayId", "The gateway id")
	if !ok {
		return 0, false
	}
	id, err := strconv.Atoi(raw)
	if err != nil || id <= 0 || strconv.Itoa(id) != raw {
		ResponseWithError(w, r, http.StatusBadRequest, "The gateway id must be Pangolin's resource id, a positive number.")
		return 0, false
	}
	return id, true
}

// gatewayRouters returns active routers in a stable order. A gateway TLS
// change includes dormant members so they return with the same policy.
func gatewayRouters(q interface {
	Query(string, ...any) (*sql.Rows, error)
}, id int, includeDormant bool) ([]gatewayRouter, error) {
	rows, err := q.Query(`
		SELECT id, COALESCE(pangolin_router_id, id), source_type, COALESCE(entrypoints, ''),
		       status, host, COALESCE(mtls_enabled, 0), COALESCE(tls_hardening_enabled, 0)
		FROM resources
		WHERE (status = 'active' OR (? AND status = 'disabled')) AND source_type = ? AND COALESCE(pangolin_router_id, id) LIKE ?
		ORDER BY pangolin_router_id, id`,
		includeDormant, string(models.PangolinAPI), "bg-r"+strconv.Itoa(id)+`-%`)
	if err != nil {
		return nil, fmt.Errorf("listing the gateway's routers: %w", err)
	}
	defer rows.Close()
	var routers []gatewayRouter
	for rows.Next() {
		var source string
		var router gatewayRouter
		if err := rows.Scan(&router.ResourceID, &router.Router, &source, &router.entrypoints,
			&router.Status, &router.Host, &router.mtls, &router.hardening); err != nil {
			return nil, fmt.Errorf("reading a gateway router: %w", err)
		}
		group, ok := models.ClassifyRouter(source, router.Router)
		if !ok || group.PangolinResourceID != id {
			continue
		}
		router.Role = group.Role
		if !includeDormant {
			router.Status, router.Host = "", ""
		}
		routers = append(routers, router)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading the gateway's routers: %w", err)
	}
	return routers, nil
}

// AssignGatewayMiddleware adds a middleware to every active router of one
// browser gateway that does not have it yet. A router that already has it
// keeps its own priority; nothing is reordered or added twice.
func (h *ResourceHandler) AssignGatewayMiddleware(w http.ResponseWriter, r *http.Request) {
	id, ok := gatewayID(w, r)
	if !ok {
		return
	}
	var input struct {
		MiddlewareID string `json:"middleware_id"`
		Priority     int    `json:"priority"`
		Revision     string `json:"revision"`
	}
	if err := httpjson.Decode(r, &input); err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}
	if input.MiddlewareID == "" {
		ResponseWithError(w, r, http.StatusBadRequest, "middleware_id is required.")
		return
	}
	if input.Priority <= 0 {
		input.Priority = 200
	}
	h.changeGateway(w, r, id, gatewayTarget{ID: input.MiddlewareID}, input.Priority, true, input.Revision)
}

// RemoveGatewayMiddleware takes a middleware off every active router of one
// browser gateway that has it.
func (h *ResourceHandler) RemoveGatewayMiddleware(w http.ResponseWriter, r *http.Request) {
	id, ok := gatewayID(w, r)
	if !ok {
		return
	}
	middlewareID, ok := validParam(w, r, "middlewareId", "The middleware id")
	if !ok {
		return
	}
	h.changeGateway(w, r, id, gatewayTarget{ID: middlewareID}, 0, false, r.URL.Query().Get("revision"))
}

// AssignGatewayExternalMiddleware adds a middleware from another provider,
// such as crowdsec@file from Traefik's file provider, to every active router
// of one browser gateway, as AssignGatewayMiddleware does for one made here.
func (h *ResourceHandler) AssignGatewayExternalMiddleware(w http.ResponseWriter, r *http.Request) {
	id, ok := gatewayID(w, r)
	if !ok {
		return
	}
	var input struct {
		MiddlewareName string `json:"middleware_name"`
		Priority       int    `json:"priority"`
		Revision       string `json:"revision"`
	}
	if err := httpjson.Decode(r, &input); err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}
	input.MiddlewareName = strings.TrimSpace(input.MiddlewareName)
	if !validExternalName(input.MiddlewareName) {
		ResponseWithError(w, r, http.StatusBadRequest, "middleware_name must name one Traefik middleware with its provider, such as crowdsec@file.")
		return
	}
	if input.Priority <= 0 {
		input.Priority = 200
	}
	h.changeGateway(w, r, id, gatewayTarget{External: input.MiddlewareName}, input.Priority, true, input.Revision)
}

// RemoveGatewayExternalMiddleware takes a middleware from another provider
// off every active router of one browser gateway that has it.
func (h *ResourceHandler) RemoveGatewayExternalMiddleware(w http.ResponseWriter, r *http.Request) {
	id, ok := gatewayID(w, r)
	if !ok {
		return
	}
	name, ok := validParam(w, r, "name", "The middleware name")
	if !ok {
		return
	}
	if !validExternalName(name) {
		ResponseWithError(w, r, http.StatusBadRequest, "The middleware name must name one Traefik middleware with its provider, such as crowdsec@file.")
		return
	}
	h.changeGateway(w, r, id, gatewayTarget{External: name}, 0, false, r.URL.Query().Get("revision"))
}

// changeGateway applies or previews one gateway change. revision, when sent,
// is the revision of the preview the person saw; if the gateway no longer
// gives that same answer, nothing is changed and the answer is 409.
func (h *ResourceHandler) changeGateway(w http.ResponseWriter, r *http.Request, id int, target gatewayTarget, priority int, assign bool, revision string) {
	dryRun := r.URL.Query().Get("dry_run") == "true"

	if target.External == "" {
		var exists int
		err := h.DB.QueryRow("SELECT 1 FROM middlewares WHERE id = ?", target.ID).Scan(&exists)
		if errors.Is(err, sql.ErrNoRows) {
			ResponseWithError(w, r, http.StatusNotFound, "Middleware not found")
			return
		} else if err != nil {
			ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("checking middleware existence: %w", err))
			return
		}
	}

	tx, err := h.DB.BeginTx(r.Context(), nil)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("beginning transaction: %w", err))
		return
	}
	defer func() { _ = tx.Rollback() }()

	routers, err := gatewayRouters(tx, id, false)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", err)
		return
	}
	if len(routers) == 0 {
		ResponseWithError(w, r, http.StatusNotFound, fmt.Sprintf("No active router of browser gateway %d.", id))
		return
	}

	answer := gatewayChange{GatewayID: id, MiddlewareID: target.ID, MiddlewareName: target.External, Priority: priority, DryRun: dryRun,
		Changed: []gatewayRouter{}, Skipped: []gatewayRouter{}}
	for _, router := range routers {
		has, err := target.has(tx, router.ResourceID)
		if err != nil {
			ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", fmt.Errorf("reading an assignment: %w", err))
			return
		}
		_, onEntrypoint := h.entrypointAdds(router.entrypoints, target.ref())
		// A router with its own copy is already assigned, whatever its entry
		// point adds: the panel counts only a router's own assignments.
		switch {
		case assign && has:
			router.Reason = gatewaySkipAlreadyAssigned
		case assign && onEntrypoint:
			router.Reason = gatewaySkipEntrypoint
		case !assign && !has:
			router.Reason = gatewaySkipNotAssigned
		}
		if router.Reason != "" {
			answer.Skipped = append(answer.Skipped, router)
		} else {
			answer.Changed = append(answer.Changed, router)
		}
	}
	answer.Revision = revisionOf(answer, assign)
	if revision != "" && revision != answer.Revision {
		ResponseWithError(w, r, http.StatusConflict, "The gateway changed since the preview: its routers or their middlewares are not "+
			"what the preview showed. Nothing was changed; look at the new preview and apply again.")
		return
	}

	for _, router := range answer.Changed {
		if assign {
			err = target.add(tx, router.ResourceID, priority)
		} else {
			err = target.remove(tx, router.ResourceID)
		}
		if err != nil {
			ResponseWithErrorFor(w, r, http.StatusInternalServerError, "The gateway was not changed; no router was changed.",
				fmt.Errorf("changing router %s: %w", router.Router, err))
			return
		}
	}

	if !dryRun {
		if err := tx.Commit(); err != nil {
			ResponseWithErrorFor(w, r, http.StatusInternalServerError, "The gateway was not changed; no router was changed.",
				fmt.Errorf("committing the gateway change: %w", err))
			return
		}
		verb := "middleware assigned to a browser gateway"
		if !assign {
			verb = "middleware removed from a browser gateway"
		}
		slog.Info(verb, "gateway", id, "middleware", target.ref(),
			"routers_changed", len(answer.Changed), "routers_skipped", len(answer.Skipped))
	}
	httpjson.Write(w, http.StatusOK, answer)
}
