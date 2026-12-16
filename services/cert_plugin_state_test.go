package services

import (
	"os"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/models"
)

func TestMTLSPluginState(t *testing.T) {
	for _, tc := range []struct {
		installed       bool
		module, version string
		want            string
	}{
		{false, "", "", MTLSPluginMissing},
		{true, OriginalMTLSPluginModule, "v0.4.2", MTLSPluginOtherBuild},
		{true, "github.com/someone/mtlswhitelist", "v9.9.9", MTLSPluginOtherBuild},
		{true, RevocationPluginModule, "v0.4.9", MTLSPluginOutdated},
		{true, RevocationPluginModule, "", MTLSPluginOutdated},
		{true, RevocationPluginModule, "main", MTLSPluginOutdated},
		{true, RevocationPluginModule, "v0.5", MTLSPluginOutdated},
		{true, RevocationPluginModule, "v0.5.0-rc.1", MTLSPluginOutdated},
		{true, RevocationPluginModule, "v0.-1.0", MTLSPluginOutdated},
		{true, RevocationPluginModule, "v0.5.0", MTLSPluginReady},
		{true, "GitHub.com/HHFTechnology/mtlswhitelist@v0.5.0", "v0.5.1", MTLSPluginReady},
		{true, RevocationPluginModule, "v0.10.0", MTLSPluginReady},
		{true, RevocationPluginModule, "v1.0.0", MTLSPluginReady},
	} {
		if got := MTLSPluginState(tc.installed, tc.module, tc.version); got != tc.want {
			t.Errorf("MTLSPluginState(%v, %q, %q) = %q, want %q", tc.installed, tc.module, tc.version, got, tc.want)
		}
	}
}

// TestPublishTrustDuringAnOverlap covers the bundle written again while an
// overlap runs: it still trusts the replaced CA, until the overlap ends.
func TestPublishTrustDuringAnOverlap(t *testing.T) {
	cg, db, _ := newCA(t, "")
	if _, err := cg.RolloverCA(models.RolloverCARequest{CreateCARequest: models.CreateCARequest{CommonName: "Next", ValidityDays: 30}, OverlapDays: 1}); err != nil {
		t.Fatal(err)
	}
	previous := mustQuery(t, db, `SELECT previous_ca_cert FROM mtls_config WHERE id = 1`)
	cg.mu.Lock()
	err := cg.publishTrustLocked()
	cg.mu.Unlock()
	if err != nil {
		t.Fatalf("publishTrustLocked() error = %v", err)
	}
	bundle, err := os.ReadFile(mustQuery(t, db, `SELECT ca_cert_path FROM mtls_config WHERE id = 1`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(bundle), previous) {
		t.Error("the bundle written during the overlap does not trust the replaced CA")
	}

	if err := cg.EndCAOverlap(); err != nil {
		t.Fatal(err)
	}
	bundle, err = os.ReadFile(mustQuery(t, db, `SELECT ca_cert_path FROM mtls_config WHERE id = 1`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(bundle), previous) {
		t.Error("the bundle still trusts the replaced CA after the overlap ended")
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	cg.mu.Lock()
	defer cg.mu.Unlock()
	if err := cg.publishTrustLocked(); err == nil {
		t.Error("publishTrustLocked() wrote with a closed database")
	}
}
