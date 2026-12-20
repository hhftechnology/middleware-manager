package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	apierrors "github.com/hhftechnology/middleware-manager/api/errors"
	"github.com/hhftechnology/middleware-manager/internal/httpjson"
	"github.com/hhftechnology/middleware-manager/services"
)

// catalogueFresh is how long a fetched catalogue is used before it is fetched
// again. The catalogue changes rarely and fetching it is slow, and the cards,
// their icons and the update check all read it.
const catalogueFresh = time.Hour

// catalogueRetry is how long after a failed fetch the catalogue is left
// alone. Until then the last catalogue fetched, or the failure, is the
// answer, so an outage does not make every request wait on another attempt.
const catalogueRetry = 5 * time.Minute

// catalogueFetchTimeout bounds one fetch of the catalogue. The fetch runs
// once for every request waiting on it, so no one request's deadline cuts it
// short for the others.
const catalogueFetchTimeout = 30 * time.Second

// iconFresh is how long an icon, or the finding that a plugin has none that
// can be shown, is kept.
const iconFresh = 24 * time.Hour

// iconRetry is how long a fetch that failed for a reason that may pass, such
// as a timeout or a server error, is remembered before the icon is tried again.
const iconRetry = 5 * time.Minute

// iconBudget and updatesBudget bound the icon and update requests, leaving
// time to answer within the server's 15-second write timeout.
const (
	iconBudget    = 10 * time.Second
	updatesBudget = 10 * time.Second
)

// maxCachedIcons bounds the icons kept in memory. The catalogue lists a few
// hundred plugins and an icon is at most services.MaxPluginIconSize.
const maxCachedIcons = 512

// catalogueCache holds the catalogue and the icons fetched for it.
type catalogueCache struct {
	mu      sync.Mutex
	plugins []services.CataloguePlugin
	at      time.Time
	// retryAt is when a failed fetch may be tried again, and lastErr why
	// it failed, for a request with no catalogue to fall back on.
	retryAt time.Time
	lastErr error
	fetches singleflight.Group

	iconMu sync.Mutex
	icons  map[string]cachedIcon
}

// fetchIcon is services.FetchPluginIcon, replaceable in tests, which cannot
// stand up an https server the shared client trusts.
var fetchIcon = services.FetchPluginIcon

type cachedIcon struct {
	// url is the icon address the result is for. A catalogue that names
	// another address for the plugin makes the result stale.
	url         string
	data        []byte
	contentType string
	at          time.Time
	ttl         time.Duration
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

// GetPluginIcon serves a catalogue plugin's icon from this origin. The page's
// content security policy allows images from this origin only, so a logo
// cannot be loaded from wherever the catalogue says it lives. Only an icon
// the catalogue itself names is fetched, over https on every hop, at a
// bounded size, and only as an image; an SVG is served sandboxed so it cannot
// run anything even when opened on its own. A plugin with no icon that can be
// shown answers 404 and the page draws its initials.
func (h *PluginHandler) GetPluginIcon(w http.ResponseWriter, r *http.Request) {
	id, ok := validParam(w, r, "id", "The plugin id")
	if !ok {
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), iconBudget)
	defer cancel()
	plugins, _, err := h.catalogue(ctx)
	if err != nil {
		apierrors.RespondLogged(w, r, apierrors.CodeNotFound, "The plugin icon is not available.", fmt.Errorf("reading the catalogue for an icon: %w", err))
		return
	}
	found := false
	iconURL := ""
	for _, plugin := range plugins {
		if plugin.ID == id {
			found, iconURL = true, plugin.IconURL
			break
		}
	}
	if !found {
		apierrors.RespondLogged(w, r, apierrors.CodeNotFound, "The plugin is not in the catalogue.", nil)
		return
	}

	if icon, cached := h.cachedIcon(id, iconURL); cached {
		writeIcon(w, r, icon)
		return
	}

	icon := cachedIcon{url: iconURL, at: time.Now(), ttl: iconFresh}
	if _, usable := services.PluginIconURL(iconURL); usable {
		data, contentType, err := fetchIcon(ctx, iconURL)
		switch {
		case err == nil:
			icon.data, icon.contentType = data, contentType
		case ctx.Err() != nil:
			// The page went away or the time ran out: that says nothing
			// about the icon, so nothing is remembered.
			apierrors.RespondLogged(w, r, apierrors.CodeNotFound, "The plugin icon is not available.", err)
			return
		case errors.Is(err, services.ErrIconMissing):
			slog.DebugContext(ctx, "a plugin has no icon that can be shown; its initials are shown instead", "plugin", id, "error", err)
		default:
			// It may pass, so it is tried again soon.
			icon.ttl = iconRetry
			slog.DebugContext(ctx, "a plugin icon could not be fetched; its initials are shown until it is tried again", "plugin", id, "error", err)
		}
	}
	h.storeIcon(id, icon)
	writeIcon(w, r, icon)
}

func writeIcon(w http.ResponseWriter, r *http.Request, icon cachedIcon) {
	if len(icon.data) == 0 {
		// An expected answer, once per card on every visit, so it is not
		// written to the log as a failure; the fetch was logged where it
		// failed.
		apierrors.RespondLogged(w, r, apierrors.CodeNotFound, "The plugin has no icon that can be shown.", nil)
		return
	}
	sum := sha256.Sum256(icon.data)
	etag := `"` + hex.EncodeToString(sum[:16]) + `"`
	h := w.Header()
	// The address stays the same when the catalogue changes a plugin's
	// icon, so the browser asks again each time and gets 304 while the icon
	// is the one it has.
	h.Set("Cache-Control", "private, no-cache")
	h.Set("ETag", etag)
	// Opened on its own, an SVG is a document. Sandboxed with nothing
	// allowed, it can draw but not run a script or reach anything. A 304
	// carries the policy too: the browser takes its headers over the
	// cached ones, and would otherwise get the application's policy.
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Type", icon.contentType)
	h.Set("Content-Disposition", "inline")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(icon.data)
}

// cachedIcon is the icon kept for a plugin, when it is still fresh and for
// the address the catalogue names now.
func (h *PluginHandler) cachedIcon(id, url string) (cachedIcon, bool) {
	h.catalogueCache.iconMu.Lock()
	defer h.catalogueCache.iconMu.Unlock()
	icon, ok := h.catalogueCache.icons[id]
	if !ok || icon.url != url || time.Since(icon.at) >= icon.ttl {
		return cachedIcon{}, false
	}
	return icon, true
}

func (h *PluginHandler) storeIcon(id string, icon cachedIcon) {
	h.catalogueCache.iconMu.Lock()
	defer h.catalogueCache.iconMu.Unlock()
	if h.catalogueCache.icons == nil {
		h.catalogueCache.icons = make(map[string]cachedIcon)
	}
	if len(h.catalogueCache.icons) >= maxCachedIcons {
		// Expired entries go first; when none has, the cache starts over,
		// which only costs fetching the icons again.
		for key, cached := range h.catalogueCache.icons {
			if time.Since(cached.at) >= cached.ttl {
				delete(h.catalogueCache.icons, key)
			}
		}
		if len(h.catalogueCache.icons) >= maxCachedIcons {
			clear(h.catalogueCache.icons)
		}
	}
	h.catalogueCache.icons[id] = icon
}

// PluginUpdate is an installed plugin the catalogue has a newer version of.
type PluginUpdate struct {
	Name        string `json:"name"`
	ModuleName  string `json:"moduleName"`
	DisplayName string `json:"displayName"`
	CatalogueID string `json:"catalogueId"`
	// HasIcon says whether GetPluginIcon has a logo to serve for it, so the
	// page asks for one only when there is one.
	HasIcon bool `json:"hasIcon"`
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
		_, hasIcon := services.PluginIconURL(latest.IconURL)
		response.Updates = append(response.Updates, PluginUpdate{
			Name:             plugin.Name,
			ModuleName:       plugin.ModuleName,
			DisplayName:      latest.DisplayName,
			CatalogueID:      latest.ID,
			HasIcon:          hasIcon,
			PluginKey:        plugin.Name,
			InstalledVersion: plugin.InstalledVersion,
			LatestVersion:    latest.LatestVersion,
		})
	}
	httpjson.Write(w, http.StatusOK, response)
}
