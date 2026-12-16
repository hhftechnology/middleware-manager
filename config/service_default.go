package config

import (
	"log/slog"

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

// LoadDefaultServiceTemplates inserts each service template, from the config
// folder's templates_services.yaml and then from the shipped one, that is
// neither stored nor deleted by the operator.
func LoadDefaultServiceTemplates(db *database.DB, configDir string) error {
	for _, doc := range templateDocuments(configDir, "templates_services.yaml", shippedServiceTemplates) {
		var templates DefaultServiceTemplates
		if err := yaml.Unmarshal(doc.data, &templates); err != nil {
			slog.Warn("a templates file could not be parsed, so its templates are skipped", "file", doc.source, "error", err)
			continue
		}
		for _, service := range templates.Services {
			insertTemplate(db, serviceTable, service.ID, service.Name, service.Type, service.Config)
		}
	}
	return nil
}

// SaveTemplateServicesFile writes the shipped templates_services.yaml into
// the config folder, unless the folder already holds one.
func SaveTemplateServicesFile(templatesDir string) error {
	return writeShippedFile(templatesDir, "templates_services.yaml", shippedServiceTemplates)
}
