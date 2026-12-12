package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/internal/testutil"
	"gopkg.in/yaml.v3"
)

// chainRefs returns the references of a chain template's configuration.
func chainRefs(t *testing.T, config map[string]interface{}) []string {
	t.Helper()
	var refs []string
	switch list := config["middlewares"].(type) {
	case []interface{}:
		for _, entry := range list {
			ref, ok := entry.(string)
			if !ok {
				t.Fatalf("chain reference %v is not a string", entry)
			}
			refs = append(refs, ref)
		}
	case []string:
		refs = append(refs, list...)
	default:
		t.Fatalf("chain configuration %v has no middlewares list", config)
	}
	return refs
}

// TestTemplateChainsReferenceTheirOwnSet holds every chain the service ships
// to members it ships alongside, by id and without a provider suffix. A
// reference such as "mcp-auth@file" names the file provider, which serves
// nothing of this service's unless ENABLE_FILE_CONFIG is on, so the chain and
// every router it was assigned to were dropped by Traefik (#93).
func TestTemplateChainsReferenceTheirOwnSet(t *testing.T) {
	shipped, err := os.ReadFile("templates.yaml")
	if err != nil {
		t.Fatalf("read the shipped templates.yaml: %v", err)
	}
	var fromFile DefaultTemplates
	if err := yaml.Unmarshal(shipped, &fromFile); err != nil {
		t.Fatalf("parse the shipped templates.yaml: %v", err)
	}

	ids := map[string]bool{}
	for _, tmpl := range fromFile.Middlewares {
		ids[tmpl.ID] = true
	}
	chains := 0
	for _, tmpl := range fromFile.Middlewares {
		if tmpl.Type != "chain" {
			continue
		}
		chains++
		for _, ref := range chainRefs(t, tmpl.Config) {
			if strings.Contains(ref, "@") {
				t.Errorf("chain %s references %q, which names a provider; reference the member by id", tmpl.ID, ref)
				continue
			}
			if !ids[ref] {
				t.Errorf("chain %s references %q, which is not a shipped template", tmpl.ID, ref)
			}
		}
	}
	if chains < 2 {
		t.Fatalf("found %d chain templates, want both shipped chains; the check would pass vacuously", chains)
	}
}

// TestLoadDefaultTemplatesRepairsShippedChains covers a database written by
// an earlier release, which stored the shipped chains with references to the
// file provider. A row still holding exactly that configuration was never
// edited, so it is brought up to date; any other row is the operator's.
func TestLoadDefaultTemplatesRepairsShippedChains(t *testing.T) {
	const (
		oldMCP      = `{"middlewares":["mcp-cors-headers@file","mcp-redirect-regex@file","mcp-auth@file"]}`
		newMCP      = `{"middlewares":["mcp-cors-headers","mcp-redirect-regex","mcp-auth"]}`
		oldSecurity = `{"middlewares":["rate-limit@file","ip-whitelist@file"]}`
		newSecurity = `{"middlewares":["rate-limit","ip-allowlist"]}`
		edited      = `{"middlewares":["mcp-cors-headers@file","mcp-auth@file"]}`
	)
	tests := []struct {
		name     string
		id       string
		typ      string
		stored   string
		want     string
		wantName string
	}{
		{"unedited MCP chain is repaired", "mcp-security-chain", "chain", oldMCP, newMCP, "MCP Security Chain"},
		{"unedited security chain is repaired", "security-chain", "chain", oldSecurity, newSecurity, "Security Chain"},
		{"security chain inserted from an old templates file is repaired", "security-chain", "chain",
			`{"middlewares":["rate-limit","ip-whitelist"]}`, newSecurity, "Security Chain"},
		{"same configuration written in another key order and spacing", "mcp-security-chain", "chain",
			"{ \"middlewares\" : [\"mcp-cors-headers@file\", \"mcp-redirect-regex@file\", \"mcp-auth@file\"] }", newMCP, "MCP Security Chain"},
		{"edited chain is left alone", "mcp-security-chain", "chain", edited, edited, "MCP Security Chain"},
		{"chain with an extra setting is left alone", "security-chain", "chain",
			`{"middlewares":["rate-limit@file","ip-whitelist@file"],"note":"mine"}`,
			`{"middlewares":["rate-limit@file","ip-whitelist@file"],"note":"mine"}`, "Security Chain"},
		{"row of another type under the id is left alone", "security-chain", "headers", oldSecurity, oldSecurity, "Security Chain"},
		{"row that is not valid JSON is left alone", "security-chain", "chain", `{"middlewares":`, `{"middlewares":`, "Security Chain"},
		{"unedited compress template is repaired", "compress", "compress",
			`{"encodings":["gzip","br"],"excludedContentTypes":["text/event-stream"],"includedContentTypes":["text/html","text/plain","application/json"],"minResponseBodyBytes":1024}`,
			`{"includedContentTypes":["text/html","text/plain","application/json"],"minResponseBodyBytes":1024}`, "Compress Response"},
		{"edited compress template is left alone", "compress", "compress",
			`{"excludedContentTypes":["text/event-stream"],"includedContentTypes":["text/html"]}`,
			`{"excludedContentTypes":["text/event-stream"],"includedContentTypes":["text/html"]}`, "Compress Response"},
		{"unedited in-flight limiter is repaired", "in-flight-req", "inFlightReq",
			`{"amount":10,"sourceCriterion":{"ipStrategy":{"depth":2,"excludedIPs":["127.0.0.1/32"]},"requestHost":true}}`,
			`{"amount":10,"sourceCriterion":{"ipStrategy":{"depth":2,"excludedIPs":["127.0.0.1/32"]}}}`, "In-Flight Request Limiter"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := testutil.NewTempDB(t)
			if _, err := db.Exec(`INSERT INTO middlewares (id, name, type, config) VALUES (?, ?, ?, ?)`,
				tt.id, tt.wantName, tt.typ, tt.stored); err != nil {
				t.Fatalf("insert stored row: %v", err)
			}

			for pass := 1; pass <= 2; pass++ {
				if err := LoadDefaultTemplates(db, "config"); err != nil {
					t.Fatalf("pass %d: LoadDefaultTemplates() error = %v", pass, err)
				}
				var got, gotName string
				if err := db.QueryRow(`SELECT config, name FROM middlewares WHERE id = ?`, tt.id).Scan(&got, &gotName); err != nil {
					t.Fatalf("pass %d: read row: %v", pass, err)
				}
				if !sameJSON(got, tt.want) {
					t.Errorf("pass %d: config = %s, want %s", pass, got, tt.want)
				}
				if gotName != tt.wantName {
					t.Errorf("pass %d: name = %q, want %q", pass, gotName, tt.wantName)
				}
			}
		})
	}
}

// TestLoadDefaultTemplatesRepairsRowsItJustInserted covers a configuration
// directory that still holds the templates file an earlier release wrote. Its
// chains are inserted as written, so the repair has to run after the insert
// for a fresh database to start with working chains.
func TestLoadDefaultTemplatesRepairsRowsItJustInserted(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "config"), 0o755); err != nil {
		t.Fatalf("make config dir: %v", err)
	}
	old := `middlewares:
  - id: mcp-security-chain
    name: MCP Security Chain
    type: chain
    config:
      middlewares:
        - "mcp-cors-headers@file"
        - "mcp-redirect-regex@file"
        - "mcp-auth@file"
`
	if err := os.WriteFile(filepath.Join(dir, "config", "templates.yaml"), []byte(old), 0o600); err != nil {
		t.Fatalf("write old templates file: %v", err)
	}
	db := testutil.NewTempDB(t)
	t.Chdir(dir)
	if err := LoadDefaultTemplates(db, "config"); err != nil {
		t.Fatalf("LoadDefaultTemplates() error = %v", err)
	}
	var got string
	if err := db.QueryRow(`SELECT config FROM middlewares WHERE id = 'mcp-security-chain'`).Scan(&got); err != nil {
		t.Fatalf("read chain: %v", err)
	}
	want := `{"middlewares":["mcp-cors-headers","mcp-redirect-regex","mcp-auth"]}`
	if !sameJSON(got, want) {
		t.Errorf("config = %s, want %s", got, want)
	}
}

// TestRepairShippedTemplatesReportsReadFailures checks that a database the
// repair cannot read is reported rather than skipped.
func TestRepairShippedTemplatesReportsReadFailures(t *testing.T) {
	db := testutil.NewTempDB(t)
	if _, err := db.Exec(`ALTER TABLE middlewares RENAME TO middlewares_gone`); err != nil {
		t.Fatalf("rename table: %v", err)
	}
	if err := repairShippedTemplates(db); err == nil {
		t.Fatal("repairShippedTemplates() error = nil, want the read failure")
	}
	if err := LoadDefaultTemplates(db, "config"); err == nil {
		t.Fatal("LoadDefaultTemplates() error = nil, want the read failure")
	}
}

// sameJSON reports whether two JSON documents decode to the same value. A
// document that does not decode is compared as text.
func sameJSON(a, b string) bool {
	var va, vb interface{}
	if json.Unmarshal([]byte(a), &va) != nil || json.Unmarshal([]byte(b), &vb) != nil {
		return a == b
	}
	return reflect.DeepEqual(va, vb)
}

// TestRepairedTemplatesMatchAFreshInstall holds each repair to the shipped
// template: a repaired row ends up as a new install stores it, and the broken
// form is not what a new install stores.
func TestRepairedTemplatesMatchAFreshInstall(t *testing.T) {
	db := testutil.NewTempDB(t)
	if err := LoadDefaultTemplates(db, "config"); err != nil {
		t.Fatalf("LoadDefaultTemplates() error = %v", err)
	}
	for _, repair := range shippedTemplateRepairs {
		t.Run(repair.id, func(t *testing.T) {
			var typ, stored string
			if err := db.QueryRow(`SELECT type, config FROM middlewares WHERE id = ?`, repair.id).Scan(&typ, &stored); err != nil {
				t.Fatalf("read the fresh %s: %v", repair.id, err)
			}
			if typ != repair.typ {
				t.Errorf("type = %s, want %s", typ, repair.typ)
			}
			if !sameJSON(stored, repair.fixed) {
				t.Errorf("fresh install stores %s, repair writes %s", stored, repair.fixed)
			}
			if matchesAny(stored, repair.broken) {
				t.Errorf("fresh install stores the broken form %s", stored)
			}
			if repair.reason == "" {
				t.Error("the repair gives no reason for its log line")
			}
		})
	}
}

// TestAReleaseFourTemplatesFileIsRepaired loads the templates file release
// 4.5.0 wrote into the config folder. Every template it shipped broken is
// stored in its working form.
func TestAReleaseFourTemplatesFileIsRepaired(t *testing.T) {
	old := `middlewares:
  - id: compress
    name: Compress Response
    type: compress
    config:
      excludedContentTypes:
        - text/event-stream
      includedContentTypes:
        - text/html
        - text/plain
        - application/json
      minResponseBodyBytes: 1024
      encodings:
        - gzip
        - br
  - id: in-flight-req
    name: In-Flight Request Limiter
    type: inFlightReq
    config:
      amount: 10
      sourceCriterion:
        ipStrategy:
          depth: 2
          excludedIPs:
            - "127.0.0.1/32"
        requestHost: true  # Added this option shown in the examples
`
	db := testutil.NewTempDB(t)
	t.Chdir(t.TempDir())
	if err := EnsureConfigDirectory("config"); err != nil {
		t.Fatalf("make config folder: %v", err)
	}
	if err := os.WriteFile(filepath.Join("config", "templates.yaml"), []byte(old), 0o600); err != nil {
		t.Fatalf("write the 4.5.0 file: %v", err)
	}
	if err := LoadDefaultTemplates(db, "config"); err != nil {
		t.Fatalf("LoadDefaultTemplates() error = %v", err)
	}
	for _, repair := range shippedTemplateRepairs {
		if repair.id != "compress" && repair.id != "in-flight-req" {
			continue
		}
		var stored string
		if err := db.QueryRow(`SELECT config FROM middlewares WHERE id = ?`, repair.id).Scan(&stored); err != nil {
			t.Fatalf("read %s: %v", repair.id, err)
		}
		if !sameJSON(stored, repair.fixed) {
			t.Errorf("%s = %s, want %s", repair.id, stored, repair.fixed)
		}
	}
}
