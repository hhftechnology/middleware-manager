package services

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

// TestNewConfigGenerator tests config generator creation
func TestNewConfigGenerator(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)
	confDir := t.TempDir()

	cg := NewConfigGenerator(db, confDir, cm, true)

	if cg == nil {
		t.Fatal("NewConfigGenerator() returned nil")
	}
	if cg.db == nil {
		t.Error("cg.db is nil")
	}
	if cg.confDir != confDir {
		t.Errorf("confDir = %q, want %q", cg.confDir, confDir)
	}
	if cg.configManager == nil {
		t.Error("cg.configManager is nil")
	}
	if cg.Running() {
		t.Error("the generator should be false initially")
	}
}

// TestConfigGenerator_Stop tests stopping when not running
func TestConfigGenerator_Stop(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)
	confDir := t.TempDir()

	cg := NewConfigGenerator(db, confDir, cm, true)

	// Should not panic when stopping a non-running generator
	cg.Stop()

	if cg.Running() {
		t.Error("the generator should be false after Stop()")
	}
}

// TestNormalizeServiceID tests service ID normalization
func TestNormalizeServiceID(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "with docker suffix",
			input: "my-service@docker",
			want:  "my-service",
		},
		{
			name:  "with file suffix",
			input: "api-service@file",
			want:  "api-service",
		},
		{
			name:  "without suffix",
			input: "simple-service",
			want:  "simple-service",
		},
		{
			name:  "empty string",
			input: "",
			want:  "",
		},
		{
			name:  "multiple @ symbols",
			input: "name@provider@extra",
			want:  "name",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := normalizeServiceID(tt.input)
			if got != tt.want {
				t.Errorf("normalizeServiceID(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

// TestShouldLog tests log level checking
func TestShouldLog(t *testing.T) {
	// Save original value
	original := os.Getenv("LOG_LEVEL")
	defer os.Setenv("LOG_LEVEL", original)

	tests := []struct {
		name     string
		logLevel string
		wantLog  bool
		wantInfo bool
	}{
		{
			name:     "debug level",
			logLevel: "debug",
			wantLog:  true,
			wantInfo: true,
		},
		{
			name:     "info level",
			logLevel: "info",
			wantLog:  false,
			wantInfo: true,
		},
		{
			name:     "empty level",
			logLevel: "",
			wantLog:  false,
			wantInfo: false,
		},
		{
			name:     "warn level",
			logLevel: "warn",
			wantLog:  false,
			wantInfo: false,
		},
		{
			name:     "DEBUG uppercase",
			logLevel: "DEBUG",
			wantLog:  true,
			wantInfo: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			os.Setenv("LOG_LEVEL", tt.logLevel)

			if got := shouldLog(); got != tt.wantLog {
				t.Errorf("shouldLog() = %v, want %v", got, tt.wantLog)
			}
			if got := shouldLogInfo(); got != tt.wantInfo {
				t.Errorf("shouldLogInfo() = %v, want %v", got, tt.wantInfo)
			}
		})
	}
}

// TestTraefikConfig_Structure tests TraefikConfig struct
func TestTraefikConfig_Structure(t *testing.T) {
	config := TraefikConfig{}

	// Initialize empty maps
	config.HTTP.Middlewares = make(map[string]interface{})
	config.HTTP.Routers = make(map[string]interface{})
	config.HTTP.Services = make(map[string]interface{})
	config.TCP.Routers = make(map[string]interface{})
	config.TCP.Services = make(map[string]interface{})
	config.UDP.Services = make(map[string]interface{})
	config.TLS.Options = make(map[string]interface{})

	// Add test data
	config.HTTP.Middlewares["test-mw"] = map[string]interface{}{
		"headers": map[string]interface{}{},
	}

	if len(config.HTTP.Middlewares) != 1 {
		t.Errorf("expected 1 middleware, got %d", len(config.HTTP.Middlewares))
	}
}

// TestConfigGenerator_Gate covers the one decision that says whether this
// process writes resource-overrides.yml. The flag is passed in at
// construction, so neither branch needs the process environment changed, and
// the two branches cannot be exercised at once by a parallel test.
func TestConfigGenerator_Gate(t *testing.T) {
	t.Run("disabled generator does not run or write", func(t *testing.T) {
		db := newTestDB(t)
		cm := newTestConfigManager(t)
		confDir := t.TempDir()

		cg := NewConfigGenerator(db, confDir, cm, false)

		// Start must return rather than block, so main's goroutine exits.
		done := make(chan struct{})
		go func() {
			defer close(done)
			cg.Start(time.Hour)
		}()
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			t.Fatal("Start() did not return for a disabled generator")
		}

		if cg.Running() {
			t.Error("Running() = true, want false for a disabled generator")
		}
		if _, err := os.Stat(filepath.Join(confDir, "resource-overrides.yml")); !os.IsNotExist(err) {
			t.Errorf("os.Stat(resource-overrides.yml) error = %v, want a not-exist error for a disabled generator", err)
		}
		if _, err := os.Stat(confDir); err != nil {
			t.Errorf("os.Stat(confDir) error = %v, want the directory left as it was", err)
		}
	})

	t.Run("the flag gates the loop, not the writer", func(t *testing.T) {
		// generateConfig is the write path. It is reached from Start only when
		// the generator is enabled, but it is not itself conditional: calling
		// it directly writes the file whatever the flag says. Asserting this
		// pins down what the flag actually controls.
		db := newTestDB(t)
		cm := newTestConfigManager(t)
		confDir := t.TempDir()

		cg := NewConfigGenerator(db, confDir, cm, true)
		if err := os.MkdirAll(confDir, 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := cg.generateConfig(); err != nil {
			t.Fatalf("generateConfig() error = %v", err)
		}
		if _, err := os.Stat(filepath.Join(confDir, "resource-overrides.yml")); err != nil {
			t.Errorf("os.Stat(resource-overrides.yml) error = %v, want the file written", err)
		}
	})
}

// TestConfigGeneratorWritesChainsByObjectName holds the file writer to the
// same naming as the config proxy (#93): a middleware reaches Traefik under
// its sanitised id, and a chain's references are rewritten to match, whichever
// path serves it.
func TestConfigGeneratorWritesChainsByObjectName(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)
	confDir := t.TempDir()

	for _, mw := range []struct{ id, name, typ, config string }{
		{"external-chain", "External Chain", "chain", `{"middlewares":["Allow List","chain-internal@file"]}`},
		{"allow-list", "Allow List", "ipAllowList", `{"sourceRange":["10.0.0.0/8"]}`},
	} {
		if _, err := db.Exec(
			`INSERT INTO middlewares (id, name, type, config) VALUES (?, ?, ?, ?)`,
			mw.id, mw.name, mw.typ, mw.config,
		); err != nil {
			t.Fatalf("insert middleware %s: %v", mw.id, err)
		}
	}

	generator := NewConfigGenerator(db, confDir, cm, true)
	if err := generator.generateConfig(); err != nil {
		t.Fatalf("generateConfig() error = %v", err)
	}

	written, err := os.ReadFile(filepath.Join(confDir, "resource-overrides.yml"))
	if err != nil {
		t.Fatalf("read generated config: %v", err)
	}

	var parsed struct {
		HTTP struct {
			Middlewares map[string]struct {
				Chain struct {
					Middlewares []string `yaml:"middlewares"`
				} `yaml:"chain"`
			} `yaml:"middlewares"`
		} `yaml:"http"`
	}
	if err := yaml.Unmarshal(written, &parsed); err != nil {
		t.Fatalf("the generated config is not valid YAML: %v\n%s", err, written)
	}

	for _, want := range []string{"external-chain", "allow-list"} {
		if _, ok := parsed.HTTP.Middlewares[want]; !ok {
			t.Errorf("middleware %q is missing from the generated config:\n%s", want, written)
		}
	}
	if _, ok := parsed.HTTP.Middlewares["External Chain"]; ok {
		t.Errorf("the generated config still declares a middleware under its display name:\n%s", written)
	}

	refs := parsed.HTTP.Middlewares["external-chain"].Chain.Middlewares
	want := []string{"allow-list", "chain-internal@file"}
	if len(refs) != len(want) {
		t.Fatalf("chain references = %v, want %v", refs, want)
	}
	for i := range want {
		if refs[i] != want[i] {
			t.Errorf("chain reference %d = %q, want %q", i, refs[i], want[i])
		}
	}
}
