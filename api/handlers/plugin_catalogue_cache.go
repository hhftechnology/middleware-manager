package handlers

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/hhftechnology/middleware-manager/internal/httpjson"
	"github.com/hhftechnology/middleware-manager/services"
)

// catalogueFresh is how long a fetched catalogue is used before it is fetched
// again. The catalogue changes rarely and fetching it is slow, and the cards,
// and the update check both read it.
const catalogueFresh = time.Hour

// catalogueRetry is how long after a failed fetch the catalogue is left
// alone. Until then the last catalogue fetched, or the failure, is the
// answer, so an outage does not make every request wait on another attempt.
const catalogueRetry = 5 * time.Minute

// catalogueFetchTimeout bounds one fetch of the catalogue. The fetch runs
// once for every request waiting on it, so no one request's deadline cuts it
// short for the others.
const catalogueFetchTimeout = 30 * time.Second

// updatesBudget bounds the update request, leaving time to answer within the
// server's 15-second write timeout.
const updatesBudget = 10 * time.Second

// catalogueCache holds the catalogue.
type catalogueCache struct {
	mu      sync.Mutex
	plugins []services.CataloguePlugin
	at      time.Time
	// retryAt is when a failed fetch may be tried again, and lastErr why
	// it failed, for a request with no catalogue to fall back on.
	retryAt time.Time
	lastErr error
	fetches singleflight.Group
}

// catalogue returns the plugin catalogue, fetched at most once an hour and
// once for every request waiting on it. When a fetch fails, the last
// catalogue fetched is used, if there is one, and stale says so; another
// fetch is not tried for catalogueRetry. A request that stops waiting gets
// the last catalogue too.
func (h *PluginHandler) catalogue(ctx context.Context) (plugins []services.CataloguePlugin, stale bool, err error) {
	c := &h.catalogueCache
	c.mu.Lock()
	snapshot, at, retryAt, lastErr, url := c.plugins, c.at, c.retryAt, c.lastErr, h.catalogueURL
	c.mu.Unlock()

	if snapshot != nil && time.Since(at) < catalogueFresh {
		return snapshot, false, nil
	}
	if time.Now().Before(retryAt) {
		if snapshot != nil {
			return snapshot, true, nil
		}
		return nil, false, lastErr
	}

	result := c.fetches.DoChan(url, func() (interface{}, error) {
		fetchCtx, cancel := context.WithTimeout(context.Background(), catalogueFetchTimeout)
		defer cancel()
		fetched, err := services.FetchPluginCatalogue(fetchCtx, url)
		c.mu.Lock()
		defer c.mu.Unlock()
		if h.catalogueURL != url {
			// The address changed while this fetch ran; its answer is for
			// a catalogue no longer in use.
			return fetched, err
		}
		if err != nil {
			c.retryAt, c.lastErr = time.Now().Add(catalogueRetry), err
			return nil, err
		}
		if fetched == nil {
			fetched = []services.CataloguePlugin{}
		}
		c.plugins, c.at, c.retryAt, c.lastErr = fetched, time.Now(), time.Time{}, nil
		return fetched, nil
	})

	select {
	case r := <-result:
		if r.Err != nil {
			if snapshot != nil {
				slog.WarnContext(ctx, "the plugin catalogue could not be fetched again, so the last one fetched is used", "error", r.Err)
				return snapshot, true, nil
			}
			return nil, false, r.Err
		}
		return r.Val.([]services.CataloguePlugin), false, nil
	case <-ctx.Done():
		if snapshot != nil {
			return snapshot, true, nil
		}
		return nil, false, ctx.Err()
	}
}

// PluginUpdate is an installed plugin the catalogue has a newer version of.
type PluginUpdate struct {
	Name        string `json:"name"`
	ModuleName  string `json:"moduleName"`
	DisplayName string `json:"displayName"`
	CatalogueID string `json:"catalogueId"`
	// PluginKey is the key the plugin has in the static configuration, which
	// the update is written under, and InstalledVersion the version there,
	// which the update checks is still the one before it writes.
	PluginKey        string `json:"pluginKey"`
	InstalledVersion string `json:"installedVersion"`
	LatestVersion    string `json:"latestVersion"`
}

// PluginUpdatesResponse is the update check. Checked is false when the
// catalogue could not be read, so no update could be looked for. Complete is
// false when the static configuration could not be read, so plugins added to
// it may be missing from the check. Stale is true when the catalogue compared
// against is the last one fetched, because a newer fetch failed.
type PluginUpdatesResponse struct {
	Checked  bool           `json:"checked"`
	Complete bool           `json:"complete"`
	Stale    bool           `json:"stale"`
	Updates  []PluginUpdate `json:"updates"`
}

// GetPluginUpdates lists the plugins in Traefik's static configuration that
// the catalogue has a newer version of. Only a plugin with its own entry in
// that file is offered, since the update is written there: a plugin Traefik
// loads from its own disk is not fetched from the catalogue, one known only
// from Traefik's plugins storage has no entry to change, and the original
// mtlswhitelist is replaced with HHF Technology's build rather than updated.
func (h *PluginHandler) GetPluginUpdates(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), updatesBudget)
	defer cancel()

	h.ensureFetcher(ctx)
	inventory := h.knownPlugins(ctx)

	response := PluginUpdatesResponse{Complete: inventory.staticRead, Updates: []PluginUpdate{}}
	catalogue, stale, err := h.catalogue(ctx)
	if err != nil {
		slog.Log(ctx, h.reads.Failed("catalogue", err), "the plugin catalogue could not be fetched, so plugin updates were not checked", "error", err)
		httpjson.Write(w, http.StatusOK, response)
		return
	}
	h.reads.Succeeded("catalogue")
	response.Checked, response.Stale = true, stale

	// The entries checked are the ones the inventory was built from, so a
	// file that changes or goes away mid-check cannot empty the list while
	// the response still says it is complete.
	static := inventory.static
	byModule := make(map[string]services.CataloguePlugin, len(catalogue))
	for _, entry := range catalogue {
		byModule[strings.ToLower(moduleOf(entry.Import))] = entry
	}
	for _, plugin := range inventory.plugins {
		module := strings.ToLower(moduleOf(plugin.ModuleName))
		if !plugin.IsInstalled || plugin.Local || plugin.InstalledVersion == "" ||
			strings.EqualFold(module, services.OriginalMTLSPluginModule) {
			continue
		}
		entry, configured := static[plugin.Name]
		named, _ := entry["moduleName"].(string)
		version, _ := entry["version"].(string)
		if !configured || isLocalPlugin(entry) || !strings.EqualFold(moduleOf(named), module) || version != plugin.InstalledVersion {
			continue
		}
		latest, found := byModule[module]
		if !found || services.CompareVersions(plugin.InstalledVersion, latest.LatestVersion) >= 0 {
			continue
		}
		response.Updates = append(response.Updates, PluginUpdate{
			Name:             plugin.Name,
			ModuleName:       plugin.ModuleName,
			DisplayName:      latest.DisplayName,
			CatalogueID:      latest.ID,
			PluginKey:        plugin.Name,
			InstalledVersion: plugin.InstalledVersion,
			LatestVersion:    latest.LatestVersion,
		})
	}
	httpjson.Write(w, http.StatusOK, response)
}
