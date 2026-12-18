package services

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/models"
)

// TestCAReplacedByAnOlderRelease pins what happens when a release before
// 5.1.0 replaced the CA on this database: it writes only the issuing CA, so
// this release's root and the CA a rollover replaced are left behind. They do
// not belong with the new CA and are neither trusted, chained into a client
// certificate nor shown, and upkeep clears them from the database.
func TestCAReplacedByAnOlderRelease(t *testing.T) {
	cg, db, _ := newCA(t, "")
	if _, err := cg.RolloverCA(models.RolloverCARequest{CreateCARequest: models.CreateCARequest{CommonName: "Next CA", ValidityDays: 90}, OverlapDays: 30}); err != nil {
		t.Fatalf("RolloverCA() error = %v", err)
	}
	before, err := loadCAState(db)
	if err != nil {
		t.Fatal(err)
	}
	if before.rootPEM == "" || before.prevPEM == "" {
		t.Fatal("the rollover left no root or no replaced CA to test with")
	}

	// An older release makes a single-level CA of its own.
	pair, err := newCAPair(models.CreateCARequest{CommonName: "Old release CA", ValidityDays: 30})
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `UPDATE mtls_config SET ca_cert = ?, ca_key = ? WHERE id = 1`, string(pair.issuerPEM), string(pair.issuerKeyPEM))

	state, err := loadCAState(db)
	if err != nil {
		t.Fatal(err)
	}
	if bundle := state.trustBundle(); bundle != string(pair.issuerPEM) {
		t.Errorf("trust bundle holds %d bytes, want only the older release's CA", len(bundle))
	}
	if state.foreignRootPEM != before.rootPEM {
		t.Error("the root left behind was not set aside")
	}
	config, err := cg.GetConfig()
	if err != nil {
		t.Fatal(err)
	}
	if config.Layout != "single" || config.PreviousCASubject != "" || config.PreviousCAUntil != nil {
		t.Errorf("config = layout %q, previous %q until %v; want a single CA with nothing replaced", config.Layout, config.PreviousCASubject, config.PreviousCAUntil)
	}
	client := issue(t, cg, "laptop")
	if strings.Contains(client.Cert, strings.TrimSpace(before.rootPEM)) {
		t.Error("a new client was chained to the root left behind")
	}

	if next := cg.maintain(); next != maintenanceInterval {
		t.Errorf("maintain() = %v, want the usual interval", next)
	}
	var root, prev string
	if err := db.QueryRow(`SELECT ca_root_cert, previous_ca_cert FROM mtls_config WHERE id = 1`).Scan(&root, &prev); err != nil {
		t.Fatal(err)
	}
	if root != "" || prev != "" {
		t.Error("upkeep left the root or the replaced CA in the database")
	}
	written, err := os.ReadFile(trustPathOf(t, cg))
	if err != nil || string(written) != string(pair.issuerPEM) {
		t.Errorf("the trust file Traefik reads = %d bytes, %v; want only the older release's CA", len(written), err)
	}

	// Once cleared there is nothing left to clear.
	if next := cg.maintain(); next != maintenanceInterval {
		t.Errorf("maintain() a second time = %v, want the usual interval", next)
	}
}

// trustPathOf is the trust file the stored configuration points Traefik at.
func trustPathOf(t *testing.T, cg *CertGenerator) string {
	t.Helper()
	config, err := cg.GetConfig()
	if err != nil {
		t.Fatal(err)
	}
	return config.CACertPath
}

// TestClearingAForeignCAFails pins that a failed clear is tried again soon.
func TestClearingAForeignCAFails(t *testing.T) {
	cg, db, _ := newCA(t, "")
	pair, err := newCAPair(models.CreateCARequest{CommonName: "Old release CA", ValidityDays: 30})
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `UPDATE mtls_config SET ca_cert = ?, ca_key = ? WHERE id = 1`, string(pair.issuerPEM), string(pair.issuerKeyPEM))
	state, err := loadCAState(db)
	if err != nil {
		t.Fatal(err)
	}
	// A CA saved meanwhile is left alone.
	other := *state
	other.issuerPEM = "another CA"
	if err := cg.clearForeignCALocked(&other); err != nil {
		t.Errorf("clearForeignCALocked() for a CA saved meanwhile = %v, want nothing done", err)
	}
	mustExec(t, db, `CREATE TRIGGER refuse_clear BEFORE UPDATE OF ca_root_cert ON mtls_config BEGIN SELECT RAISE(ABORT, 'refused'); END`)
	if err := cg.clearForeignCALocked(state); err == nil {
		t.Error("clearForeignCALocked() when the database refuses = nil, want an error")
	}
	if next := cg.maintain(); next != maintenanceRetry {
		t.Errorf("maintain() when the clear fails = %v, want a retry soon", next)
	}
}

// TestMovingTheCertificatesRetiresTheOldCRL pins that a move leaves no CRL in
// the old folder, where it would stop changing while still looking valid.
func TestMovingTheCertificatesRetiresTheOldCRL(t *testing.T) {
	cg, _, base := newCA(t, "")
	client := issue(t, cg, "laptop")
	if err := cg.RevokeClient(client.ID); err != nil {
		t.Fatal(err)
	}
	oldCRL := filepath.Join(base, "ca", crlFileName)
	if _, err := os.Stat(oldCRL); err != nil {
		t.Fatalf("no CRL in the old folder to begin with: %v", err)
	}
	dir, err := cg.UpdateCertsBasePath(context.Background(), "moved")
	if err != nil {
		t.Fatalf("UpdateCertsBasePath() error = %v", err)
	}
	if _, err := os.Stat(oldCRL); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the old CRL is still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "ca", crlFileName)); err != nil {
		t.Errorf("no CRL under the new folder: %v", err)
	}
	// Moving to the same folder removes nothing.
	if _, err := cg.UpdateCertsBasePath(context.Background(), "moved"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "ca", crlFileName)); err != nil {
		t.Errorf("moving to the same folder removed its CRL: %v", err)
	}
	// A list that cannot be removed is reported, and the move still saves.
	stuck := filepath.Join(dir, "ca", crlFileName)
	if err := os.Remove(stuck); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(stuck, "inside"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := cg.retireCRLFiles(dir, currentIdentity(t, cg)); err == nil {
		t.Error("retireCRLFiles() with a folder in the list's place = nil, want an error")
	}
	next, err := cg.UpdateCertsBasePath(context.Background(), "again")
	if err != nil {
		t.Fatalf("UpdateCertsBasePath() when the old list cannot be removed = %v, want the move saved", err)
	}
	if _, err := os.Stat(filepath.Join(next, "ca", crlFileName)); err != nil {
		t.Errorf("no CRL under the folder moved to: %v", err)
	}
	// A link back to the folder in use names the same folder, so a move to
	// it keeps the lists it has just written.
	alias := filepath.Join(filepath.Dir(next), "alias")
	if err := os.Symlink(filepath.Base(next), alias); err != nil {
		t.Fatal(err)
	}
	if _, err := cg.UpdateCertsBasePath(context.Background(), "alias"); err != nil {
		t.Fatalf("UpdateCertsBasePath() to a link to the folder in use = %v", err)
	}
	if _, err := os.Stat(filepath.Join(next, "ca", crlFileName)); err != nil {
		t.Errorf("moving to a link to the folder in use removed its CRL: %v", err)
	}
	// A new folder whose ca folder is a link to the one in use holds the
	// same lists, so they are kept too.
	linked := filepath.Join(filepath.Dir(next), "linked")
	if err := os.MkdirAll(linked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", filepath.Base(next), "ca"), filepath.Join(linked, "ca")); err != nil {
		t.Fatal(err)
	}
	if _, err := cg.UpdateCertsBasePath(context.Background(), "linked"); err != nil {
		t.Fatalf("UpdateCertsBasePath() to a folder whose ca links to the one in use = %v", err)
	}
	if _, err := os.Stat(filepath.Join(next, "ca", crlFileName)); err != nil {
		t.Errorf("moving to a folder whose ca links to the one in use removed its CRL: %v", err)
	}
	if sameDir(next, filepath.Join(next, "missing")) {
		t.Error("sameDir() with a folder that is not there = true")
	}
	// A folder outside the certificates root is refused, and one with no
	// CRL is not an error.
	if err := cg.retireCRLFiles("/elsewhere", currentIdentity(t, cg)); !errors.Is(err, ErrCertsPathRefused) {
		t.Errorf("retireCRLFiles() outside the root = %v, want ErrCertsPathRefused", err)
	}
	if err := cg.retireCRLFiles(base, currentIdentity(t, cg)); err != nil {
		t.Errorf("retireCRLFiles() with nothing there = %v", err)
	}
}

// TestMovingWhenSigningFailsLeavesNoOldList pins that a move whose list
// cannot be signed leaves no list in the new folder that it did not write,
// so a reader switched there finds none rather than an old one that looks
// current. Only a list this authority signed counts as its own; a file it
// did not sign is left alone.
func TestMovingWhenSigningFailsLeavesNoOldList(t *testing.T) {
	cg, _, base := newCA(t, "a long passphrase")
	ownList, err := os.ReadFile(filepath.Join(base, "ca", crlFileName))
	if err != nil {
		t.Fatal(err)
	}
	cg.SetKeyPassphrase(nil)
	stale, err := cg.certsDir("stale")
	if err != nil {
		t.Fatal(err)
	}
	oldList := filepath.Join(stale, "ca", crlFileName)
	if err := os.MkdirAll(filepath.Dir(oldList), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldList, ownList, 0o600); err != nil {
		t.Fatal(err)
	}
	notOurs := filepath.Join(stale, "ca", previousCRLFileName)
	if err := os.WriteFile(notOurs, []byte("a list this authority did not sign"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := cg.UpdateCertsBasePath(context.Background(), "stale"); err != nil {
		t.Fatalf("UpdateCertsBasePath() when the list cannot be signed = %v, want the move saved", err)
	}
	if _, err := os.Stat(oldList); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the old list in the new folder is still there: %v", err)
	}
	if _, err := os.Stat(notOurs); err != nil {
		t.Errorf("a file the authority did not sign was removed: %v", err)
	}
	// A list that cannot be removed is only logged; the move still saves.
	stuck, err := cg.certsDir("stuck")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(stuck, "ca", crlFileName, "inside"), 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := cg.UpdateCertsBasePath(context.Background(), "stuck"); err != nil {
		t.Fatalf("UpdateCertsBasePath() when the old list cannot be removed = %v, want the move saved", err)
	}
}
