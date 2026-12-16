package handlers

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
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
	// Checked names the Traefik data sources read, the only instances the
	// answer covers.
	Checked []string `json:"checked"`
}

// RevocationNone: no certificate is revoked, so there is nothing to refuse.
const RevocationNone = "none"

// The answers GET /api/mtls/revocation gives, one per state.
const (
	revocationNoneMessage      = "No certificate is revoked."
	revocationRecordedMessage  = "Traefik keeps accepting revoked certificates: its static configuration does not load " + services.RevocationPluginModule + " " + services.RevocationPluginVersion + " or later, the only mtlswhitelist build that refuses them."
	revocationEnforcedMessage  = "Traefik refuses every revoked certificate on the instances checked: each mtlswhitelist middleware they run lists them. A Traefik that is not a data source here is not checked: "
	revocationPendingMessage   = "Traefik has not loaded every revocation yet. It usually does within a few seconds of the next configuration refresh."
	revocationNoMiddleware     = "Traefik runs no mtlswhitelist middleware, so nothing refuses revoked certificates yet. Turn on mutual TLS for a resource."
	revocationFailingMessage   = "Traefik reports these mtlswhitelist middlewares as not working, so they refuse nothing: "
	revocationRestartMessage   = "Traefik started before its static configuration last changed, so it may still run an older mtlswhitelist build that ignores revocations. Restart Traefik so it loads " + services.RevocationPluginModule + " " + services.RevocationPluginVersion + "."
	revocationUncheckedMessage = "Traefik's API could not be read, so it is not known whether Traefik has loaded the revocations. Check the Traefik data source."
)

// GetRevocationStatus reads back from Traefik whether it refuses the revoked
// certificates, so a revocation is shown as done only once it is.
func (h *MTLSHandler) GetRevocationStatus(w http.ResponseWriter, r *http.Request) {
	httpjson.Write(w, http.StatusOK, h.revocationStatus(r.Context()))
}

func (h *MTLSHandler) revocationStatus(ctx context.Context) RevocationStatus {
	status := RevocationStatus{Failing: []string{}, Pending: []string{}, Checked: []string{}}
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
	load, checked, err := h.readRevocationLoad(ctx)
	status.Checked = append(status.Checked, checked...)
	if err != nil {
		slog.Warn("traefik's middlewares could not be read to confirm a revocation", "error", err)
		status.State, status.Message = services.RevocationUnchecked, revocationUncheckedMessage
		return status
	}
	status.Middlewares = load.Middlewares
	status.Failing = append(status.Failing, load.Failing...)

	owners := h.revokedClientsBySerial()
	// Traefik loads a plugin build only when it starts. A Traefik that
	// started before its static configuration last changed may still run
	// the build named before, which echoes the serials and refuses none.
	if changed, ok := h.staticConfigChangedAt(); !ok || load.StartedBefore(changed) {
		for _, serial := range serials {
			if id, ok := owners[serial]; ok {
				status.Pending = append(status.Pending, id)
			}
		}
		status.State, status.Message = services.RevocationPending, revocationRestartMessage
		return status
	}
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
		status.State, status.Message = services.RevocationEnforced, revocationEnforcedMessage+strings.Join(status.Checked, ", ")+"."
	case len(load.Failing) > 0:
		status.Message = revocationFailingMessage + strings.Join(load.Failing, ", ") + ". Check Traefik's log."
	case load.Middlewares == 0:
		status.Message = revocationNoMiddleware
	default:
		status.Message = revocationPendingMessage
	}
	return status
}

// readRevocationLoad asks every Traefik data source which serials its
// mtlswhitelist middlewares list, and names the ones it read. One Traefik
// that cannot be read leaves the answer unknown, since it may be the one
// still accepting a certificate.
func (h *MTLSHandler) readRevocationLoad(ctx context.Context) (services.RevocationLoad, []string, error) {
	var load services.RevocationLoad
	if h.Sources == nil {
		return load, nil, errNoTraefikSource
	}
	// An active source that cannot be read is not a Traefik to check; the
	// named sources still are.
	active, _ := h.Sources.GetActiveDataSourceConfig()
	instances := services.TraefikAPISources(active, h.Sources.GetDataSources())
	if len(instances) == 0 {
		return load, nil, errNoTraefikSource
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	checked := make([]string, 0, len(instances))
	for _, instance := range instances {
		client := h.Client
		if client == nil {
			client = services.ClientFor(instance.Source)
		}
		one, err := services.ReadRevocationLoad(ctx, client, instance.Source)
		if err != nil {
			return load, checked, fmt.Errorf("the Traefik data source %q: %w", instance.Name, err)
		}
		load.Add(one)
		checked = append(checked, instance.Name)
	}
	return load, checked, nil
}

// staticConfigChangedAt is when Traefik's static configuration file last
// changed. It is false when the file cannot be read, and then nothing shows
// which build Traefik runs.
func (h *MTLSHandler) staticConfigChangedAt() (time.Time, bool) {
	if h.TraefikStaticConfigPath == "" {
		return time.Time{}, false
	}
	info, err := os.Stat(filepath.Clean(h.TraefikStaticConfigPath))
	if err != nil {
		return time.Time{}, false
	}
	return info.ModTime(), true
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
