package config

import (
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/internal/testutil"
	"gopkg.in/yaml.v3"
)

// shippedIDs returns the template ids of a templates file in this package,
// under its list key, read before a test changes directory.
func shippedIDs(t *testing.T, name, key string) []string {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	var doc map[string][]struct {
		ID string `yaml:"id"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	var ids []string
	for _, entry := range doc[key] {
		ids = append(ids, entry.ID)
	}
	sort.Strings(ids)
	if len(ids) == 0 {
		t.Fatalf("%s lists no %s; the check would pass vacuously", name, key)
	}
	return ids
}

// storedIDs returns the ids stored in a table, sorted.
func storedIDs(t *testing.T, db *database.DB, table string) []string {
	t.Helper()
	rows, err := db.Query("SELECT id FROM " + table + " ORDER BY id")
	if err != nil {
		t.Fatalf("read %s: %v", table, err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan %s: %v", table, err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate %s: %v", table, err)
	}
	return ids
}

func sameIDs(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestAnEmptyConfigFolderGetsTheShippedTemplates covers a configuration
// folder mounted over the image's own, as the README's compose file does. The
// files written into it, and the templates a fresh database starts with, are
// the shipped files, not a second list kept in code that had drifted from
// them.
func TestAnEmptyConfigFolderGetsTheShippedTemplates(t *testing.T) {
	files := []struct {
		name, key, table string
		save             func(string) error
		load             func(*database.DB, string) error
	}{
		{"templates.yaml", "middlewares", "middlewares", SaveTemplateFile, LoadDefaultTemplates},
		{"templates_services.yaml", "services", "services", SaveTemplateServicesFile, LoadDefaultServiceTemplates},
	}
	for _, file := range files {
		t.Run(file.name, func(t *testing.T) {
			want := shippedIDs(t, file.name, file.key)
			shipped, err := os.ReadFile(file.name)
			if err != nil {
				t.Fatalf("read %s: %v", file.name, err)
			}
			db := testutil.NewTempDB(t)
			t.Chdir(t.TempDir())
			if err := EnsureConfigDirectory("config"); err != nil {
				t.Fatalf("make config folder: %v", err)
			}
			if err := file.save("config"); err != nil {
				t.Fatalf("save: %v", err)
			}
			written, err := os.ReadFile(filepath.Join("config", file.name))
			if err != nil {
				t.Fatalf("read written file: %v", err)
			}
			if string(written) != string(shipped) {
				t.Errorf("the written %s differs from the shipped file", file.name)
			}
			if err := file.load(db, "config"); err != nil {
				t.Fatalf("load: %v", err)
			}
			if got := storedIDs(t, db, file.table); !sameIDs(got, want) {
				t.Errorf("stored %v,\nwant the shipped %v", got, want)
			}
		})
	}
}

// TestAnOlderTemplatesFileStillGetsNewTemplates covers a configuration folder
// that holds a templates file an earlier release wrote. Its own entries are
// kept as the operator left them, and templates shipped since are added too.
func TestAnOlderTemplatesFileStillGetsNewTemplates(t *testing.T) {
	want := shippedIDs(t, "templates.yaml", "middlewares")
	db := testutil.NewTempDB(t)
	t.Chdir(t.TempDir())
	if err := EnsureConfigDirectory("config"); err != nil {
		t.Fatalf("make config folder: %v", err)
	}
	old := `middlewares:
  - id: rate-limit
    name: Rate Limit
    type: rateLimit
    config:
      average: 7
`
	if err := os.WriteFile(filepath.Join("config", "templates.yaml"), []byte(old), 0o600); err != nil {
		t.Fatalf("write older file: %v", err)
	}
	if err := LoadDefaultTemplates(db, "config"); err != nil {
		t.Fatalf("load: %v", err)
	}
	if got := storedIDs(t, db, "middlewares"); !sameIDs(got, want) {
		t.Errorf("stored %v,\nwant the shipped %v", got, want)
	}
	var config string
	if err := db.QueryRow(`SELECT config FROM middlewares WHERE id = 'rate-limit'`).Scan(&config); err != nil {
		t.Fatalf("read rate-limit: %v", err)
	}
	if !sameJSON(config, `{"average":7}`) {
		t.Errorf("rate-limit = %s, want the operator's own {\"average\":7}", config)
	}
	var name, kind string
	if err := db.QueryRow(`SELECT name, type, config FROM middlewares WHERE id = 'anubis'`).Scan(&name, &kind, &config); err != nil {
		t.Fatalf("read Anubis template: %v", err)
	}
	if name != "Anubis" || kind != "forwardAuth" ||
		!sameJSON(config, `{"address":"http://anubis:8080/.within.website/x/cmd/anubis/api/check","trustForwardHeader":false}`) {
		t.Errorf("Anubis template = %q, %q, %s; want native ForwardAuth with the internal check URL and untrusted client headers", name, kind, config)
	}
}

// TestAnUnreadableTemplatesFileStillGetsTheShippedTemplates checks that a
// templates file the operator broke does not leave a fresh database without
// any template.
func TestAnUnreadableTemplatesFileStillGetsTheShippedTemplates(t *testing.T) {
	files := []struct {
		name, key, table string
		load             func(*database.DB, string) error
	}{
		{"templates.yaml", "middlewares", "middlewares", LoadDefaultTemplates},
		{"templates_services.yaml", "services", "services", LoadDefaultServiceTemplates},
	}
	for _, file := range files {
		t.Run(file.name, func(t *testing.T) {
			want := shippedIDs(t, file.name, file.key)
			db := testutil.NewTempDB(t)
			t.Chdir(t.TempDir())
			if err := EnsureConfigDirectory("config"); err != nil {
				t.Fatalf("make config folder: %v", err)
			}
			if err := os.WriteFile(filepath.Join("config", file.name), []byte("{ not yaml"), 0o600); err != nil {
				t.Fatalf("write broken file: %v", err)
			}
			if err := file.load(db, "config"); err != nil {
				t.Fatalf("load: %v", err)
			}
			if got := storedIDs(t, db, file.table); !sameIDs(got, want) {
				t.Errorf("stored %v,\nwant the shipped %v", got, want)
			}
		})
		t.Run(file.name+" that is a folder", func(t *testing.T) {
			want := shippedIDs(t, file.name, file.key)
			db := testutil.NewTempDB(t)
			t.Chdir(t.TempDir())
			if err := EnsureConfigDirectory(filepath.Join("config", file.name)); err != nil {
				t.Fatalf("make a folder in the file's place: %v", err)
			}
			if err := file.load(db, "config"); err != nil {
				t.Fatalf("load: %v", err)
			}
			if got := storedIDs(t, db, file.table); !sameIDs(got, want) {
				t.Errorf("stored %v,\nwant the shipped %v", got, want)
			}
		})
	}
}

// TestShippedTemplatesRespectTheOperator checks what a load leaves alone: a
// template the operator deleted is not added again, a stored row keeps the
// operator's version, and a templates file in the config folder is not
// overwritten.
func TestShippedTemplatesRespectTheOperator(t *testing.T) {
	kinds := []struct {
		file, table, kind, id string
		save                  func(string) error
		load                  func(*database.DB, string) error
	}{
		{"templates.yaml", "middlewares", "middleware", "basic-auth", SaveTemplateFile, LoadDefaultTemplates},
		{"templates_services.yaml", "services", "service", "simple-http", SaveTemplateServicesFile, LoadDefaultServiceTemplates},
	}
	for _, k := range kinds {
		t.Run(k.file+" deleted template", func(t *testing.T) {
			db := testutil.NewTempDB(t)
			if _, err := db.Exec(`INSERT INTO deleted_templates (id, type) VALUES (?, ?)`, k.id, k.kind); err != nil {
				t.Fatalf("mark deleted: %v", err)
			}
			if err := k.load(db, "config"); err != nil {
				t.Fatalf("load: %v", err)
			}
			var n int
			if err := db.QueryRow("SELECT COUNT(*) FROM "+k.table+" WHERE id = ?", k.id).Scan(&n); err != nil {
				t.Fatalf("count: %v", err)
			}
			if n != 0 {
				t.Errorf("the deleted template %s was added again", k.id)
			}
		})
		t.Run(k.file+" stored row", func(t *testing.T) {
			db := testutil.NewTempDB(t)
			if _, err := db.Exec("INSERT INTO "+k.table+" (id, name, type, config) VALUES (?, 'Mine', 'mine', '{\"mine\":true}')", k.id); err != nil {
				t.Fatalf("store row: %v", err)
			}
			if err := k.load(db, "config"); err != nil {
				t.Fatalf("load: %v", err)
			}
			var name, config string
			if err := db.QueryRow("SELECT name, config FROM "+k.table+" WHERE id = ?", k.id).Scan(&name, &config); err != nil {
				t.Fatalf("read row: %v", err)
			}
			if name != "Mine" || config != `{"mine":true}` {
				t.Errorf("row = %s %s, want the operator's Mine {\"mine\":true}", name, config)
			}
		})
		t.Run(k.file+" operator's file", func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, k.file)
			if err := os.WriteFile(path, []byte("# mine\n"), 0o600); err != nil {
				t.Fatalf("write operator's file: %v", err)
			}
			if err := k.save(dir); err != nil {
				t.Fatalf("save: %v", err)
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != "# mine\n" {
				t.Errorf("operator's file = %q, %v; want it left as written", got, err)
			}
		})
	}
}

// TestATemplateThatCannotBeStoredIsSkipped covers entries in the operator's
// file that cannot be stored: one whose configuration has no JSON form and one
// the database refuses. The other templates are still added.
func TestATemplateThatCannotBeStoredIsSkipped(t *testing.T) {
	want := shippedIDs(t, "templates.yaml", "middlewares")
	db := testutil.NewTempDB(t)
	t.Chdir(t.TempDir())
	if err := EnsureConfigDirectory("config"); err != nil {
		t.Fatalf("make config folder: %v", err)
	}
	file := `middlewares:
  - id: not-a-number
    name: Not A Number
    type: rateLimit
    config:
      average: .nan
  - id: no-type
    name: No Type
    type: null
    config: {}
`
	if err := os.WriteFile(filepath.Join("config", "templates.yaml"), []byte(file), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}
	if _, err := db.Exec(`CREATE TRIGGER refuse_no_type BEFORE INSERT ON middlewares WHEN NEW.id = 'no-type' BEGIN SELECT RAISE(ABORT, 'refused'); END`); err != nil {
		t.Fatalf("add trigger: %v", err)
	}
	if err := LoadDefaultTemplates(db, "config"); err != nil {
		t.Fatalf("load: %v", err)
	}
	if got := storedIDs(t, db, "middlewares"); !sameIDs(got, want) {
		t.Errorf("stored %v,\nwant only the shipped %v", got, want)
	}
}
