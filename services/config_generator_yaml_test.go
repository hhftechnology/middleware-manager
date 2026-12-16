package services

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/internal/testutil/faultdb"
	"gopkg.in/yaml.v3"
)

// TestConfigFileKeepsEveryValueItsType writes middlewares whose settings came
// back from the database as JSON, where every number is a float, and reads the
// file the way Traefik's file provider would. A whole number has to stay a
// whole number: Traefik reads stsSeconds or a rate limit's average as an
// integer and refuses a value written as 3.1536e+07.
func TestConfigFileKeepsEveryValueItsType(t *testing.T) {
	db := newTestDB(t)
	confDir := t.TempDir()
	for _, mw := range []struct{ id, typ, config string }{
		{"secure-headers", "headers", `{"stsSeconds":31536000,"customResponseHeaders":{"Server":"","X-Powered-By":""},"customRequestHeaders":{"X-Build":"12345678"}}`},
		{"rate", "rateLimit", `{"average":100000,"burst":50,"period":"1s"}`},
		{"retry", "retry", `{"attempts":3,"initialInterval":"100ms"}`},
		{"buffer", "buffering", `{"maxRequestBodyBytes":10485760,"retryExpression":"IsNetworkError() && Attempts() < 2"}`},
		{"ratio", "plugin", `{"sample":{"ratio":0.25,"limit":1e21,"window":2500000}}`},
		{"words", "plugin", `{"sample":{"label":"true","mode":"on","answer":"yes","none":"null","size":"1e3","mask":"0700","blank":""}}`},
	} {
		if _, err := db.Exec(`INSERT INTO middlewares (id, name, type, config) VALUES (?, ?, ?, ?)`, mw.id, mw.id, mw.typ, mw.config); err != nil {
			t.Fatal(err)
		}
	}

	generator := NewConfigGenerator(db, confDir, newTestConfigManager(t), true)
	if err := generator.generateConfig(); err != nil {
		t.Fatalf("generateConfig() error = %v", err)
	}
	written, err := os.ReadFile(filepath.Join(confDir, "resource-overrides.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		HTTP struct {
			Middlewares map[string]map[string]map[string]interface{} `yaml:"middlewares"`
		} `yaml:"http"`
	}
	if err := yaml.Unmarshal(written, &file); err != nil {
		t.Fatalf("the file is not valid YAML: %v\n%s", err, written)
	}

	tests := []struct {
		middleware, kind string
		path             []string
		want             interface{}
	}{
		{"secure-headers", "headers", []string{"stsSeconds"}, 31536000},
		{"secure-headers", "headers", []string{"customResponseHeaders", "Server"}, ""},
		{"secure-headers", "headers", []string{"customResponseHeaders", "X-Powered-By"}, ""},
		{"secure-headers", "headers", []string{"customRequestHeaders", "X-Build"}, "12345678"},
		{"rate", "rateLimit", []string{"average"}, 100000},
		{"rate", "rateLimit", []string{"burst"}, 50},
		{"rate", "rateLimit", []string{"period"}, "1s"},
		{"retry", "retry", []string{"attempts"}, 3},
		{"buffer", "buffering", []string{"maxRequestBodyBytes"}, 10485760},
		{"buffer", "buffering", []string{"retryExpression"}, "IsNetworkError() && Attempts() < 2"},
		{"ratio", "plugin", []string{"sample", "ratio"}, 0.25},
		{"ratio", "plugin", []string{"sample", "limit"}, 1e21},
		{"ratio", "plugin", []string{"sample", "window"}, 2500000},
		{"words", "plugin", []string{"sample", "label"}, "true"},
		{"words", "plugin", []string{"sample", "mode"}, "on"},
		{"words", "plugin", []string{"sample", "answer"}, "yes"},
		{"words", "plugin", []string{"sample", "none"}, "null"},
		{"words", "plugin", []string{"sample", "size"}, "1e3"},
		{"words", "plugin", []string{"sample", "mask"}, "0700"},
		{"words", "plugin", []string{"sample", "blank"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.middleware+"/"+strings.Join(tt.path, "."), func(t *testing.T) {
			var value interface{} = file.HTTP.Middlewares[tt.middleware][tt.kind]
			for _, key := range tt.path {
				section, ok := value.(map[string]interface{})
				if !ok {
					t.Fatalf("no section above %q in:\n%s", key, written)
				}
				value = section[key]
			}
			if value != tt.want {
				t.Fatalf("value = %#v, want %#v in:\n%s", value, tt.want, written)
			}
		})
	}
}

func TestWholeNumber(t *testing.T) {
	tests := []struct {
		value  string
		want   string
		wantOK bool
	}{
		{"3.1536e+07", "31536000", true},
		{"-2e3", "-2000", true},
		{"42", "42", true},
		{"0.25", "", false},
		{"9.223372036854775808e+18", "", false},
		{"9.223372036854774784e+18", "9223372036854774784", true},
		{"1e19", "", false},
		{"-1e19", "", false},
		{".inf", "", false},
		{".nan", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			got, ok := wholeNumber(tt.value)
			if got != tt.want || ok != tt.wantOK {
				t.Fatalf("wholeNumber(%q) = %q, %v; want %q, %v", tt.value, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestWholeNumbersAcceptNoNode(t *testing.T) {
	writeWholeNumbersAsIntegers(nil)
}

// TestConfigFilePassFailures runs a pass that cannot finish, then one that
// can. A failed pass must leave the file as it was and must not be mistaken
// for a written one: the next pass writes the file even though the
// configuration has not changed since.
func TestConfigFilePassFailures(t *testing.T) {
	tests := []struct {
		name    string
		breakIt func(t *testing.T, g *ConfigGenerator)
		wantErr string
	}{
		{"middlewares unreadable", func(t *testing.T, g *ConfigGenerator) {
			faulty, faults := faultdb.Wrap(t, g.db)
			faults.BreakRows("SELECT id, name, type, config FROM middlewares", 0)
			g.db = faulty
		}, "failed to process middlewares"},
		{"mTLS settings unreadable", func(t *testing.T, g *ConfigGenerator) {
			faulty, faults := faultdb.Wrap(t, g.db)
			faults.BreakRows("FROM mtls_config WHERE id = 1", 0)
			g.db = faulty
		}, "failed to process mTLS options"},
		{"folder cannot be written", func(t *testing.T, g *ConfigGenerator) {
			// A file where the folder should be refuses every write into it,
			// for root as for anyone else.
			blocked := filepath.Join(t.TempDir(), "not-a-folder")
			if err := os.WriteFile(blocked, nil, 0o644); err != nil {
				t.Fatal(err)
			}
			g.confDir = blocked
		}, "failed to write config to file"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := newTestDB(t)
			confDir := t.TempDir()
			if _, err := db.Exec(`INSERT INTO middlewares (id, name, type, config) VALUES ('a', 'a', 'headers', '{"stsSeconds":60}')`); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(confDir, "resource-overrides.yml")

			generator := NewConfigGenerator(db, confDir, newTestConfigManager(t), true)
			tt.breakIt(t, generator)
			if err := generator.generateConfig(); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("generateConfig() error = %v, want %q", err, tt.wantErr)
			}
			if _, err := os.Stat(file); !os.IsNotExist(err) {
				t.Fatalf("a failed pass left a file behind (stat error %v)", err)
			}

			generator.db, generator.confDir = db, confDir
			if err := generator.generateConfig(); err != nil {
				t.Fatalf("the next pass failed too: %v", err)
			}
			written, err := os.ReadFile(file)
			if err != nil || !strings.Contains(string(written), "stsSeconds: 60") {
				t.Fatalf("the next pass wrote %q, %v; want the middleware", written, err)
			}
		})
	}
}

// TestConfigFileIsWrittenOnlyWhenItChanges runs passes over the same
// configuration and then over a changed one. A pass that would write what the
// file already holds leaves it alone and does not report a change.
func TestConfigFileIsWrittenOnlyWhenItChanges(t *testing.T) {
	db := newTestDB(t)
	if _, err := db.Exec(`INSERT INTO middlewares (id, name, type, config) VALUES ('rate', 'rate', 'rateLimit', '{"average":10}')`); err != nil {
		t.Fatal(err)
	}
	generator := NewConfigGenerator(db, t.TempDir(), newTestConfigManager(t), true)
	logs := captureLogs(t)
	changes := func() int {
		return strings.Count(logs.String(), "the configuration file changed")
	}

	for pass := 1; pass <= 3; pass++ {
		if err := generator.generateConfig(); err != nil {
			t.Fatalf("pass %d: %v", pass, err)
		}
	}
	if got := changes(); got != 1 {
		t.Fatalf("three passes over one configuration reported %d changes, want 1", got)
	}

	if _, err := db.Exec(`UPDATE middlewares SET config = '{"average":20}' WHERE id = 'rate'`); err != nil {
		t.Fatal(err)
	}
	if err := generator.generateConfig(); err != nil {
		t.Fatal(err)
	}
	if got := changes(); got != 2 {
		t.Fatalf("a changed configuration reported %d changes in all, want 2", got)
	}
}
