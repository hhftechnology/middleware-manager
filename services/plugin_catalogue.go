package services

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
)

// CataloguePlugin represents a plugin from the Traefik plugin catalogue
type CataloguePlugin struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	DisplayName   string   `json:"displayName"`
	Author        string   `json:"author"`
	Type          string   `json:"type"`
	Import        string   `json:"import"`
	Summary       string   `json:"summary"`
	IconURL       string   `json:"iconUrl,omitempty"`
	BannerURL     string   `json:"bannerUrl,omitempty"`
	Readme        string   `json:"readme,omitempty"`
	LatestVersion string   `json:"latestVersion"`
	Versions      []string `json:"versions,omitempty"`
	Stars         int      `json:"stars"`
	Snippet       struct {
		YAML       string `json:"yaml,omitempty"`
		TOML       string `json:"toml,omitempty"`
		Kubernetes string `json:"kubernetes,omitempty"`
	} `json:"snippet,omitempty"`
	CreatedAt string `json:"createdAt,omitempty"`
}

// CatalogueResponse represents the response from plugins.traefik.io
type CatalogueResponse struct {
	Plugins []CataloguePlugin `json:"plugins"`
}

// PluginCatalogueURL is where the public Traefik plugin catalogue is read.
const PluginCatalogueURL = "https://plugins.traefik.io/api/services/plugins"

// FetchPluginCatalogue reads the plugin catalogue at url, PluginCatalogueURL
// in production, and returns its middleware plugins.
func FetchPluginCatalogue(ctx context.Context, url string) ([]CataloguePlugin, error) {
	client := GetHTTPClient()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("User-Agent", "MiddlewareManager/1.0")
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch plugin catalogue: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("plugin catalogue returned status %d", resp.StatusCode)
	}

	body, err := readUpstreamBody(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	var allPlugins []CataloguePlugin
	if err := json.Unmarshal(body, &allPlugins); err != nil {
		return nil, fmt.Errorf("failed to parse plugin data: %w", err)
	}

	// Filter to only include middleware plugins
	var middlewarePlugins []CataloguePlugin
	for _, p := range allPlugins {
		if p.Type == "middleware" {
			middlewarePlugins = append(middlewarePlugins, p)
		}
	}

	slog.Debug("plugin catalogue read", slog.Int("middleware_plugins", len(middlewarePlugins)), slog.Int("plugins", len(allPlugins)))
	return middlewarePlugins, nil
}
