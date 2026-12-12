package config

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/hhftechnology/middleware-manager/database"
	"gopkg.in/yaml.v3"
)

// DefaultService represents a default service template
type DefaultService struct {
	ID     string                 `yaml:"id"`
	Name   string                 `yaml:"name"`
	Type   string                 `yaml:"type"`
	Config map[string]interface{} `yaml:"config"`
}

// DefaultServiceTemplates represents the structure of the templates_services.yaml file
type DefaultServiceTemplates struct {
	Services []DefaultService `yaml:"services"`
}

// LoadDefaultServiceTemplates loads the default service templates
func LoadDefaultServiceTemplates(db *database.DB) error {
	// Determine the path to the templates file
	templatesFile := "config/templates_services.yaml"

	// Check if the file exists in the current directory
	if _, err := os.Stat(templatesFile); os.IsNotExist(err) {
		// Try to find it in different locations
		possiblePaths := []string{
			"/app/config/templates_services.yaml", // Docker container path
			"templates_services.yaml",             // Current directory
		}

		found := false
		for _, path := range possiblePaths {
			if _, err := os.Stat(path); err == nil {
				templatesFile = path
				found = true
				break
			}
		}

		if !found {
			slog.Warn("templates_services.yaml was not found, so no default services are added; check that the config folder is not hiding the image's templates")
			return nil
		}
	}

	// Read the templates file
	data, err := os.ReadFile(templatesFile)
	if err != nil {
		return err
	}

	// Parse the YAML
	var templates DefaultServiceTemplates
	if err := yaml.Unmarshal(data, &templates); err != nil {
		return err
	}

	// Process templates to ensure proper value preservation
	for i := range templates.Services {
		// Apply service-specific processing based on type
		switch templates.Services[i].Type {
		case "loadBalancer":
			processLoadBalancerService(&templates.Services[i].Config)
		case "weighted":
			processWeightedService(&templates.Services[i].Config)
		case "mirroring":
			processMirroringService(&templates.Services[i].Config)
		case "failover":
			processFailoverService(&templates.Services[i].Config)
		default:
			// General processing for other service types
			templates.Services[i].Config = preserveTraefikValues(templates.Services[i].Config).(map[string]interface{})
		}
	}

	// Add templates to the database if they don't exist
	for _, service := range templates.Services {
		// Check if the service already exists
		var exists int
		err := db.QueryRow("SELECT 1 FROM services WHERE id = ?", service.ID).Scan(&exists)
		if err == nil {
			// Service exists, skip
			continue
		}

		// Check if user has explicitly deleted this template - don't re-create it
		var deleted int
		err = db.QueryRow("SELECT 1 FROM deleted_templates WHERE id = ? AND type = 'service'", service.ID).Scan(&deleted)
		if err == nil {
			// User deleted this template, skip
			continue
		}

		// Convert config to JSON string
		configJSON, err := json.Marshal(service.Config)
		if err != nil {
			slog.Warn("a default template could not be encoded, so it is skipped", "template", service.Name, "error", err)
			continue
		}

		// Insert into database
		_, err = db.Exec(
			"INSERT INTO services (id, name, type, config) VALUES (?, ?, ?, ?)",
			service.ID, service.Name, service.Type, string(configJSON),
		)

		if err != nil {
			slog.Warn("a default service could not be added", "template", service.Name, "error", err)
			continue
		}

		slog.Debug("default service added", "template", service.Name)
	}

	return nil
}

// SaveTemplateServicesFile saves the default services templates file if it doesn't exist
func SaveTemplateServicesFile(templatesDir string) error {
	templatesFile := filepath.Join(templatesDir, "templates_services.yaml")

	// Check if file already exists
	if _, err := os.Stat(templatesFile); err == nil {
		// File exists, skip
		return nil
	}

	// Create default templates
	templates := DefaultServiceTemplates{
		Services: []DefaultService{
			// LoadBalancer services
			{
				ID:   "simple-http",
				Name: "Simple HTTP LoadBalancer",
				Type: "loadBalancer",
				Config: map[string]interface{}{
					"servers": []map[string]interface{}{
						{
							"url": "http://localhost:8080",
						},
					},
				},
			},
			{
				ID:   "multi-server-http",
				Name: "Multi-Server HTTP LoadBalancer",
				Type: "loadBalancer",
				Config: map[string]interface{}{
					"servers": []map[string]interface{}{
						{
							"url": "http://server1:8080",
						},
						{
							"url": "http://server2:8080",
						},
					},
				},
			},
			{
				ID:   "health-check",
				Name: "HTTP Service with Health Check",
				Type: "loadBalancer",
				Config: map[string]interface{}{
					"servers": []map[string]interface{}{
						{
							"url": "http://backend:8080",
						},
					},
					"healthCheck": map[string]interface{}{
						"path":     "/health",
						"interval": "10s",
						"timeout":  "3s",
					},
				},
			},

			// TCP service
			{
				ID:   "tcp-service",
				Name: "TCP Service",
				Type: "loadBalancer",
				Config: map[string]interface{}{
					"servers": []map[string]interface{}{
						{
							"address": "backend:9000",
						},
					},
				},
			},

			// UDP service
			{
				ID:   "udp-service",
				Name: "UDP Service",
				Type: "loadBalancer",
				Config: map[string]interface{}{
					"servers": []map[string]interface{}{
						{
							"address": "backend:53",
						},
					},
				},
			},

			// Weighted service
			{
				ID:   "weighted-service",
				Name: "Weighted Service",
				Type: "weighted",
				Config: map[string]interface{}{
					"services": []map[string]interface{}{
						{
							"name":   "service1@file",
							"weight": 3,
						},
						{
							"name":   "service2@file",
							"weight": 1,
						},
					},
				},
			},

			// Mirroring service
			{
				ID:   "traffic-mirror",
				Name: "Traffic Mirroring Service",
				Type: "mirroring",
				Config: map[string]interface{}{
					"service": "main-service@file",
					"mirrors": []map[string]interface{}{
						{
							"name":    "test-service@file",
							"percent": 10,
						},
					},
				},
			},

			// Failover service
			{
				ID:   "failover-service",
				Name: "Failover Service",
				Type: "failover",
				Config: map[string]interface{}{
					"service":  "main-service@file",
					"fallback": "backup-service@file",
				},
			},
		},
	}

	// Process all templates to ensure proper value preservation
	for i := range templates.Services {
		// Apply service-specific processing based on type
		switch templates.Services[i].Type {
		case "loadBalancer":
			processLoadBalancerService(&templates.Services[i].Config)
		case "weighted":
			processWeightedService(&templates.Services[i].Config)
		case "mirroring":
			processMirroringService(&templates.Services[i].Config)
		case "failover":
			processFailoverService(&templates.Services[i].Config)
		default:
			// General processing for other service types
			templates.Services[i].Config = preserveTraefikValues(templates.Services[i].Config).(map[string]interface{})
		}
	}

	// Create a custom YAML encoder that preserves string formatting
	yamlNode := &yaml.Node{}
	err := yamlNode.Encode(templates)
	if err != nil {
		return fmt.Errorf("failed to encode templates to YAML node: %w", err)
	}

	// Apply additional string preservation to the YAML node
	preserveStringsInYamlNode(yamlNode)

	// Marshal the processed node
	data, err := yaml.Marshal(yamlNode)
	if err != nil {
		return fmt.Errorf("failed to marshal YAML node: %w", err)
	}

	// Write to file
	return os.WriteFile(templatesFile, data, 0644)
}
