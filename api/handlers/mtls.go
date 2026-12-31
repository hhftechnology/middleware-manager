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
	// StaticConfigPath, when set, gives the static configuration path as it
	// stands now, so a path changed in Settings is the one read back.
	StaticConfigPath func() string
	// Sources finds Traefik's API, to read back whether Traefik has loaded a
	// revocation. Without it a revocation's state is left unchecked.
	Sources DataSources
	// Client reads Traefik's API; the shared pool when nil.
	Client *http.Client
	// staticConfigRoot is the folder of the static configuration first set,
	// the only folder a data source's own static configuration file may be
	// read from.
	staticConfigRoot string
	// revocation caches GET /api/mtls/revocation's answer for a moment.
	revocation revocationCache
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
	defer h.forgetRevocationStatus()
	h.TraefikStaticConfigPath = path
	if h.staticConfigRoot == "" {
		h.staticConfigRoot = staticConfigRootFor(path)
	}
}

// staticConfigPath is Middleware Manager's own static configuration: the
// path last saved in Settings when StaticConfigPath is set, else the one set
// at start.
func (h *MTLSHandler) staticConfigPath() string {
	if h.StaticConfigPath != nil {
		return h.StaticConfigPath()
	}
	return h.TraefikStaticConfigPath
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
	defer h.forgetRevocationStatus()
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
	if !(&ConfigHandler{DB: h.DB, Sources: h.Sources}).checkStandaloneMTLS(w, r, "", false) {
		return
	}
	defer h.forgetRevocationStatus()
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
	defer h.forgetRevocationStatus()
	var req models.CreateCARequest
	if err := httpjson.Decode(r, &req); err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}

	// The folder is read when the CA is saved, so a folder change saved
	// while the keys were being made is kept.
	newConfig, err := h.CertGenerator.CreateCA(req)
	if errors.Is(err, services.ErrCAInUse) {
		ResponseWithErrorFor(w, r, http.StatusConflict, caInUse, err)
		return
	}
	if reason, ok := services.RefusalReason(err); ok {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, reason, err)
		return
	}
	if errors.Is(err, services.ErrCAKeyPassphraseUnreadable) {
		ResponseWithErrorFor(w, r, http.StatusConflict, caKeyPassphraseUnreadable, err)
		return
	}
	if errors.Is(err, services.ErrCertsPathRefused) {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, certsPathRefused, err)
		return
	}
	if errors.Is(err, services.ErrCertsFolderChanged) {
		ResponseWithErrorFor(w, r, http.StatusConflict, "The certificates folder changed while the certificate authority was being made. Try again.", err)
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

const caInUse = "Resources still have mutual TLS enabled. Check active and disabled resources. To keep them protected, use Replace certificate authority."

// DeleteCA deletes the CA and all client certificates
func (h *MTLSHandler) DeleteCA(w http.ResponseWriter, r *http.Request) {
	defer h.forgetRevocationStatus()
	err := h.CertGenerator.DeleteCA()
	if errors.Is(err, services.ErrCAInUse) {
		ResponseWithErrorFor(w, r, http.StatusConflict, caInUse, err)
		return
	}
	h.answerFilesLeft(w, r, err,
		"CA and all client certificates deleted successfully",
		"The certificate authority could not be deleted.")
}

// CleanupCAFiles tries again to remove the files of deleted CAs that a
// delete left. It changes no CA or client.
func (h *MTLSHandler) CleanupCAFiles(w http.ResponseWriter, r *http.Request) {
	h.answerFilesLeft(w, r, h.CertGenerator.CleanupCAFiles(),
		"The leftover CA files were removed",
		"The leftover CA files could not be removed.")
}

// answerFilesLeft answers a delete or a cleanup. When some files of a
// deleted CA are still on disk, the change itself still succeeded: the
// operator is told which folders still hold them so nothing keeps trusting
// the CA.
func (h *MTLSHandler) answerFilesLeft(w http.ResponseWriter, r *http.Request, err error, message, failure string) {
	var left *services.CAFilesLeftError
	if errors.As(err, &left) {
		slog.Warn("CA file cleanup is incomplete", "error", err)
		answer := map[string]interface{}{"message": message}
		var warnings []string
		if len(left.Folders) > 0 {
			answer["folders_left"] = left.Folders
			warnings = append(warnings, caFilesLeftWarning(left.Folders))
		}
		if len(left.ManualFolders) > 0 {
			answer["manual_folders"] = left.ManualFolders
		}
		if left.ProgressErr != nil {
			const warning = "Cleanup progress could not be saved. Retry Remove leftover files to update the cleanup record."
			answer["cleanup_progress_warning"] = warning
			warnings = append(warnings, warning)
		}
		answer["warning"] = strings.Join(warnings, " ")
		httpjson.Write(w, http.StatusOK, answer)
		return
	}
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, failure, err)
		return
	}
	httpjson.Write(w, http.StatusOK, map[string]interface{}{"message": message})
}

// caFilesLeftWarning says which certificates folders still hold files of a
// deleted CA.
func caFilesLeftWarning(folders []string) string {
	return "Some files of the deleted certificate authority could not be removed. Remove them from the ca folder of: " + strings.Join(folders, ", ") + ". Folders inside the certificates root stay listed on the Mutual TLS tab, where Remove leftover files tries them again."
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
	defer h.forgetRevocationStatus()
	var req models.CreateClientRequest
	if err := httpjson.Decode(r, &req); err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}

	client, err := h.CertGenerator.GenerateClientCert(req)
	if reason, ok := services.RefusalReason(err); ok {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, reason, err)
		return
	}
	if errors.Is(err, services.ErrClientNameTaken) {
		ResponseWithErrorFor(w, r, http.StatusConflict, "A client certificate with this name already exists. Choose another name.", err)
		return
	}
	if errors.Is(err, services.ErrCAKeyLocked) || errors.Is(err, services.ErrCAKeyPassphrase) {
		ResponseWithErrorFor(w, r, http.StatusConflict, caKeyUnavailable, err)
		return
	}
	if errors.Is(err, services.ErrIssuerExpired) {
		ResponseWithErrorFor(w, r, http.StatusConflict, "The certificate authority that signs client certificates has expired. Replace it before creating client certificates.", err)
		return
	}
	if errors.Is(err, services.ErrCAChanged) {
		ResponseWithErrorFor(w, r, http.StatusConflict, "The certificate authority was replaced while the certificate was being made. Create it again to have it signed by the new one.", err)
		return
	}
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
	// The bundle holds the client's private key: no browser or proxy keeps a copy.
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(p12Data)
}

// RevokeClient revokes a client certificate. Its serial number goes into the
// mtlswhitelist middleware's revoked list and into the CRL. Only HHF
// Technology's build of the plugin reads that list: the upstream plugin
// ignores it and lets the certificate through. So supported says whether
// Traefik's static configuration loads the HHF build, and enforced is true
// only when Traefik's API confirms that every revocation is loaded, so that
// nobody takes the mark for a lock-out when it is not one. state is what
// Traefik's API says at that moment, which is usually pending:
// GET /api/mtls/revocation says when Traefik has loaded it.
func (h *MTLSHandler) RevokeClient(w http.ResponseWriter, r *http.Request) {
	defer h.forgetRevocationStatus()
	id, ok := validParam(w, r, "id", "The client id")
	if !ok {
		return
	}

	err := h.CertGenerator.RevokeClient(id)
	if errors.Is(err, services.ErrClientNotFound) {
		ResponseWithErrorFor(w, r, http.StatusNotFound, "Client not found", err)
		return
	}
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "The client certificate could not be revoked.", err)
		return
	}

	// Both answers come from the static configuration each Traefik loads,
	// so the message never contradicts the state.
	status := h.revocationStatus(r.Context())
	supported := h.revocationCapable()
	message := RevokedEnforced
	switch {
	case status.State == services.RevocationRecorded:
		message = RevokedNotEnforced
	case !supported, status.State == services.RevocationUnchecked:
		message = RevokedUnconfirmed + status.Message
	}
	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"message":   message,
		"id":        id,
		"supported": supported,
		"enforced":  status.State == services.RevocationEnforced,
		"state":     status.State,
	})
}

// The answers to a revocation: what it did and, when the plugin Traefik loads
// cannot refuse the certificate, what it cannot do.
const (
	RevokedEnforced    = "Client certificate revoked. Traefik refuses it once it loads the new configuration, usually within a few seconds."
	RevokedUnconfirmed = "Client certificate revoked. Middleware Manager cannot confirm yet that every Traefik refuses it: "
	RevokedNotEnforced = "Client certificate marked revoked and its download removed, but Traefik keeps accepting it: Traefik's static configuration does not load " + services.RevocationPluginModule + " " + services.RevocationPluginVersion + " or later, the only mtlswhitelist build that refuses revoked certificates. Install it from the Mutual TLS tab and restart Traefik once."
)

// pluginEnforcesRevocation reports whether Traefik's static configuration
// loads HHF Technology's mtlswhitelist at the supported release or later.
func (h *MTLSHandler) pluginEnforcesRevocation() bool {
	installed, version, module := h.isPluginInstalled("mtlswhitelist")
	return services.MTLSPluginState(installed, module, version) == services.MTLSPluginReady
}

// GetCRL serves the latest certificate revocation list, signed by the CA.
func (h *MTLSHandler) GetCRL(w http.ResponseWriter, r *http.Request) {
	crl, err := h.CertGenerator.CRL()
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusNotFound, "No certificate revocation list is available. Create a certificate authority, and check that its key can be opened.", err)
		return
	}
	w.Header().Set("Content-Type", "application/x-pem-file")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": "crl.pem"}))
	// A cached list would hide the newest revocations.
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(crl)
}

// RolloverCA replaces the CA that signs client certificates. The one it
// replaces stays trusted for the overlap so its clients can be moved over.
func (h *MTLSHandler) RolloverCA(w http.ResponseWriter, r *http.Request) {
	defer h.forgetRevocationStatus()
	var req models.RolloverCARequest
	if err := httpjson.Decode(r, &req); err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}
	if strings.TrimSpace(req.CommonName) == "" {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The new certificate authority needs a common name.", nil)
		return
	}
	config, err := h.CertGenerator.RolloverCA(req)
	reason, refused := services.RefusalReason(err)
	switch {
	case refused:
		ResponseWithErrorFor(w, r, http.StatusBadRequest, reason, err)
		return
	case errors.Is(err, services.ErrRolloverInProgress):
		ResponseWithErrorFor(w, r, http.StatusConflict, "A rollover is already running. End its overlap before starting another.", err)
		return
	case errors.Is(err, services.ErrOverlapTooLong):
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The current certificate authority can stay trusted for at most 365 days.", err)
		return
	case errors.Is(err, services.ErrNoCA):
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "There is no certificate authority to replace. Create one first.", err)
		return
	case errors.Is(err, services.ErrCAKeyLocked), errors.Is(err, services.ErrCAKeyPassphrase):
		ResponseWithErrorFor(w, r, http.StatusConflict, caKeyUnavailable, err)
		return
	case errors.Is(err, services.ErrCAKeyPassphraseUnreadable):
		ResponseWithErrorFor(w, r, http.StatusConflict, caKeyPassphraseUnreadable, err)
		return
	case err != nil:
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "The certificate authority could not be rolled over.", err)
		return
	}
	config.CACert = ""
	httpjson.Write(w, http.StatusOK, config)
}

// EndCAOverlap stops trusting the CA a rollover replaced. The request names
// the replaced CA by the fingerprint the page showed, so a confirmation made
// before another rollover cannot end that later one's overlap.
func (h *MTLSHandler) EndCAOverlap(w http.ResponseWriter, r *http.Request) {
	defer h.forgetRevocationStatus()
	var req struct {
		PreviousCAFingerprint string `json:"previous_ca_fingerprint"`
	}
	if err := httpjson.Decode(r, &req); err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}
	if strings.TrimSpace(req.PreviousCAFingerprint) == "" {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "Say which certificate authority to stop trusting by its previous_ca_fingerprint.", nil)
		return
	}
	err := h.CertGenerator.EndCAOverlap(strings.TrimSpace(req.PreviousCAFingerprint))
	if errors.Is(err, services.ErrOverlapChanged) {
		ResponseWithErrorFor(w, r, http.StatusConflict, "The certificate authorities changed since this page was loaded, so nothing was changed. Reload the page and check them again.", err)
		return
	}
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "The overlap could not be ended, so the previous certificate authority is still trusted. Check that the certificates folder is writable and try again.", err)
		return
	}
	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"message": "The previous certificate authority is no longer trusted.",
	})
}

// caKeyUnavailable is the answer when the CA key is encrypted and cannot be
// opened.
const caKeyUnavailable = "The certificate authority's private key is encrypted and cannot be opened. Set MTLS_CA_KEY_PASSPHRASE or MTLS_CA_KEY_PASSPHRASE_FILE to the passphrase it was encrypted with, and restart Middleware Manager."

// caKeyPassphraseUnreadable is the answer when a passphrase file is
// configured but could not be read, so a new CA key would be stored in plain.
const caKeyPassphraseUnreadable = "The passphrase file named in MTLS_CA_KEY_PASSPHRASE_FILE could not be read, so no new certificate authority key is stored. Fix the file and restart Middleware Manager."

// DeleteClient deletes a client certificate
func (h *MTLSHandler) DeleteClient(w http.ResponseWriter, r *http.Request) {
	defer h.forgetRevocationStatus()
	id, ok := validParam(w, r, "id", "The client id")
	if !ok {
		return
	}

	err := h.CertGenerator.DeleteClient(id)
	if errors.Is(err, services.ErrClientNotFound) {
		ResponseWithErrorFor(w, r, http.StatusNotFound, "Client not found", err)
		return
	}
	if err != nil {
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
	defer h.forgetRevocationStatus()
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

// CheckPlugin reports where Traefik's mtlswhitelist plugin stands against
// the one build Middleware Manager supports: HHF Technology's, at
// services.RevocationPluginVersion or later. Every other build, the original
// one included, is reported as needing the switch.
func (h *MTLSHandler) CheckPlugin(w http.ResponseWriter, r *http.Request) {
	installed, version, module := h.isPluginInstalled("mtlswhitelist")
	state := services.MTLSPluginState(installed, module, version)

	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"installed":         installed,
		"plugin_name":       "mtlswhitelist",
		"version":           version,
		"module":            module,
		"status":            state,
		"revocation_module": services.RevocationPluginModule,
		"required_version":  services.RevocationPluginVersion,
		// Whether revoked certificates are refused depends on the build each
		// Traefik loads, not only on the file Middleware Manager installs into.
		"supports_revocation": h.revocationCapable(),
	})
}

// isPluginInstalled checks if a specific plugin is installed in Traefik
// static config, and returns its version and its module name.
func (h *MTLSHandler) isPluginInstalled(pluginName string) (bool, string, string) {
	return pluginInStaticConfig(h.staticConfigPath(), pluginName)
}

// pluginInStaticConfig reads one Traefik static configuration file and says
// whether it loads the named plugin, and which version and module.
func pluginInStaticConfig(path, pluginName string) (bool, string, string) {
	if path == "" {
		return false, "", ""
	}

	cleanPath := filepath.Clean(path)
	yamlFile, err := os.ReadFile(cleanPath)
	if err != nil {
		slog.Warn("the traefik static configuration could not be read for the plugin check", "error", err)
		return false, "", ""
	}
	return pluginInYAML(yamlFile, pluginName)
}

// pluginInYAML says whether a Traefik static configuration loads the named
// plugin, and which version and module.
func pluginInYAML(yamlFile []byte, pluginName string) (bool, string, string) {
	var config map[string]interface{}
	if err := yaml.Unmarshal(yamlFile, &config); err != nil {
		slog.Warn("the traefik static configuration could not be parsed for the plugin check", "error", err)
		return false, "", ""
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
					version, module := "", ""
					if pluginEntry, ok := pluginData.(map[string]interface{}); ok {
						if v, ok := pluginEntry["version"].(string); ok {
							version = v
						}
						if m, ok := pluginEntry["moduleName"].(string); ok {
							module = strings.TrimSpace(m)
						}
					}
					return true, version, module
				}
			}
		}
	}

	return false, "", ""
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

	if err := validateMTLSDefaults(input); err != nil {
		ResponseWithError(w, r, http.StatusBadRequest, err.Error())
		return
	}
	defer h.forgetRevocationStatus()
	if err := h.CertGenerator.UpdateMiddlewareConfig(&input); err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "The middleware configuration could not be updated.", err)
		return
	}

	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"message": "Middleware configuration updated successfully",
	})
}
