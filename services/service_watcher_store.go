package services

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/models"
)

// shouldUpdateService determines if an existing service needs to be updated
func shouldUpdateService(db *database.DB, newService models.Service, normalizedID string) bool {
	var existingType, existingConfig string

	err := db.QueryRow(
		"SELECT type, config FROM services WHERE id = ?",
		normalizedID,
	).Scan(&existingType, &existingConfig)

	if err != nil {
		// If there's an error, assume we should update
		slog.Debug("stored service could not be read for comparison; updating it", slog.String("service", normalizedID), slog.String("error", err.Error()))
		return true
	}

	// Check if the type has changed
	if existingType != newService.Type {
		return true
	}

	// Check if the configuration has changed
	// Parse both configs to compare them semantically
	var existingConfigMap map[string]interface{}
	var newConfigMap map[string]interface{}

	if err := json.Unmarshal([]byte(existingConfig), &existingConfigMap); err != nil {
		slog.Debug("stored service configuration is not valid JSON; replacing it", slog.String("service", normalizedID), slog.String("error", err.Error()))
		return true
	}

	if err := json.Unmarshal([]byte(newService.Config), &newConfigMap); err != nil {
		slog.Debug("service configuration from the data source is not valid JSON", slog.String("service", normalizedID), slog.String("error", err.Error()))
		return true
	}

	// Compare the configurations
	return configsAreDifferent(existingConfigMap, newConfigMap)
}

// configsAreDifferent compares two service configurations
func configsAreDifferent(config1, config2 map[string]interface{}) bool {
	// Check for key differences
	for key := range config1 {
		if _, exists := config2[key]; !exists {
			return true
		}
	}

	for key := range config2 {
		if _, exists := config1[key]; !exists {
			return true
		}
	}

	// Check server configurations
	servers1, hasServers1 := config1["servers"].([]interface{})
	servers2, hasServers2 := config2["servers"].([]interface{})

	if hasServers1 != hasServers2 {
		return true
	}

	if hasServers1 && hasServers2 {
		if len(servers1) != len(servers2) {
			return true
		}

		// Compare each server
		for i, server1 := range servers1 {
			if i >= len(servers2) {
				return true
			}

			server1Map, ok1 := server1.(map[string]interface{})
			server2Map, ok2 := servers2[i].(map[string]interface{})

			if !ok1 || !ok2 {
				return true
			}

			// Check URL/address fields
			url1, hasURL1 := server1Map["url"].(string)
			url2, hasURL2 := server2Map["url"].(string)

			if hasURL1 != hasURL2 || (hasURL1 && url1 != url2) {
				return true
			}

			addr1, hasAddr1 := server1Map["address"].(string)
			addr2, hasAddr2 := server2Map["address"].(string)

			if hasAddr1 != hasAddr2 || (hasAddr1 && addr1 != addr2) {
				return true
			}
		}
	}

	// For other service types, we would need to check specific fields
	// For simplicity, we'll consider them different if any common key has a different value
	for key, val1 := range config1 {
		if val2, exists := config2[key]; exists {
			// Skip servers as we've handled them above
			if key == "servers" {
				continue
			}

			// Handle primitive types
			switch v1 := val1.(type) {
			case string:
				v2, ok := val2.(string)
				if !ok || v1 != v2 {
					return true
				}
			case float64:
				v2, ok := val2.(float64)
				if !ok || v1 != v2 {
					return true
				}
			case bool:
				v2, ok := val2.(bool)
				if !ok || v1 != v2 {
					return true
				}
			}
		}
	}

	return false
}

// createService creates a new service in the database
func (sw *ServiceWatcher) createService(service models.Service) error {
	// Validate service type
	if !models.IsValidServiceType(service.Type) {
		// Try to determine proper type if it's invalid
		if strings.Contains(strings.ToLower(service.Type), "load") ||
			strings.Contains(service.Config, "servers") {
			service.Type = string(models.LoadBalancerType)
		} else if strings.Contains(strings.ToLower(service.Type), "weight") {
			service.Type = string(models.WeightedType)
		} else if strings.Contains(strings.ToLower(service.Type), "mirror") {
			service.Type = string(models.MirroringType)
		} else if strings.Contains(strings.ToLower(service.Type), "fail") {
			service.Type = string(models.FailoverType)
		} else {
			// Default to LoadBalancer if we can't determine
			service.Type = string(models.LoadBalancerType)
		}
	}

	// Process the service configuration
	var configMap map[string]interface{}
	if err := json.Unmarshal([]byte(service.Config), &configMap); err != nil {
		sw.warnUnreadableConfig(service.ID, err)
		configMap = make(map[string]interface{})
	}

	// Apply any service-specific processing
	configMap = models.ProcessServiceConfig(service.Type, configMap)

	// Convert processed config back to JSON
	configJSON, err := json.Marshal(configMap)
	if err != nil {
		sw.warnUnreadableConfig(service.ID, err)
		configJSON = []byte("{}")
	}

	// Create a reasonable name if none provided
	if service.Name == "" {
		service.Name = formatServiceName(service.ID)
	}

	// Use a database transaction for insert
	return sw.db.WithTransaction(func(tx *sql.Tx) error {
		// Check for existing service one more time within transaction
		var exists int
		err := tx.QueryRow("SELECT 1 FROM services WHERE id = ?", service.ID).Scan(&exists)
		if err == nil {
			// Service exists, silently skip
			return nil
		} else if !errors.Is(err, sql.ErrNoRows) {
			// Unexpected error
			return fmt.Errorf("error checking service existence in transaction: %w", err)
		}

		// Insert the service with source_type for tracking origin
		_, err = tx.Exec(
			"INSERT INTO services (id, name, type, config, status, source_type, created_at, updated_at) VALUES (?, ?, ?, ?, 'active', 'pangolin', ?, ?)",
			service.ID, service.Name, service.Type, string(configJSON), time.Now(), time.Now(),
		)

		if err != nil {
			// Check if it's a duplicate key error
			if strings.Contains(err.Error(), "UNIQUE constraint") {
				// Log but don't return error to continue processing other services
				slog.Debug("service was stored by another pass first", slog.String("service", service.ID))
				return nil
			}
			return fmt.Errorf("failed to insert service %s: %w", service.ID, err)
		}

		slog.Info("new service from the data source", slog.String("service", service.ID), slog.String("type", service.Type))
		return nil
	})
}

// updateService updates an existing service in the database
func (sw *ServiceWatcher) updateService(service models.Service, existingID string) error {
	// Get the existing service to preserve the name
	var existingName string
	err := sw.db.QueryRow("SELECT name FROM services WHERE id = ?", existingID).Scan(&existingName)

	if err != nil {
		slog.Debug("stored service name could not be read; using the name from the data source", slog.String("service", existingID), slog.String("error", err.Error()))
	} else if existingName != "" {
		// Preserve existing name unless the new name is meaningful
		if service.Name == service.ID || service.Name == "" {
			service.Name = existingName
		}
	}

	// Process the service configuration
	var configMap map[string]interface{}
	if err := json.Unmarshal([]byte(service.Config), &configMap); err != nil {
		sw.warnUnreadableConfig(service.ID, err)
		configMap = make(map[string]interface{})
	}

	// Apply any service-specific processing
	configMap = models.ProcessServiceConfig(service.Type, configMap)

	// Convert processed config back to JSON
	configJSON, err := json.Marshal(configMap)
	if err != nil {
		sw.warnUnreadableConfig(service.ID, err)
		configJSON = []byte("{}")
	}

	// Update the service using a transaction
	return sw.db.WithTransaction(func(tx *sql.Tx) error {
		// Update the service using the existing ID, ensure status is active and source_type is pangolin
		result, err := tx.Exec(
			"UPDATE services SET name = ?, type = ?, config = ?, status = 'active', source_type = 'pangolin', updated_at = ? WHERE id = ?",
			service.Name, service.Type, string(configJSON), time.Now(), existingID,
		)

		if err != nil {
			return fmt.Errorf("failed to update service %s: %w", service.ID, err)
		}

		if rowsAffected, err := result.RowsAffected(); err == nil && rowsAffected == 0 {
			slog.Debug("service update matched no stored row", slog.String("service", existingID))
			return nil
		}
		// A source whose configuration never compares equal to the stored copy
		// is rewritten on every pass; only a change in what is written is news.
		slog.Log(context.Background(), sw.reports.Level("service:"+existingID, service.Type+" "+string(configJSON), slog.LevelInfo),
			"service updated from the data source", slog.String("service", existingID), slog.String("type", service.Type))
		return nil
	})
}

// warnUnreadableConfig reports a service configuration from the data source
// that is not valid JSON. The service is stored with an empty configuration;
// the warning is written once per error, not on every pass.
func (sw *ServiceWatcher) warnUnreadableConfig(serviceID string, err error) {
	slog.Log(context.Background(), sw.reports.Level("config:"+serviceID, err.Error(), slog.LevelWarn),
		"a service configuration from the data source is not valid JSON; it is stored empty until the data source sends a valid one",
		slog.String("service", serviceID), slog.String("error", err.Error()))
}

// formatServiceName creates a readable name from a service ID
func formatServiceName(id string) string {
	// Remove provider suffix if present
	name := id
	if idx := strings.Index(name, "@"); idx > 0 {
		name = name[:idx]
	}

	// Replace dashes and underscores with spaces
	name = strings.ReplaceAll(name, "-", " ")
	name = strings.ReplaceAll(name, "_", " ")

	// Capitalize words
	parts := strings.Fields(name)
	for i, part := range parts {
		if len(part) > 0 {
			parts[i] = strings.ToUpper(part[:1]) + part[1:]
		}
	}

	return strings.Join(parts, " ")
}
