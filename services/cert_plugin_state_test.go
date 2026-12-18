package services

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

	if err := cg.EndCAOverlap(""); err != nil {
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

// TestCRLFilesHoldOneCRLEach covers the CRL files beside the CA: one CRL a
// file, the replaced CA's only while its overlap runs, and no CRL served once
// a signing has failed or the last one has expired.
func TestCRLFilesHoldOneCRLEach(t *testing.T) {
	cg, db, _ := newCA(t, "")
	dir := filepath.Dir(mustQuery(t, db, `SELECT ca_cert_path FROM mtls_config WHERE id = 1`))
	read := func(name string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		return data
	}

	if _, err := cg.RolloverCA(models.RolloverCARequest{CreateCARequest: models.CreateCARequest{CommonName: "Next", ValidityDays: 30}, OverlapDays: 1}); err != nil {
		t.Fatal(err)
	}
	if n := len(readCRLs(t, read(crlFileName))); n != 1 {
		t.Errorf("%s holds %d CRLs, want 1", crlFileName, n)
	}
	if n := len(readCRLs(t, read(previousCRLFileName))); n != 1 {
		t.Errorf("%s holds %d CRLs, want 1", previousCRLFileName, n)
	}
	if err := cg.EndCAOverlap(""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, previousCRLFileName)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s is still there after the overlap ended: %v", previousCRLFileName, err)
	}

	// An expired CRL is signed again before it is served.
	cg.mu.Lock()
	cg.crlUntil = time.Now().Add(-time.Minute)
	cg.mu.Unlock()
	served, err := cg.CRL()
	if err != nil {
		t.Fatal(err)
	}
	if next := readCRLs(t, served)[0].NextUpdate; !next.After(time.Now()) {
		t.Errorf("served a CRL that expired at %v", next)
	}

	// A failed signing withholds the CRL until one succeeds.
	key := mustQuery(t, db, `SELECT ca_key FROM mtls_config WHERE id = 1`)
	if _, err := db.Exec(`UPDATE mtls_config SET ca_key = 'junk' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if err := refreshCRL(cg); err == nil {
		t.Fatal("RefreshCRL() signed with a key that is not one")
	}
	if _, err := cg.CRL(); !errors.Is(err, ErrNoCRL) {
		t.Errorf("CRL() after a failed signing = %v, want ErrNoCRL", err)
	}
	if _, err := db.Exec(`UPDATE mtls_config SET ca_key = ? WHERE id = 1`, key); err != nil {
		t.Fatal(err)
	}
	if _, err := cg.CRL(); err != nil {
		t.Errorf("CRL() once the key is back = %v", err)
	}
}
