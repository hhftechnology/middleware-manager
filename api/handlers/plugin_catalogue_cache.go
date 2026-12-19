package handlers

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	apierrors "github.com/hhftechnology/middleware-manager/api/errors"
	"github.com/hhftechnology/middleware-manager/internal/httpjson"
	"github.com/hhftechnology/middleware-manager/services"
)

// catalogueFresh is how long a fetched catalogue is used before it is fetched
// again. The catalogue changes rarely and fetching it is slow, and the cards,
// their icons and the update check all read it.
const catalogueFresh = time.Hour

// iconFresh is how long an icon, or the finding that a plugin has none that
// can be shown, is kept.
const iconFresh = 24 * time.Hour

// maxCachedIcons bounds the icons kept in memory. The catalogue lists a few
// hundred plugins and an icon is at most services.MaxPluginIconSize.
const maxCachedIcons = 512

// catalogueCache holds the catalogue and the icons fetched for it.
type catalogueCache struct {
	mu      sync.Mutex
	plugins []services.CataloguePlugin
	at      time.Time

	iconMu sync.Mutex
	icons  map[string]cachedIcon
}

// fetchIcon is services.FetchPluginIcon, replaceable in tests, which cannot
// stand up an https server the shared client trusts.
var fetchIcon = services.FetchPluginIcon

type cachedIcon struct {
	data        []byte
	contentType string
	at          time.Time
}

// catalogue returns the plugin catalogue, fetched at most once an hour. When a
// fetch fails, the last catalogue fetched is used, if there is one.
func (h *PluginHandler) catalogue(ctx context.Context) ([]services.CataloguePlugin, error) {
	h.catalogueCache.mu.Lock()
	defer h.catalogueCache.mu.Unlock()
	c := &h.catalogueCache
	if c.plugins != nil && time.Since(c.at) < catalogueFresh {
		return c.plugins, nil
	}
	plugins, err := services.FetchPluginCatalogue(ctx, h.catalogueURL)
	if err != nil {
		if c.plugins != nil {
			slog.WarnContext(ctx, "the plugin catalogue could not be fetched again, so the last one fetched is used", "error", err)
			return c.plugins, nil
		}
		return nil, err
	}
	if plugins == nil {
		plugins = []services.CataloguePlugin{}
	}
	c.plugins, c.at = plugins, time.Now()
	return plugins, nil
}

// GetPluginIcon serves a catalogue plugin's icon from this origin. The page's
// content security policy allows images from this origin only, so a logo
// cannot be loaded from wherever the catalogue says it lives. Only an icon
// the catalogue itself names is fetched, over https, at a bounded size, and
// only as an image; an SVG is served sandboxed so it cannot run anything even
// when opened on its own. A plugin with no icon that can be shown answers 404
// and the page draws its initials.
func (h *PluginHandler) GetPluginIcon(w http.ResponseWriter, r *http.Request) {
	id, ok := validParam(w, r, "id", "The plugin id")
	if !ok {
		return
	}

	if icon, found := h.cachedIcon(id); found {
		writeIcon(w, r, icon)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	plugins, err := h.catalogue(ctx)
	if err != nil {
		apierrors.RespondLogged(w, r, apierrors.CodeNotFound, "The plugin icon is not available.", fmt.Errorf("reading the catalogue for an icon: %w", err))
		return
	}
	iconURL := ""
	for _, plugin := range plugins {
		if plugin.ID == id {
			iconURL = plugin.IconURL
			break
		}
	}
	icon := cachedIcon{at: time.Now()}
	if _, usable := services.PluginIconURL(iconURL); usable {
		data, contentType, err := fetchIcon(ctx, iconURL)
		if err != nil {
			slog.DebugContext(ctx, "a plugin icon could not be fetched; its initials are shown instead", "plugin", id, "error", err)
		} else {
			icon.data, icon.contentType = data, contentType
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
	h := w.Header()
	h.Set("Content-Type", icon.contentType)
	h.Set("Cache-Control", "private, max-age=86400")
	// Opened on its own, an SVG is a document. Sandboxed with nothing
	// allowed, it can draw but not run a script or reach anything.
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	h.Set("Content-Disposition", "inline")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(icon.data)
}

func (h *PluginHandler) cachedIcon(id string) (cachedIcon, bool) {
	h.catalogueCache.iconMu.Lock()
	defer h.catalogueCache.iconMu.Unlock()
	icon, ok := h.catalogueCache.icons[id]
	if !ok || time.Since(icon.at) >= iconFresh {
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
			if time.Since(cached.at) >= iconFresh {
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
	HasIcon          bool   `json:"hasIcon"`
	InstalledVersion string `json:"installedVersion"`
	LatestVersion    string `json:"latestVersion"`
}

// PluginUpdatesResponse is the update check. Checked is false when the
// catalogue could not be read, so no update could be looked for.
type PluginUpdatesResponse struct {
	Checked bool           `json:"checked"`
	Updates []PluginUpdate `json:"updates"`
}

// GetPluginUpdates lists the installed plugins the catalogue has a newer
// version of. A plugin Traefik loads from its own disk is not fetched from the
// catalogue and is left out, as is the original mtlswhitelist, which mutual
// TLS replaces with HHF Technology's build rather than updates.
func (h *PluginHandler) GetPluginUpdates(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	h.ensureFetcher(ctx)
	installed := h.knownPlugins(ctx)

	response := PluginUpdatesResponse{Updates: []PluginUpdate{}}
	catalogue, err := h.catalogue(ctx)
	if err != nil {
		slog.Log(ctx, h.reads.Failed("catalogue", err), "the plugin catalogue could not be fetched, so plugin updates were not checked", "error", err)
		httpjson.Write(w, http.StatusOK, response)
		return
	}
	h.reads.Succeeded("catalogue")
	response.Checked = true

	byModule := make(map[string]services.CataloguePlugin, len(catalogue))
	for _, entry := range catalogue {
		byModule[strings.ToLower(moduleOf(entry.Import))] = entry
	}
	for _, plugin := range installed {
		module := strings.ToLower(moduleOf(plugin.ModuleName))
		if !plugin.IsInstalled || plugin.Local || plugin.InstalledVersion == "" ||
			strings.EqualFold(module, services.OriginalMTLSPluginModule) {
			continue
		}
		entry, found := byModule[module]
		if !found || services.CompareVersions(plugin.InstalledVersion, entry.LatestVersion) >= 0 {
			continue
		}
		_, hasIcon := services.PluginIconURL(entry.IconURL)
		response.Updates = append(response.Updates, PluginUpdate{
			Name:             plugin.Name,
			ModuleName:       plugin.ModuleName,
			DisplayName:      entry.DisplayName,
			CatalogueID:      entry.ID,
			HasIcon:          hasIcon,
			InstalledVersion: plugin.InstalledVersion,
			LatestVersion:    entry.LatestVersion,
		})
	}
	httpjson.Write(w, http.StatusOK, response)
}
