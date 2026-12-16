package config

import (
	_ "embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/hhftechnology/middleware-manager/database"
)

// The templates files are built into the binary, so the templates a fresh
// database starts with do not depend on the image's config folder, which a
// mounted folder hides. They are the one list of shipped templates.
var (
	//go:embed templates.yaml
	shippedMiddlewareTemplates []byte
	//go:embed templates_services.yaml
	shippedServiceTemplates []byte
)

// templateDocument is the text of one templates file and where it came from.
type templateDocument struct {
	source string
	data   []byte
}

// templateDocuments returns the operator's copy of a templates file, when the
// config folder holds one, followed by the shipped file. The operator's copy
// comes first so that its entries win on a fresh database; the shipped file
// then adds every template released since that copy was written. A copy that
// cannot be read is reported and passed over.
func templateDocuments(configDir, name string, shipped []byte) []templateDocument {
	path := filepath.Join(configDir, name)
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		return []templateDocument{{source: path, data: data}, {source: "shipped " + name, data: shipped}}
	case !errors.Is(err, fs.ErrNotExist):
		slog.Warn("the templates file in the config folder could not be read, so only the shipped templates are added", "file", path, "error", err)
	}
	return []templateDocument{{source: "shipped " + name, data: shipped}}
}

// writeShippedFile writes a shipped templates file into the config folder,
// unless the folder already holds one, so the operator has a copy to edit.
// The file is written as shipped, comments and quoting included.
func writeShippedFile(configDir, name string, shipped []byte) error {
	path := filepath.Join(configDir, name)
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	return os.WriteFile(path, shipped, 0o644)
}

// templateTable holds the statement that adds one kind of template. The id
// is the table's only key, so OR IGNORE leaves a stored row as it is.
type templateTable struct {
	kind   string
	insert string
}

var (
	middlewareTable = templateTable{
		kind:   "middleware",
		insert: "INSERT OR IGNORE INTO middlewares (id, name, type, config) VALUES (?, ?, ?, ?)",
	}
	serviceTable = templateTable{
		kind:   "service",
		insert: "INSERT OR IGNORE INTO services (id, name, type, config) VALUES (?, ?, ?, ?)",
	}
)

// insertTemplate adds a template unless a row with its id is stored or the
// operator deleted it. A template that cannot be added is reported and
// skipped, so one bad entry does not keep the others out.
func insertTemplate(db *database.DB, table templateTable, id, name, typ string, config map[string]interface{}) {
	var found int
	if db.QueryRow("SELECT 1 FROM deleted_templates WHERE id = ? AND type = ?", id, table.kind).Scan(&found) == nil {
		return
	}
	configJSON, err := json.Marshal(config)
	if err != nil {
		slog.Warn("a default template could not be encoded, so it is skipped", "template", name, "error", err)
		return
	}
	result, err := db.Exec(table.insert, id, name, typ, string(configJSON))
	if err != nil {
		slog.Warn("a default template could not be added", "kind", table.kind, "template", name, "error", err)
		return
	}
	if added, _ := result.RowsAffected(); added == 0 {
		return
	}
	slog.Debug("default template added", "kind", table.kind, "template", name)
}
