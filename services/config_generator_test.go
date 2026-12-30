package services

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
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
	if taskRunning(cg.task) {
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

	if taskRunning(cg.task) {
		t.Error("the generator should be false after Stop()")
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

		if taskRunning(cg.task) {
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

// TestConfigGeneratorWritesMTLSOptions checks the mTLS section of the written
// file: nothing while mTLS is off or has no CA path, and once it is on, the
// TLS options plus an mtls-auth middleware carrying each setting that is set.
func TestConfigGeneratorWritesMTLSOptions(t *testing.T) {
	type mtlsSection struct {
		TLS struct {
			Options map[string]map[string]interface{} `yaml:"options"`
		} `yaml:"tls"`
		HTTP struct {
			Middlewares map[string]struct {
				Plugin struct {
					MTLSWhitelist map[string]interface{} `yaml:"mtlswhitelist"`
				} `yaml:"plugin"`
			} `yaml:"middlewares"`
		} `yaml:"http"`
	}

	tests := []struct {
		name       string
		statements []string
		wantErr    string
		wantOn     bool
		wantPlugin []string
		// wantRevoked is the revoked list the middleware carries; expired
		// certificates are left out.
		wantRevoked []interface{}
	}{
		{name: "off by default"},
		{name: "on without a CA path", statements: []string{`UPDATE mtls_config SET enabled = 1, ca_cert_path = ''`}},
		{name: "no settings row", statements: []string{`DELETE FROM mtls_config`}},
		{
			name: "on with every setting",
			statements: []string{`UPDATE mtls_config SET enabled = 1, ca_cert_path = '/certs/ca.pem',
				middleware_rules = '[{"type":"header"}]', middleware_request_headers = '{"X-Cert":"[[.Cert.Subject.CommonName]]"}',
				middleware_reject_message = 'go away', middleware_refresh_interval = 60`},
			wantOn:     true,
			wantPlugin: []string{"caFiles", "refreshInterval", "rejectMessage", "requestHeaders", "rules"},
		},
		{
			name: "on with only the CA path",
			statements: []string{`UPDATE mtls_config SET enabled = 1, ca_cert_path = '/certs/ca.pem',
				middleware_rules = 'not json', middleware_request_headers = '{}',
				middleware_reject_message = '', middleware_refresh_interval = 0`},
			wantOn:     true,
			wantPlugin: []string{"caFiles"},
		},
		{
			name: "empty objects inside the global rules are left out of the file",
			statements: []string{`UPDATE mtls_config SET enabled = 1, ca_cert_path = '/certs/ca.pem',
				middleware_rules = '[{"type":"header","headers":{}},{"type":"ipRange","ranges":[]}]', middleware_request_headers = '{}',
				middleware_reject_message = '', middleware_refresh_interval = 60`},
			wantOn:     true,
			wantPlugin: []string{"caFiles", "refreshInterval", "rules"},
		},
		{
			name: "on with revoked certificates",
			statements: []string{`UPDATE mtls_config SET enabled = 1, ca_cert_path = '/certs/ca.pem'`,
				`INSERT INTO mtls_revoked (serial, name, expiry) VALUES ('99', 'phone', '2999-01-01 00:00:00')`,
				`INSERT INTO mtls_revoked (serial, name, expiry) VALUES ('100', 'old laptop', '2000-01-01 00:00:00')`},
			wantOn:      true,
			wantPlugin:  []string{"caFiles", "refreshInterval", "rejectMessage", "revokedSerials"},
			wantRevoked: []interface{}{"99"},
		},
		{
			name:       "settings table unreadable",
			statements: []string{`DROP TABLE mtls_config`},
			wantErr:    "failed to process mTLS options",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := newTestDB(t)
			for _, s := range tt.statements {
				if _, err := db.Exec(s); err != nil {
					t.Fatalf("%s: %v", s, err)
				}
			}
			confDir := t.TempDir()
			err := NewConfigGenerator(db, confDir, newTestConfigManager(t), true).generateConfig()
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("generateConfig() error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("generateConfig() error = %v", err)
			}
			written, err := os.ReadFile(filepath.Join(confDir, "resource-overrides.yml"))
			if err != nil {
				t.Fatalf("read generated config: %v", err)
			}
			var got mtlsSection
			if err := yaml.Unmarshal(written, &got); err != nil {
				t.Fatalf("unmarshal: %v\n%s", err, written)
			}
			_, hasOptions := got.TLS.Options[mtlsVerifyOption]
			mw, hasMiddleware := got.HTTP.Middlewares["mtls-auth"]
			if hasOptions != tt.wantOn || hasMiddleware != tt.wantOn {
				t.Fatalf("tls options %v, middleware %v, want both %v:\n%s", hasOptions, hasMiddleware, tt.wantOn, written)
			}
			if !tt.wantOn {
				return
			}
			// Traefik's file provider reads {} and [] as empty strings,
			// which the plugin refuses.
			if strings.Contains(string(written), "{}") || strings.Contains(string(written), "[]") {
				t.Errorf("the file holds an empty object or list:\n%s", written)
			}
			keys := slices.Sorted(maps.Keys(mw.Plugin.MTLSWhitelist))
			if !slices.Equal(keys, tt.wantPlugin) {
				t.Errorf("plugin settings = %v, want %v:\n%s", keys, tt.wantPlugin, written)
			}
			if tt.wantRevoked != nil {
				if got, _ := mw.Plugin.MTLSWhitelist["revokedSerials"].([]interface{}); !slices.Equal(got, tt.wantRevoked) {
					t.Errorf("revokedSerials = %v, want %v", got, tt.wantRevoked)
				}
			}
			if got := mw.Plugin.MTLSWhitelist["refreshInterval"]; tt.wantPlugin[len(tt.wantPlugin)-1] == "rules" && got != "60s" {
				t.Errorf("refreshInterval = %v, want 60s", got)
			}
		})
	}
}

// TestConfigGeneratorStartRewritesOnEachTick checks the loop writes the file
// once at start, rewrites it on the next tick after a change, stops when
// asked, and gives up at once when it cannot create its directory.
func TestConfigGeneratorStartRewritesOnEachTick(t *testing.T) {
	overrides := func(t *testing.T, dir string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, "resource-overrides.yml"))
		if err != nil {
			t.Fatalf("read generated config: %v", err)
		}
		return string(b)
	}

	tests := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"a change is written on the next tick", func(t *testing.T) {
			db := newTestDB(t)
			dir := filepath.Join(t.TempDir(), "conf")
			cg := NewConfigGenerator(db, dir, newTestConfigManager(t), true)
			go cg.Start(time.Minute)
			synctest.Wait()
			if strings.Contains(overrides(t, dir), "tick-headers") {
				t.Fatal("the middleware is in the file before it exists")
			}
			if _, err := db.Exec(`INSERT INTO middlewares (id, name, type, config) VALUES ('tick-headers', 'Tick', 'headers', '{}')`); err != nil {
				t.Fatalf("insert middleware: %v", err)
			}
			time.Sleep(time.Minute)
			synctest.Wait()
			if !strings.Contains(overrides(t, dir), "tick-headers") {
				t.Fatal("the next tick did not write the new middleware")
			}
			cg.Stop()
			if taskRunning(cg.task) {
				t.Error("the loop is still running after Stop()")
			}
		}},
		{"a directory that cannot be made ends the loop", func(t *testing.T) {
			blocker := filepath.Join(t.TempDir(), "file")
			if err := os.WriteFile(blocker, nil, 0o600); err != nil {
				t.Fatalf("write blocker: %v", err)
			}
			cg := NewConfigGenerator(newTestDB(t), filepath.Join(blocker, "conf"), newTestConfigManager(t), true)
			cg.Start(time.Minute)
			if taskRunning(cg.task) {
				t.Error("the loop is still running without its directory")
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, tt.run)
		})
	}
}

// TestConfigGeneratorMTLSOptionKeyExchange checks the key exchange of the
// mTLS option in the written file follows the post-quantum-only switch, as
// the proxy's does: Go's defaults with it off, post-quantum alone with it on.
func TestConfigGeneratorMTLSOptionKeyExchange(t *testing.T) {
	tests := []struct {
		name       string
		statements []string
		want       string
	}{
		{
			name: "switch off",
			want: `{"clientAuth":{"caFiles":["/certs/ca.pem"],"clientAuthType":"VerifyClientCertIfGiven"},"minVersion":"VersionTLS12","sniStrict":true}`,
		},
		{
			name:       "switch on",
			statements: []string{`UPDATE security_config SET post_quantum_only = 1 WHERE id = 1`},
			want:       `{"clientAuth":{"caFiles":["/certs/ca.pem"],"clientAuthType":"VerifyClientCertIfGiven"},"curvePreferences":["X25519MLKEM768"],"minVersion":"VersionTLS13","sniStrict":true}`,
		},
		{
			name:       "settings unreadable keeps Go's defaults",
			statements: []string{`ALTER TABLE security_config RENAME TO security_config_moved`},
			want:       `{"clientAuth":{"caFiles":["/certs/ca.pem"],"clientAuthType":"VerifyClientCertIfGiven"},"minVersion":"VersionTLS12","sniStrict":true}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := newTestDB(t)
			statements := append([]string{`UPDATE mtls_config SET enabled = 1, ca_cert_path = '/certs/ca.pem'`}, tt.statements...)
			for _, s := range statements {
				if _, err := db.Exec(s); err != nil {
					t.Fatalf("%s: %v", s, err)
				}
			}
			confDir := t.TempDir()
			if err := NewConfigGenerator(db, confDir, newTestConfigManager(t), true).generateConfig(); err != nil {
				t.Fatalf("generateConfig() error = %v", err)
			}
			written, err := os.ReadFile(filepath.Join(confDir, "resource-overrides.yml"))
			if err != nil {
				t.Fatalf("read generated config: %v", err)
			}
			var got struct {
				TLS struct {
					Options map[string]interface{} `yaml:"options"`
				} `yaml:"tls"`
			}
			if err := yaml.Unmarshal(written, &got); err != nil {
				t.Fatalf("unmarshal: %v\n%s", err, written)
			}
			raw, err := json.Marshal(got.TLS.Options[mtlsVerifyOption])
			if err != nil {
				t.Fatal(err)
			}
			if string(raw) != tt.want {
				t.Errorf("%s =\n%s\nwant\n%s", mtlsVerifyOption, raw, tt.want)
			}
		})
	}
}
