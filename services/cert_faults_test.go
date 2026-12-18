package services

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/models"
)

// TestCAUpkeepCarriesOnWhenTheFolderCannotBeWritten covers a certificates
// folder Traefik's files cannot be written to. A revocation still changes the
// database. A rollover and the end of its overlap change nothing until the
// file Traefik trusts is written, so Traefik never trusts a different set of
// CAs than the one saved, and the upkeep tries again soon.
func TestCAUpkeepCarriesOnWhenTheFolderCannotBeWritten(t *testing.T) {
	cg, db, _ := newCA(t, "")
	client := issue(t, cg, "laptop")
	good := mustQuery(t, db, `SELECT certs_base_path FROM mtls_config WHERE id = 1`)

	// A file where the ca folder should be.
	blocked := filepath.Join(cg.certsRoot, "blocked")
	if err := os.MkdirAll(blocked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(blocked, "ca"), []byte("not a folder"), 0o600); err != nil {
		t.Fatal(err)
	}
	setBase := func(base string) {
		t.Helper()
		if _, err := db.Exec(`UPDATE mtls_config SET certs_base_path = ? WHERE id = 1`, base); err != nil {
			t.Fatal(err)
		}
	}
	for _, base := range []string{blocked, filepath.Join(t.TempDir(), "outside")} {
		setBase(base)
		if err := cg.writeCRLFiles(base, map[string][]byte{crlFileName: []byte("crl")}, nil); err == nil {
			t.Errorf("writeCRLFiles(%s) wrote where it cannot", base)
		}
	}
	setBase(blocked)

	if err := cg.RevokeClient(client.ID); err != nil {
		t.Fatalf("RevokeClient() error = %v", err)
	}
	if serials, err := ActiveRevokedSerials(db); err != nil || len(serials) != 1 {
		t.Errorf("revoked serials = %v, %v; want the laptop's", serials, err)
	}

	issuer := mustQuery(t, db, `SELECT ca_cert FROM mtls_config WHERE id = 1`)
	rollover := models.RolloverCARequest{CreateCARequest: models.CreateCARequest{CommonName: "Next", ValidityDays: 30}, OverlapDays: 1}
	if _, err := cg.RolloverCA(rollover); err == nil {
		t.Fatal("RolloverCA() saved a new CA that Traefik's file does not trust")
	}
	if got := mustQuery(t, db, `SELECT ca_cert FROM mtls_config WHERE id = 1`); got != issuer {
		t.Error("a failed rollover replaced the CA")
	}

	setBase(good)
	if _, err := cg.RolloverCA(rollover); err != nil {
		t.Fatalf("RolloverCA() error = %v", err)
	}
	setBase(blocked)
	if err := cg.EndCAOverlap(""); err == nil {
		t.Fatal("EndCAOverlap() reported the overlap ended while Traefik still trusts the replaced CA")
	}
	if got := mustQuery(t, db, `SELECT COALESCE(previous_ca_cert, '') FROM mtls_config WHERE id = 1`); got == "" {
		t.Error("the replaced CA was forgotten though its bundle was not written")
	}

	// The overlap runs out while the folder is still blocked.
	if _, err := db.Exec(`UPDATE mtls_config SET previous_ca_until = ? WHERE id = 1`, time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if next := cg.maintain(); next != maintenanceRetry {
		t.Errorf("maintain() after a failed write waits %v, want %v", next, maintenanceRetry)
	}
	setBase(good)
	if next := cg.maintain(); next != maintenanceInterval {
		t.Errorf("maintain() waits %v, want %v", next, maintenanceInterval)
	}
	if got := mustQuery(t, db, `SELECT COALESCE(previous_ca_cert, '') FROM mtls_config WHERE id = 1`); got != "" {
		t.Error("the replaced CA is still stored after the overlap ended")
	}
	if err := cg.EndCAOverlap(""); err != nil {
		t.Errorf("EndCAOverlap() with no overlap = %v, want nothing to do", err)
	}
}

// TestMaintenanceWakesWhenTheOverlapEnds covers an overlap that ends before
// the next regular upkeep: the upkeep runs when it ends, not hours later.
func TestMaintenanceWakesWhenTheOverlapEnds(t *testing.T) {
	cg, db, _ := newCA(t, "")
	if _, err := cg.RolloverCA(models.RolloverCARequest{CreateCARequest: models.CreateCARequest{CommonName: "Next", ValidityDays: 30}, OverlapDays: 1}); err != nil {
		t.Fatal(err)
	}
	if next := cg.maintain(); next != maintenanceInterval {
		t.Errorf("maintain() a day before the overlap ends waits %v, want %v", next, maintenanceInterval)
	}
	if _, err := db.Exec(`UPDATE mtls_config SET previous_ca_until = ? WHERE id = 1`, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if next := cg.maintain(); next <= 0 || next > time.Hour+time.Second {
		t.Errorf("maintain() an hour before the overlap ends waits %v, want about an hour", next)
	}
}

// TestCAReadsReportADatabaseThatFails covers the answers when the database
// cannot be read: errors from the calls that return them, and nothing
// half-done from the upkeep and the warnings, which only log.
func TestCAReadsReportADatabaseThatFails(t *testing.T) {
	db := newTestDB(t)
	cg := NewCertGenerator(db.DB)
	root := t.TempDir()
	cg.SetCertsRoot(root)
	cg.SetKeyPassphrase([]byte("passphrase"))
	if _, err := cg.GenerateCA(models.CreateCARequest{CommonName: "Home CA", ValidityDays: 30}, filepath.Join(root, "certs")); err != nil {
		t.Fatal(err)
	}
	issue(t, cg, "laptop")
	cp := NewConfigProxy(db, nil, "")

	// The revocation list's table is gone.
	if _, err := db.Exec(`DROP TABLE mtls_revoked`); err != nil {
		t.Fatal(err)
	}
	if _, err := ActiveRevokedSerials(db); err == nil {
		t.Error("ActiveRevokedSerials() read a missing table")
	}
	// The count is only shown, so GetConfig still answers, with none counted.
	if config, err := cg.GetConfig(); err != nil || config.RevokedCount != 0 {
		t.Errorf("GetConfig() = %+v, %v; want the configuration with no count", config, err)
	}
	if err := refreshCRL(cg); err == nil {
		t.Error("RefreshCRL() signed a CRL without the revoked list")
	}
	cg.maintain()

	// The clients' table is gone too.
	if _, err := db.Exec(`DROP TABLE mtls_clients`); err != nil {
		t.Fatal(err)
	}
	if _, err := cg.GetClients(); err == nil {
		t.Error("GetClients() read a missing table")
	}
	state := &mergeState{}
	cp.addMTLSWarnings(state, time.Now().AddDate(0, 0, 60))
	if len(state.warnings) != 1 || state.warnings[0].Code != warnMTLSCAExpiring {
		t.Errorf("warnings with no clients table = %+v, want only the CA's expiry", state.warnings)
	}

	// Then the database is closed.
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := cg.GetConfig(); err == nil {
		t.Error("GetConfig() read a closed database")
	}
	if _, err := cg.RolloverCA(models.RolloverCARequest{CreateCARequest: models.CreateCARequest{CommonName: "Next"}}); err == nil {
		t.Error("RolloverCA() ran on a closed database")
	}
	if err := cg.EndCAOverlap(""); err == nil {
		t.Error("EndCAOverlap() ran on a closed database")
	}
	if _, err := cg.SealStoredKeys(); err == nil {
		t.Error("SealStoredKeys() read a closed database")
	}
	// The CRL signed before is not served: a signing has failed since, so
	// it may miss a revocation.
	if _, err := cg.CRL(); !errors.Is(err, ErrNoCRL) {
		t.Errorf("CRL() = %v, want ErrNoCRL after a failed signing", err)
	}
	cg.maintain()
	state = &mergeState{}
	cp.addMTLSWarnings(state, time.Now())
	if len(state.warnings) != 0 {
		t.Errorf("warnings from a closed database = %+v", state.warnings)
	}
}

// TestDamagedOrOldStoredCAs covers what is read back from the database: a CA
// made before the intermediate layout, and stored certificates and keys that
// cannot be read.
func TestDamagedOrOldStoredCAs(t *testing.T) {
	if err := NewCertGenerator(newTestSQLDB(t)).publishTrustLocked(); err != nil {
		t.Errorf("publishTrustLocked() with no CA = %v, want nothing to do", err)
	}

	cg, db, _ := newCA(t, "")
	set := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := cg.writeCRLFiles("", map[string][]byte{crlFileName: nil}, nil); err != nil {
		t.Errorf("writeCRLFiles() with no folder = %v, want nothing written", err)
	}
	if got := cg.keyProtection(""); got != KeyProtectionNone {
		t.Errorf("keyProtection(\"\") = %q", got)
	}
	for name, text := range map[string]string{
		"no PEM":         "junk",
		"no certificate": "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n",
		"a damaged one":  "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n",
	} {
		if _, err := parseCertsPEM(text); err == nil {
			t.Errorf("parseCertsPEM() read %s", name)
		}
	}
	if got := expiryClause([]string{"a", "b"}); got != `the client certificates of "a" and "b" expire` {
		t.Errorf("expiryClause() = %q", got)
	}

	// The CA as an earlier release stored it: one certificate, no root.
	set(`UPDATE mtls_config SET ca_root_cert = '', ca_root_key = '' WHERE id = 1`)
	config, err := cg.GetConfig()
	if err != nil {
		t.Fatal(err)
	}
	if config.Layout != "single" {
		t.Errorf("Layout = %q, want single", config.Layout)
	}
	legacy := issue(t, cg, "legacy-laptop")
	cp := NewConfigProxy(&database.DB{DB: db}, nil, "")
	state := &mergeState{}
	cp.addMTLSWarnings(state, time.Now().AddDate(0, 0, 80))
	if len(state.warnings) == 0 || state.warnings[0].Code != warnMTLSCAExpiring {
		t.Errorf("warnings for an old CA about to expire = %+v", state.warnings)
	}
	if _, err := cg.RolloverCA(models.RolloverCARequest{CreateCARequest: models.CreateCARequest{CommonName: "Next", ValidityDays: 30}, OverlapDays: 5}); err != nil {
		t.Fatalf("RolloverCA() from an old CA error = %v", err)
	}
	if client, err := cg.GetClient(legacy.ID); err != nil || client.CAStatus != CAStatusPrevious {
		t.Errorf("the old CA's client after the rollover = %+v, %v; want it on the previous CA", client, err)
	}

	// A stored root that cannot be read gives no expiry warning of its own.
	set(`UPDATE mtls_config SET ca_root_cert = 'junk' WHERE id = 1`)
	state = &mergeState{}
	cp.addMTLSWarnings(state, time.Now())

	// The replaced CA cannot be read: the CRL is signed by the current one alone.
	set(`UPDATE mtls_config SET previous_ca_cert = 'junk' WHERE id = 1`)
	if err := refreshCRL(cg); err != nil {
		t.Errorf("RefreshCRL() with a replaced CA that cannot be read = %v", err)
	}
	if crl, err := cg.CRL(); err != nil || len(readCRLs(t, crl)) != 1 {
		t.Errorf("CRL() = %d bytes, %v; want the current CA's alone", len(crl), err)
	}
	// Nor when the current one cannot be read; and a fresh generator has no CRL to serve.
	set(`UPDATE mtls_config SET ca_cert = 'junk' WHERE id = 1`)
	if err := refreshCRL(cg); err == nil {
		t.Error("RefreshCRL() signed with a CA that cannot be read")
	}
	if _, err := NewCertGenerator(db).CRL(); !errors.Is(err, ErrNoCRL) {
		t.Errorf("CRL() = %v, want ErrNoCRL", err)
	}

	// A stored key that is not a key is not sealed, and is reported.
	cg.SetKeyPassphrase([]byte("passphrase"))
	set(`UPDATE mtls_config SET previous_ca_key = 'junk' WHERE id = 1`)
	if _, err := cg.SealStoredKeys(); err == nil {
		t.Error("SealStoredKeys() sealed text that is not a key")
	}
}

// TestASealedKeyWithoutItsPassphraseSignsNoCRL covers the CRL when the key is
// sealed and this start has no passphrase.
func TestASealedKeyWithoutItsPassphraseSignsNoCRL(t *testing.T) {
	_, db, _ := newCA(t, "passphrase")
	if err := refreshCRL(NewCertGenerator(db)); !errors.Is(err, ErrCAKeyLocked) {
		t.Errorf("RefreshCRL() = %v, want ErrCAKeyLocked", err)
	}
}

// refreshCRL signs the CRL again, holding the lock as the service does.
func refreshCRL(cg *CertGenerator) error {
	cg.mu.Lock()
	defer cg.mu.Unlock()
	return cg.refreshCRLLocked()
}

// TestCAChangesThatCannotBeSavedAreReported covers saves that the database
// turns down. Enabling mTLS reports a CA path it could not save, and ending
// an overlap that another change got to first leaves both CAs as they were.
func TestCAChangesThatCannotBeSavedAreReported(t *testing.T) {
	cg, db, _ := newCA(t, "")
	// An earlier release saved ca/ca.crt, so enabling moves the path.
	if _, err := db.Exec(`UPDATE mtls_config SET ca_cert_path = 'old' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TRIGGER refuse_path BEFORE UPDATE OF ca_cert_path ON mtls_config BEGIN SELECT RAISE(ABORT, 'refused'); END`); err != nil {
		t.Fatal(err)
	}
	if err := cg.EnableMTLS(); !errors.Is(err, errTrustNotSaved) {
		t.Errorf("EnableMTLS() error = %v, want the path not saved", err)
	}
	if _, err := db.Exec(`DROP TRIGGER refuse_path`); err != nil {
		t.Fatal(err)
	}

	rollover := models.RolloverCARequest{CreateCARequest: models.CreateCARequest{CommonName: "Next", ValidityDays: 30}, OverlapDays: 1}
	if _, err := cg.RolloverCA(rollover); err != nil {
		t.Fatal(err)
	}
	// The overlap's change is skipped, as if another request changed the
	// CAs between reading and saving them.
	if _, err := db.Exec(`CREATE TRIGGER skip_end BEFORE UPDATE ON mtls_config WHEN NEW.previous_ca_cert = '' BEGIN SELECT RAISE(IGNORE); END`); err != nil {
		t.Fatal(err)
	}
	if err := cg.EndCAOverlap(""); !errors.Is(err, ErrOverlapChanged) {
		t.Errorf("EndCAOverlap() error = %v, want ErrOverlapChanged", err)
	}
	if got := mustQuery(t, db, `SELECT COALESCE(previous_ca_cert, '') FROM mtls_config WHERE id = 1`); got == "" {
		t.Error("the replaced CA was forgotten")
	}
}
