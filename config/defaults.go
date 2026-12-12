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

// DefaultMiddleware represents a default middleware template
type DefaultMiddleware struct {
	ID     string                 `yaml:"id"`
	Name   string                 `yaml:"name"`
	Type   string                 `yaml:"type"`
	Config map[string]interface{} `yaml:"config"`
}

// DefaultTemplates represents the structure of the templates.yaml file
type DefaultTemplates struct {
	Middlewares []DefaultMiddleware `yaml:"middlewares"`
}

// LoadDefaultTemplates loads the default middleware templates, then repairs
// any shipped template still stored in a form that cannot work. The repair
// runs last so that a row just inserted from a templates file an earlier
// release wrote into the configuration directory is repaired too.
func LoadDefaultTemplates(db *database.DB) error {
	if err := loadTemplateFile(db); err != nil {
		return err
	}
	return repairShippedTemplates(db)
}

// loadTemplateFile inserts each template from templates.yaml that is neither
// stored nor deleted by the operator.
func loadTemplateFile(db *database.DB) error {
	// Determine the path to the templates file
	templatesFile := "config/templates.yaml"

	// Check if the file exists in the current directory
	if _, err := os.Stat(templatesFile); os.IsNotExist(err) {
		// Try to find it in different locations
		possiblePaths := []string{
			"/app/config/templates.yaml", // Docker container path
			"templates.yaml",             // Current directory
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
			slog.Warn("templates.yaml was not found, so no default middlewares are added; check that the config folder is not hiding the image's templates")
			return nil
		}
	}

	// Read the templates file
	data, err := os.ReadFile(templatesFile)
	if err != nil {
		return err
	}

	// Parse the YAML
	var templates DefaultTemplates
	if err := yaml.Unmarshal(data, &templates); err != nil {
		return err
	}

	// Process templates to ensure proper value preservation based on middleware type
	for i := range templates.Middlewares {
		// Apply middleware-specific processing based on type
		switch templates.Middlewares[i].Type {
		case "headers":
			processHeadersMiddleware(&templates.Middlewares[i].Config)
		case "redirectRegex", "redirectScheme", "replacePath", "replacePathRegex", "stripPrefix", "stripPrefixRegex":
			processPathMiddleware(&templates.Middlewares[i].Config, templates.Middlewares[i].Type)
		case "basicAuth", "digestAuth", "forwardAuth":
			processAuthMiddleware(&templates.Middlewares[i].Config, templates.Middlewares[i].Type)
		case "plugin":
			processPluginMiddleware(&templates.Middlewares[i].Config)
		case "chain":
			processChainingMiddleware(&templates.Middlewares[i].Config)
		default:
			// General processing for other middleware types
			templates.Middlewares[i].Config = preserveTraefikValues(templates.Middlewares[i].Config).(map[string]interface{})
		}
	}

	// Add templates to the database if they don't exist
	for _, middleware := range templates.Middlewares {
		// Check if the middleware already exists
		var exists int
		err := db.QueryRow("SELECT 1 FROM middlewares WHERE id = ?", middleware.ID).Scan(&exists)
		if err == nil {
			// Middleware exists, skip
			continue
		}

		// Check if user has explicitly deleted this template - don't re-create it
		var deleted int
		err = db.QueryRow("SELECT 1 FROM deleted_templates WHERE id = ? AND type = 'middleware'", middleware.ID).Scan(&deleted)
		if err == nil {
			// User deleted this template, skip
			continue
		}

		// Convert config to JSON string
		configJSON, err := json.Marshal(middleware.Config)
		if err != nil {
			slog.Warn("a default template could not be encoded, so it is skipped", "template", middleware.Name, "error", err)
			continue
		}

		// Insert into database
		_, err = db.Exec(
			"INSERT INTO middlewares (id, name, type, config) VALUES (?, ?, ?, ?)",
			middleware.ID, middleware.Name, middleware.Type, string(configJSON),
		)

		if err != nil {
			slog.Warn("a default middleware could not be added", "template", middleware.Name, "error", err)
			continue
		}

		slog.Debug("default middleware added", "template", middleware.Name)
	}

	return nil
}

// EnsureConfigDirectory ensures the configuration directory exists
func EnsureConfigDirectory(path string) error {
	return os.MkdirAll(path, 0755)
}

// SaveTemplateFile saves the default templates file if it doesn't exist
func SaveTemplateFile(templatesDir string) error {
	templatesFile := filepath.Join(templatesDir, "templates.yaml")

	// Check if file already exists
	if _, err := os.Stat(templatesFile); err == nil {
		// File exists, skip
		return nil
	}

	// Create default templates
	templates := DefaultTemplates{Middlewares: defaultTemplateMiddlewares()}

	// Process all templates to ensure proper value preservation
	for i := range templates.Middlewares {
		// Apply middleware-specific processing based on type
		switch templates.Middlewares[i].Type {
		case "headers":
			processHeadersMiddleware(&templates.Middlewares[i].Config)
		case "redirectRegex", "redirectScheme", "replacePath", "replacePathRegex", "stripPrefix", "stripPrefixRegex":
			processPathMiddleware(&templates.Middlewares[i].Config, templates.Middlewares[i].Type)
		case "basicAuth", "digestAuth", "forwardAuth":
			processAuthMiddleware(&templates.Middlewares[i].Config, templates.Middlewares[i].Type)
		case "plugin":
			processPluginMiddleware(&templates.Middlewares[i].Config)
		case "chain":
			processChainingMiddleware(&templates.Middlewares[i].Config)
		default:
			// General processing for other middleware types
			templates.Middlewares[i].Config = preserveTraefikValues(templates.Middlewares[i].Config).(map[string]interface{})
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
