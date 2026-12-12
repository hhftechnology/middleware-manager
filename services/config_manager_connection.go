package services

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/hhftechnology/middleware-manager/models"
)

// testDataSourceConnection tests the connection to a data source
func (cm *ConfigManager) testDataSourceConnection(ctx context.Context, config models.DataSourceConfig) error {
	client := HTTPClientWithTimeout(5 * time.Second)

	var url string
	switch config.Type {
	case models.PangolinAPI:
		// Use the same health-check endpoint as API handler; Pangolin does not expose /status
		url = config.URL + "/traefik-config"
	case models.TraefikAPI:
		url = config.URL + "/api/version"
	default:
		return fmt.Errorf("unsupported data source type: %s", config.Type)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}

	applyDataSourceCredentials(req, config)

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("connection test failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return fmt.Errorf("connection test failed with status code: %d", resp.StatusCode)
	}

	return nil
}

// TestDataSourceConnection is a public method to test a connection
func (cm *ConfigManager) TestDataSourceConnection(config models.DataSourceConfig) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	return cm.testDataSourceConnection(ctx, config)
}
