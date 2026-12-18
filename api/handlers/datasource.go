package handlers

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"

	apierrors "github.com/hhftechnology/middleware-manager/api/errors"
	"github.com/hhftechnology/middleware-manager/internal/httpjson"
	"github.com/hhftechnology/middleware-manager/models"
	"github.com/hhftechnology/middleware-manager/services"
	"github.com/hhftechnology/middleware-manager/util"
)

// DataSourceHandler handles data source configuration requests
type DataSourceHandler struct {
	ConfigManager *services.ConfigManager
	// AllowLocalTargets lets an address point at a loopback, link-local or
	// metadata address. See ServerConfig.AllowLocalDataSources.
	AllowLocalTargets bool
	// ProviderTokenSet says whether Traefik must bring a provider token to
	// read the served configuration. Settings warns when it is not set and
	// Pangolin's configuration needs a credential.
	ProviderTokenSet bool
}

// NewDataSourceHandler creates a new data source handler
func NewDataSourceHandler(configManager *services.ConfigManager, allowLocalTargets bool) *DataSourceHandler {
	return &DataSourceHandler{
		ConfigManager:     configManager,
		AllowLocalTargets: allowLocalTargets,
	}
}

// credentialsOverHTTPMessage answers a data source that would send its
// credentials in clear text.
const credentialsOverHTTPMessage = "Credentials are sent only over https, or over http to a container name or a private address. Use an https address, or remove the credentials."

// checkTarget validates an address this service has been asked to call.
//
// The reason is logged rather than returned: the caller is unauthenticated, and
// which addresses are refused, or which host failed to resolve, is a map of the
// network this service sits in.
func (h *DataSourceHandler) checkTarget(name, raw string) error {
	if err := util.ValidateOutboundURL(raw, h.AllowLocalTargets); err != nil {
		slog.Warn("a data source address was refused; give an address this service may call", "data_source", name, "error", err)
		return err
	}
	return nil
}

// GetDataSources returns all configured data sources
func (h *DataSourceHandler) GetDataSources(w http.ResponseWriter, r *http.Request) {
	sources := h.ConfigManager.GetDataSources()
	activeSource := h.ConfigManager.GetActiveSourceName()

	// Secrets are write-only: the response says whether one is stored, never
	// what it is.
	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"active_source":      activeSource,
		"sources":            models.PublicDataSources(sources),
		"provider_token_set": h.ProviderTokenSet,
	})
}

// GetActiveDataSource returns the active data source configuration
func (h *DataSourceHandler) GetActiveDataSource(w http.ResponseWriter, r *http.Request) {
	sourceConfig, err := h.ConfigManager.GetActiveDataSourceConfig()
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "The active data source could not be read.", err)
		return
	}

	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"name":   h.ConfigManager.GetActiveSourceName(),
		"config": sourceConfig.Public(),
	})
}

// SetActiveDataSource sets the active data source
func (h *DataSourceHandler) SetActiveDataSource(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Name string `json:"name" binding:"required"`
	}

	if err := httpjson.Decode(r, &request); err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}

	if err := h.ConfigManager.SetActiveDataSource(request.Name); err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "That data source cannot be made active.", err)
		return
	}

	// Log the data source change

	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"message":        "Data source updated successfully",
		"name":           request.Name,
		"refresh_needed": true,
	})
}

// UpdateDataSource updates a data source configuration
func (h *DataSourceHandler) UpdateDataSource(w http.ResponseWriter, r *http.Request) {
	name, ok := validDataSourceName(w, r)
	if !ok {
		return
	}

	var config models.DataSourceConfig
	if err := httpjson.Decode(r, &config); err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}

	if err := h.checkTarget(name, config.URL); err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The address is not an acceptable data source URL.", err)
		return
	}

	if err := h.ConfigManager.UpdateDataSource(name, config); err != nil {
		message := "The data source could not be updated."
		if errors.Is(err, util.ErrCredentialsOverHTTP) {
			message = credentialsOverHTTPMessage
		}
		ResponseWithErrorFor(w, r, http.StatusBadRequest, message, err)
		return
	}

	// Answer with what is stored, not with what arrived: the request body
	// holds the secrets, and echoing them back would put them in every proxy
	// log and browser cache between here and the client.
	stored, err := h.ConfigManager.GetDataSource(name)
	if err != nil {
		ResponseWithError(w, r, http.StatusInternalServerError, "Data source saved but could not be read back")
		return
	}

	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"message": "Data source updated successfully",
		"name":    name,
		"config":  stored.Public(),
	})
}

// TestDataSourceConnection tests the connection to a data source
func (h *DataSourceHandler) TestDataSourceConnection(w http.ResponseWriter, r *http.Request) {
	name, ok := validDataSourceName(w, r)
	if !ok {
		return
	}

	var config models.DataSourceConfig
	if err := httpjson.Decode(r, &config); err != nil && !errors.Is(err, io.EOF) {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}
	if config.URL == "" {
		// No address given, by an empty body or one without a URL: test the
		// stored settings, as the data source is used for real traffic.
		source, ok := h.ConfigManager.GetDataSources()[name]
		if !ok {
			ResponseWithError(w, r, http.StatusNotFound, fmt.Sprintf("Data source '%s' not found", name))
			return
		}
		config = source
	}

	if err := h.checkTarget(name, config.URL); err != nil {
		const message = "The address is not an acceptable data source URL."
		apierrors.RespondWithFields(w, r, apierrors.CodeInvalidRequest, message, err, slog.LevelInfo,
			testFailure(name, message))
		return
	}
	if err := util.CheckCredentialTransport(config.URL, config.BearerToken != "" || config.BasicAuth.Username != ""); err != nil {
		apierrors.RespondWithFields(w, r, apierrors.CodeInvalidRequest, credentialsOverHTTPMessage, err, slog.LevelInfo,
			testFailure(name, credentialsOverHTTPMessage))
		return
	}

	// The config manager owns how a data source is reached, so it owns the
	// connection test too. This handler used to carry its own copy, which had
	// drifted: it probed Traefik at /api/http/routers rather than /api/version
	// and used a fresh http.Client rather than the shared pooled one, so the
	// result of a test did not always match the result of real traffic.
	if err := h.ConfigManager.TestDataSourceConnectionContext(r.Context(), config); err != nil {
		// The answer is the shared error envelope, with the request id that
		// finds the full error in the log. A failed test is an outcome the
		// person asked for, so it is logged at info, not as a fault.
		message := "Connection test failed: " + services.ConnectionProblem(err) + "."
		code := apierrors.CodeUpstreamUnavailable
		if errors.Is(err, services.ErrUnsupportedDataSource) {
			code = apierrors.CodeInvalidRequest
		}
		apierrors.RespondWithFields(w, r, code, message, err, slog.LevelInfo, testFailure(name, message))
		return
	}

	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"message": "Connection test successful",
		"name":    name,
	})
}

// testFailure is the part of a failed connection test's answer that earlier
// releases sent on its own: the success flag, the data source's name, and
// the reason again under error. It goes beside the shared envelope, so a
// client of either shape reads it.
func testFailure(name, message string) map[string]any {
	return map[string]any{"success": false, "name": name, "error": message}
}
