package services

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestTheFileKeepsABundleWithItsOwnRevocations deletes the authority and its
// revocations between the read of the settings and the read of the revoked
// serials. Both reads come from one snapshot, so the file still pairs the old
// bundle with the old revocations rather than keeping the old bundle with
// nothing revoked.
func TestTheFileKeepsABundleWithItsOwnRevocations(t *testing.T) {
	db := newTestDB(t)
	for _, s := range []string{
		`UPDATE mtls_config SET enabled = 1, ca_cert_path = '/certs/ca.pem'`,
		`INSERT INTO mtls_revoked (serial, name, expiry) VALUES ('99', 'phone', '2999-01-01 00:00:00')`,
	} {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	changed := false
	betweenMTLSReads = func() {
		for _, s := range []string{
			`DELETE FROM mtls_revoked`,
			`UPDATE mtls_config SET ca_cert_path = '/certs/new.pem'`,
		} {
			if _, err := db.Exec(s); err != nil {
				t.Errorf("%s: %v", s, err)
			}
		}
		changed = true
	}
	t.Cleanup(func() { betweenMTLSReads = func() {} })

	confDir := t.TempDir()
	if err := NewConfigGenerator(db, confDir, newTestConfigManager(t), true).generateConfig(); err != nil {
		t.Fatalf("generateConfig() error = %v", err)
	}
	if !changed {
		t.Fatal("the change between the two reads never ran")
	}
	written, err := os.ReadFile(filepath.Join(confDir, "resource-overrides.yml"))
	if err != nil {
		t.Fatalf("read generated config: %v", err)
	}
	var got struct {
		HTTP struct {
			Middlewares map[string]struct {
				Plugin struct {
					MTLSWhitelist struct {
						CAFiles        []string `yaml:"caFiles"`
						RevokedSerials []string `yaml:"revokedSerials"`
					} `yaml:"mtlswhitelist"`
				} `yaml:"plugin"`
			} `yaml:"middlewares"`
		} `yaml:"http"`
	}
	if err := yaml.Unmarshal(written, &got); err != nil {
		t.Fatalf("unmarshal: %v\n%s", err, written)
	}
	plugin := got.HTTP.Middlewares["mtls-auth"].Plugin.MTLSWhitelist
	if !slices.Equal(plugin.CAFiles, []string{"/certs/ca.pem"}) || !slices.Equal(plugin.RevokedSerials, []string{"99"}) {
		t.Fatalf("caFiles %v with revokedSerials %v, want the old bundle with its own revocation:\n%s",
			plugin.CAFiles, plugin.RevokedSerials, written)
	}
}
