package handlers

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/hhftechnology/middleware-manager/internal/httpjson"
	"github.com/hhftechnology/middleware-manager/models"
	"github.com/hhftechnology/middleware-manager/services"
)

// DataSources is the part of the configuration manager that finds Traefik's
// API.
type DataSources interface {
	GetActiveDataSourceConfig() (models.DataSourceConfig, error)
	GetDataSources() map[string]models.DataSourceConfig
}

// RevocationStatus says whether Traefik refuses the revoked certificates yet.
type RevocationStatus struct {
	// State is none, recorded, pending, enforced or unchecked.
	State   string `json:"state"`
	Message string `json:"message"`
	// Middlewares counts the mtlswhitelist middlewares Traefik runs.
	Middlewares int `json:"middlewares"`
	// Failing names the ones Traefik reports as not working.
	Failing []string `json:"failing"`
	// Pending lists the clients whose revocation Traefik has not loaded.
	Pending []string `json:"pending"`
}

// RevocationNone: no certificate is revoked, so there is nothing to refuse.
const RevocationNone = "none"

// The answers GET /api/mtls/revocation gives, one per state.
const (
	revocationNoneMessage      = "No certificate is revoked."
	revocationRecordedMessage  = "Traefik keeps accepting revoked certificates: its static configuration does not load " + services.RevocationPluginModule + " " + services.RevocationPluginVersion + " or later, the only mtlswhitelist build that refuses them."
	revocationEnforcedMessage  = "Traefik refuses every revoked certificate: each mtlswhitelist middleware it runs lists them."
	revocationPendingMessage   = "Traefik has not loaded every revocation yet. It usually does within a few seconds of the next configuration refresh."
	revocationNoMiddleware     = "Traefik runs no mtlswhitelist middleware, so nothing refuses revoked certificates yet. Turn on mutual TLS for a resource."
	revocationFailingMessage   = "Traefik reports these mtlswhitelist middlewares as not working, so they refuse nothing: "
	revocationUncheckedMessage = "Traefik's API could not be read, so it is not known whether Traefik has loaded the revocations. Check the Traefik data source."
)

// GetRevocationStatus reads back from Traefik whether it refuses the revoked
// certificates, so a revocation is shown as done only once it is.
func (h *MTLSHandler) GetRevocationStatus(w http.ResponseWriter, r *http.Request) {
	httpjson.Write(w, http.StatusOK, h.revocationStatus(r.Context()))
}

func (h *MTLSHandler) revocationStatus(ctx context.Context) RevocationStatus {
	status := RevocationStatus{Failing: []string{}, Pending: []string{}}
	serials, err := services.ActiveRevokedSerials(h.DB)
	if err != nil {
		slog.Warn("the revoked certificates could not be read", "error", err)
		status.State, status.Message = services.RevocationUnchecked, revocationUncheckedMessage
		return status
	}
	if len(serials) == 0 {
		status.State, status.Message = RevocationNone, revocationNoneMessage
		return status
	}
	if !h.pluginEnforcesRevocation() {
		status.State, status.Message = services.RevocationRecorded, revocationRecordedMessage
		return status
	}
	load, err := h.readRevocationLoad(ctx)
	if err != nil {
		slog.Warn("traefik's middlewares could not be read to confirm a revocation", "error", err)
		status.State, status.Message = services.RevocationUnchecked, revocationUncheckedMessage
		return status
	}
	status.Middlewares = load.Middlewares
	status.Failing = append(status.Failing, load.Failing...)

	owners := h.revokedClientsBySerial()
	for _, serial := range serials {
		if load.Carries(serial) {
			continue
		}
		if id, ok := owners[serial]; ok {
			status.Pending = append(status.Pending, id)
		}
		status.State = services.RevocationPending
	}
	switch {
	case status.State == "":
		status.State, status.Message = services.RevocationEnforced, revocationEnforcedMessage
	case len(load.Failing) > 0:
		status.Message = revocationFailingMessage + strings.Join(load.Failing, ", ") + ". Check Traefik's log."
	case load.Middlewares == 0:
		status.Message = revocationNoMiddleware
	default:
		status.Message = revocationPendingMessage
	}
	return status
}

// readRevocationLoad asks Traefik's API which serials its mtlswhitelist
// middlewares list.
func (h *MTLSHandler) readRevocationLoad(ctx context.Context) (services.RevocationLoad, error) {
	if h.Sources == nil {
		return services.RevocationLoad{}, errNoTraefikSource
	}
	active, _ := h.Sources.GetActiveDataSourceConfig()
	source, ok := services.TraefikAPISource(active, h.Sources.GetDataSources())
	if !ok {
		return services.RevocationLoad{}, errNoTraefikSource
	}
	client := h.Client
	if client == nil {
		client = services.GetHTTPClient()
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return services.ReadRevocationLoad(ctx, client, source)
}

// revokedClientsBySerial maps each revoked client still listed to its id.
func (h *MTLSHandler) revokedClientsBySerial() map[string]string {
	owners := map[string]string{}
	clients, err := h.CertGenerator.GetClients()
	if err != nil {
		slog.Warn("the client certificates could not be read", "error", err)
		return owners
	}
	for _, c := range clients {
		if c.Revoked && c.Serial != "" {
			owners[c.Serial] = c.ID
		}
	}
	return owners
}

type revocationError string

func (e revocationError) Error() string { return string(e) }

// errNoTraefikSource: no data source reads Traefik's API.
const errNoTraefikSource = revocationError("no data source reads Traefik's API")
