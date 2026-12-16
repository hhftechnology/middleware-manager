package config

import (
	"log/slog"
	"os"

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
func LoadDefaultTemplates(db *database.DB, configDir string) error {
	loadTemplateFile(db, configDir)
	return repairShippedTemplates(db)
}

// loadTemplateFile inserts each middleware template, from the config folder's
// templates.yaml and then from the shipped one, that is neither stored nor
// deleted by the operator.
func loadTemplateFile(db *database.DB, configDir string) {
	for _, doc := range templateDocuments(configDir, "templates.yaml", shippedMiddlewareTemplates) {
		var templates DefaultTemplates
		if err := yaml.Unmarshal(doc.data, &templates); err != nil {
			slog.Warn("a templates file could not be parsed, so its templates are skipped", "file", doc.source, "error", err)
			continue
		}
		for _, middleware := range templates.Middlewares {
			insertTemplate(db, middlewareTable, middleware.ID, middleware.Name, middleware.Type, middleware.Config)
		}
	}
}

// EnsureConfigDirectory ensures the configuration directory exists
func EnsureConfigDirectory(path string) error {
	return os.MkdirAll(path, 0755)
}

// SaveTemplateFile writes the shipped templates.yaml into the config folder,
// unless the folder already holds one.
func SaveTemplateFile(templatesDir string) error {
	return writeShippedFile(templatesDir, "templates.yaml", shippedMiddlewareTemplates)
}
