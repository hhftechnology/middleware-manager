package handlers

import (
	"database/sql"
	"errors"
	"log/slog"
	"maps"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hhftechnology/middleware-manager/internal/httpjson"

	apierrors "github.com/hhftechnology/middleware-manager/api/errors"
	"github.com/hhftechnology/middleware-manager/models"
	"github.com/hhftechnology/middleware-manager/services"
	"gopkg.in/yaml.v3"
)

// certsPathRefused is the answer when a certificates path leaves the permitted
// directory. The path itself is logged, not echoed.
const certsPathRefused = "The certificate folder must be inside the folder MTLS_CERTS_ROOT names, which is /etc/traefik unless it was changed."

// MTLSHandler handles mTLS-related requests
type MTLSHandler struct {
	DB                      *sql.DB
	CertGenerator           *services.CertGenerator
	TraefikStaticConfigPath string
}

// NewMTLSHandler creates a new mTLS handler
func NewMTLSHandler(db *sql.DB) *MTLSHandler {
	return &MTLSHandler{
		DB:            db,
		CertGenerator: services.NewCertGenerator(db),
	}
}

// SetTraefikConfigPath sets the Traefik static config path
func (h *MTLSHandler) SetTraefikConfigPath(path string) {
	h.TraefikStaticConfigPath = path
}

// GetConfig returns the current mTLS configuration
func (h *MTLSHandler) GetConfig(w http.ResponseWriter, r *http.Request) {
	config, err := h.CertGenerator.GetConfig()
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to get mTLS configuration", err)
		return
	}

	// Get client count
	clientCount, err := h.CertGenerator.GetClientCount()
	if err != nil {
		slog.Warn("the mtls client count could not be read", "error", err, "request_id", apierrors.RequestIDFrom(r.Context()))
		clientCount = 0
	}

	response := models.MTLSConfigResponse{
		MTLSConfig:  *config,
		ClientCount: clientCount,
	}

	// Don't return the actual certificate content for list view
	response.CACert = ""

	httpjson.Write(w, http.StatusOK, response)
}

// EnableMTLS enables mTLS globally
func (h *MTLSHandler) EnableMTLS(w http.ResponseWriter, r *http.Request) {
	if err := h.CertGenerator.EnableMTLS(); err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "mTLS could not be enabled.", err)
		return
	}

	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"message": "mTLS enabled successfully",
		"enabled": true,
	})
}

// DisableMTLS disables mTLS globally
func (h *MTLSHandler) DisableMTLS(w http.ResponseWriter, r *http.Request) {
	if err := h.CertGenerator.DisableMTLS(); err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to disable mTLS", err)
		return
	}

	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"message": "mTLS disabled successfully",
		"enabled": false,
	})
}

// CreateCA creates a new Certificate Authority
func (h *MTLSHandler) CreateCA(w http.ResponseWriter, r *http.Request) {
	var req models.CreateCARequest
	if err := httpjson.Decode(r, &req); err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}

	// Get current config for base path
	config, err := h.CertGenerator.GetConfig()
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to get mTLS configuration", err)
		return
	}

	basePath := config.CertsBasePath
	if basePath == "" {
		basePath = "/etc/traefik/certs"
	}

	newConfig, err := h.CertGenerator.GenerateCA(req, basePath)
	if errors.Is(err, services.ErrCertsPathRefused) {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, certsPathRefused, err)
		return
	}
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "The certificate authority could not be created.", err)
		return
	}

	// Don't return the certificate content
	newConfig.CACert = ""

	httpjson.Write(w, http.StatusCreated, newConfig)
}

// DeleteCA deletes the CA and all client certificates
func (h *MTLSHandler) DeleteCA(w http.ResponseWriter, r *http.Request) {
	if err := h.CertGenerator.DeleteCA(); err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "The certificate authority could not be deleted.", err)
		return
	}

	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"message": "CA and all client certificates deleted successfully",
	})
}

// GetClients returns all client certificates
func (h *MTLSHandler) GetClients(w http.ResponseWriter, r *http.Request) {
	clients, err := h.CertGenerator.GetClients()
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to get clients", err)
		return
	}

	// Don't return certificate content in list
	for i := range clients {
		clients[i].Cert = ""
	}

	if clients == nil {
		clients = []models.MTLSClient{}
	}

	httpjson.Write(w, http.StatusOK, clients)
}

// CreateClient creates a new client certificate
func (h *MTLSHandler) CreateClient(w http.ResponseWriter, r *http.Request) {
	var req models.CreateClientRequest
	if err := httpjson.Decode(r, &req); err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}

	client, err := h.CertGenerator.GenerateClientCert(req)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "The client certificate could not be created.", err)
		return
	}

	// Don't return the certificate content
	client.Cert = ""

	httpjson.Write(w, http.StatusCreated, client)
}

// GetClient returns a specific client certificate
func (h *MTLSHandler) GetClient(w http.ResponseWriter, r *http.Request) {
	id, ok := validParam(w, r, "id", "The client id")
	if !ok {
		return
	}

	client, err := h.CertGenerator.GetClient(id)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusNotFound, "Client not found", err)
		return
	}

	// The detail is metadata, like the list. The certificate itself only
	// leaves in the download, which carries its key.
	client.Cert = ""
	httpjson.Write(w, http.StatusOK, client)
}

// DownloadClientP12 hands out a client's PKCS#12 bundle, once. The bundle
// carries the private key and this service has no sign-in, so after the first
// download the bundle is gone and a new client certificate is the way to get
// another.
func (h *MTLSHandler) DownloadClientP12(w http.ResponseWriter, r *http.Request) {
	id, ok := validParam(w, r, "id", "The client id")
	if !ok {
		return
	}

	p12Data, name, err := h.CertGenerator.TakeClientP12(id)
	if errors.Is(err, services.ErrClientRevoked) {
		ResponseWithErrorFor(w, r, http.StatusConflict, "This client certificate is revoked, so it can no longer be downloaded.", err)
		return
	}
	if errors.Is(err, services.ErrClientDownloaded) {
		ResponseWithErrorFor(w, r, http.StatusConflict, "This bundle was already downloaded, and it can be downloaded only once. Create a new client certificate to get another.", err)
		return
	}
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusNotFound, "Client not found", err)
		return
	}

	// The name is whatever the client was created with, so it is quoted by
	// the standard encoder rather than pasted into the header, where a quote
	// or a semicolon in it would change what the browser saves.
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name + ".p12"}))
	w.Header().Set("Content-Type", "application/x-pkcs12")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(p12Data)
}

// RevokeClient marks a client certificate revoked. Middleware Manager then
// stops offering its download, but Traefik has no revocation list and the
// whitelist plugin lets any certificate signed by the authority through, so
// the certificate keeps working until the authority is replaced. The answer
// says so, so that nobody takes the mark for a lock-out.
func (h *MTLSHandler) RevokeClient(w http.ResponseWriter, r *http.Request) {
	id, ok := validParam(w, r, "id", "The client id")
	if !ok {
		return
	}

	if err := h.CertGenerator.RevokeClient(id); err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "The client certificate could not be revoked.", err)
		return
	}

	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"message":  RevokedNotEnforced,
		"id":       id,
		"enforced": false,
	})
}

// RevokedNotEnforced is the answer to a revocation: what it did and what it
// cannot do.
const RevokedNotEnforced = "Client certificate marked revoked and its download removed. Traefik keeps accepting it until you replace the certificate authority and issue new certificates to your other devices."

// DeleteClient deletes a client certificate
func (h *MTLSHandler) DeleteClient(w http.ResponseWriter, r *http.Request) {
	id, ok := validParam(w, r, "id", "The client id")
	if !ok {
		return
	}

	if err := h.CertGenerator.DeleteClient(id); err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "The client certificate could not be deleted.", err)
		return
	}

	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"message": "Client certificate deleted successfully",
		"id":      id,
	})
}

// UpdateCertsBasePath updates the certificates base path
func (h *MTLSHandler) UpdateCertsBasePath(w http.ResponseWriter, r *http.Request) {
	var input struct {
		CertsBasePath string `json:"certs_base_path" binding:"required"`
	}

	if err := httpjson.Decode(r, &input); err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}

	stored, err := h.CertGenerator.UpdateCertsBasePath(r.Context(), input.CertsBasePath)
	if errors.Is(err, services.ErrCertsPathRefused) {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, certsPathRefused, err)
		return
	}
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to update certificates path", err)
		return
	}

	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"message":         "Certificates base path updated successfully",
		"certs_base_path": stored,
	})
}

// CheckPlugin checks if the mtlswhitelist plugin is installed
func (h *MTLSHandler) CheckPlugin(w http.ResponseWriter, r *http.Request) {
	installed, version := h.isPluginInstalled("mtlswhitelist")

	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"installed":   installed,
		"plugin_name": "mtlswhitelist",
		"version":     version,
	})
}

// isPluginInstalled checks if a specific plugin is installed in Traefik static config
func (h *MTLSHandler) isPluginInstalled(pluginName string) (bool, string) {
	if h.TraefikStaticConfigPath == "" {
		return false, ""
	}

	cleanPath := filepath.Clean(h.TraefikStaticConfigPath)
	yamlFile, err := os.ReadFile(cleanPath)
	if err != nil {
		slog.Warn("the traefik static configuration could not be read for the plugin check", "error", err)
		return false, ""
	}

	var config map[string]interface{}
	if err := yaml.Unmarshal(yamlFile, &config); err != nil {
		slog.Warn("the traefik static configuration could not be parsed for the plugin check", "error", err)
		return false, ""
	}

	// Check experimental.plugins, then experimental.localPlugins: a plugin
	// Traefik loads from its own disk works the same way for mTLS.
	if experimentalSection, ok := config["experimental"].(map[string]interface{}); ok {
		for _, section := range []string{"plugins", "localPlugins"} {
			pluginsConfig, ok := experimentalSection[section].(map[string]interface{})
			if !ok {
				continue
			}
			// Check for the plugin by name (lowercase comparison)
			for _, key := range slices.Sorted(maps.Keys(pluginsConfig)) {
				pluginData := pluginsConfig[key]
				if strings.EqualFold(key, pluginName) {
					version := ""
					if pluginEntry, ok := pluginData.(map[string]interface{}); ok {
						if v, ok := pluginEntry["version"].(string); ok {
							version = v
						}
					}
					return true, version
				}
			}
		}
	}

	return false, ""
}

// GetMiddlewareConfig returns the mTLS middleware configuration
func (h *MTLSHandler) GetMiddlewareConfig(w http.ResponseWriter, r *http.Request) {
	config, err := h.CertGenerator.GetMiddlewareConfig()
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to get middleware configuration", err)
		return
	}

	httpjson.Write(w, http.StatusOK, config)
}

// UpdateMiddlewareConfig updates the mTLS middleware configuration
func (h *MTLSHandler) UpdateMiddlewareConfig(w http.ResponseWriter, r *http.Request) {
	var input models.MTLSMiddlewareConfig
	if err := httpjson.Decode(r, &input); err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}

	if err := h.CertGenerator.UpdateMiddlewareConfig(&input); err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "The middleware configuration could not be updated.", err)
		return
	}

	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"message": "Middleware configuration updated successfully",
	})
}
