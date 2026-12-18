package services

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/models"
)

// TestDeleteCARemovesItsFiles checks that deleting the CA removes every CA
// bundle and CRL it wrote, so nothing that still names them trusts the
// deleted CA, and leaves other files alone.
func TestDeleteCARemovesItsFiles(t *testing.T) {
	cg, db, base := newCA(t, "")
	client := issue(t, cg, "laptop")
	if err := cg.RevokeClient(client.ID); err != nil {
		t.Fatal(err)
	}
	// A rollover leaves a second content-addressed bundle and a second CRL.
	if _, err := cg.RolloverCA(models.RolloverCARequest{CreateCARequest: models.CreateCARequest{CommonName: "Next", ValidityDays: 30}, OverlapDays: 5}); err != nil {
		t.Fatal(err)
	}
	caDir := filepath.Join(base, "ca")
	keep := filepath.Join(caDir, "notes.txt")
	if err := os.WriteFile(keep, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(caDir, "ca-folder.crt"), 0o755); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadDir(caDir)
	if len(before) < 5 {
		t.Fatalf("the ca folder holds %d entries before the delete; want the bundles and CRLs to test with", len(before))
	}

	if err := cg.DeleteCA(); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadDir(caDir)
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	for _, entry := range after {
		left = append(left, entry.Name())
	}
	if strings.Join(left, ",") != "ca-folder.crt,notes.txt" {
		t.Errorf("the ca folder after the delete holds %v; want only what the CA did not write", left)
	}
	if path := mustQuery(t, db, `SELECT ca_cert_path FROM mtls_config WHERE id = 1`); path != "" {
		t.Errorf("ca_cert_path after the delete = %q", path)
	}

	// With nothing left, a second delete has nothing to remove.
	if err := cg.DeleteCA(); err != nil {
		t.Errorf("a second DeleteCA() error = %v", err)
	}
}

// TestDeleteCAAfterEndedOverlaps ensures cleanup remembers trust bundles
// written for earlier generations after those generations stop being trusted.
func TestDeleteCAAfterEndedOverlaps(t *testing.T) {
	cg, db, base := newCA(t, "")
	first := mustQuery(t, db, `SELECT ca_cert_path FROM mtls_config WHERE id = 1`)
	for _, name := range []string{"Next CA", "Third CA"} {
		cfg, err := cg.RolloverCA(models.RolloverCARequest{
			CreateCARequest: models.CreateCARequest{CommonName: name, ValidityDays: 30},
			OverlapDays:     5,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := cg.EndCAOverlap(cfg.PreviousCAFingerprint); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(first); err != nil {
		t.Fatalf("the first generation's content-addressed bundle must still exist before deletion: %v", err)
	}
	// A generator restarted after an overlap has only the saved cleanup state.
	restarted := NewCertGenerator(db)
	restarted.SetCertsRoot(filepath.Dir(base))
	if err := restarted.DeleteCA(); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(base, "ca"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if isCAFileName(entry.Name()) {
			t.Errorf("trust or revocation file survived deletion: %s", entry.Name())
		}
	}
}

// TestDeleteCAWhenItsFilesCannotBeRemoved checks that the delete still
// succeeds when its files cannot be reached: the database is what counts.
func TestDeleteCAWhenItsFilesCannotBeRemoved(t *testing.T) {
	t.Run("folder outside the root", func(t *testing.T) {
		cg, db, _ := newCA(t, "")
		outside := t.TempDir()
		mustExec(t, db, `UPDATE mtls_config SET certs_base_path = ? WHERE id = 1`, outside)
		err := cg.DeleteCA()
		var left *CAFilesLeftError
		if !errors.As(err, &left) || !errors.Is(err, ErrCertsPathRefused) || !slices.Equal(left.Folders, []string{outside}) {
			t.Fatalf("DeleteCA() error = %v, want the folder outside the root reported", err)
		}
		if ca := mustQuery(t, db, `SELECT ca_cert FROM mtls_config WHERE id = 1`); ca != "" {
			t.Error("the CA is still stored")
		}
		// No later delete may touch it either, so it is not kept for one.
		if left := mustQuery(t, db, `SELECT ca_files_left FROM mtls_config WHERE id = 1`); left != "" {
			t.Errorf("a folder outside the root was kept: %q", left)
		}
	})
	t.Run("no ca folder", func(t *testing.T) {
		cg, _, base := newCA(t, "")
		if err := os.RemoveAll(filepath.Join(base, "ca")); err != nil {
			t.Fatal(err)
		}
		if err := cg.DeleteCA(); err != nil {
			t.Fatalf("DeleteCA() error = %v", err)
		}
	})
	t.Run("ca is a file", func(t *testing.T) {
		cg, _, base := newCA(t, "")
		caDir := filepath.Join(base, "ca")
		if err := os.RemoveAll(caDir); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(caDir, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := cg.removeCAFiles(base, currentIdentity(t, cg)); err == nil {
			t.Error("removeCAFiles() read a ca folder that is a file")
		}
		var left *CAFilesLeftError
		if err := cg.DeleteCA(); !errors.As(err, &left) || !slices.Equal(left.Folders, []string{base}) {
			t.Fatalf("DeleteCA() error = %v, want the folder reported", err)
		}
	})
	t.Run("root folder gone", func(t *testing.T) {
		cg, _, base := newCA(t, "")
		cg.SetCertsRoot(filepath.Join(base, "gone"))
		if err := cg.removeCAFiles(filepath.Join(base, "gone"), currentIdentity(t, cg)); err == nil {
			t.Error("removeCAFiles() opened a root that does not exist")
		}
	})
	t.Run("a file that cannot be removed", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root removes files from a read-only folder")
		}
		cg, _, base := newCA(t, "")
		caDir := filepath.Join(base, "ca")
		if err := os.Chmod(caDir, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(caDir, 0o755) })
		if err := cg.removeCAFiles(base, currentIdentity(t, cg)); err == nil {
			t.Error("removeCAFiles() reported no failure in a read-only folder")
		}
		var left *CAFilesLeftError
		if err := cg.DeleteCA(); !errors.As(err, &left) || !slices.Equal(left.Folders, []string{base}) {
			t.Fatalf("DeleteCA() error = %v, want the folder reported", err)
		}
		// The folder stays recorded, so a cleanup run once it can be written
		// removes what the delete left.
		if got := folderNames(parseFilesLeft(mustQuery(t, cg.db, `SELECT ca_files_left FROM mtls_config WHERE id = 1`))); !slices.Equal(got, []string{base}) {
			t.Fatalf("folders still to clean = %q, want %q", got, base)
		}
		var cleanupLeft *CAFilesLeftError
		if err := cg.CleanupCAFiles(); !errors.As(err, &cleanupLeft) || !slices.Equal(cleanupLeft.Folders, []string{base}) {
			t.Fatalf("CleanupCAFiles() while the folder is read-only = %v, want it reported again", err)
		}
		if err := os.Chmod(caDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := cg.CleanupCAFiles(); err != nil {
			t.Fatalf("CleanupCAFiles() error = %v", err)
		}
		if files, _ := filepath.Glob(filepath.Join(caDir, "ca*.crt")); len(files) != 0 {
			t.Errorf("the cleanup left %v", files)
		}
		if left := mustQuery(t, cg.db, `SELECT ca_files_left FROM mtls_config WHERE id = 1`); left != "" {
			t.Errorf("folders still to clean after the cleanup = %q", left)
		}
	})
	t.Run("the folders still to clean cannot be saved", func(t *testing.T) {
		cg, db, _ := newCA(t, "")
		mustExec(t, db, `CREATE TRIGGER refuse_cleanup BEFORE UPDATE OF ca_files_left ON mtls_config WHEN COALESCE(OLD.ca_cert, '') = '' BEGIN SELECT RAISE(FAIL, 'refused'); END`)
		var left *CAFilesLeftError
		if err := cg.DeleteCA(); !errors.As(err, &left) || !strings.Contains(err.Error(), "could not be saved") {
			t.Fatalf("DeleteCA() error = %v, want the failed save reported", err)
		}
		if len(left.Folders) != 0 {
			t.Errorf("folders reported = %q, want none", left.Folders)
		}
	})
}

// currentIdentity is the identity of the CA stored now.
func currentIdentity(t *testing.T, cg *CertGenerator) *caIdentity {
	t.Helper()
	state, err := loadCAState(cg.db)
	if err != nil {
		t.Fatal(err)
	}
	return identityOfState(state)
}

// TestClientRequestLimits checks the limits on a client certificate request:
// the name, the .p12 password and the validity.
func TestClientRequestLimits(t *testing.T) {
	cg, db, _ := newCA(t, "")
	long := strings.Repeat("a", MaxClientNameLength+1)
	for _, tc := range []struct {
		name string
		req  models.CreateClientRequest
		want string
	}{
		{"empty name", models.CreateClientRequest{Name: " ", P12Password: "long-enough-pass"}, "needs a name"},
		{"long name", models.CreateClientRequest{Name: long, P12Password: "long-enough-pass"}, "at most 64 characters"},
		{"name that reads as two subject parts", models.CreateClientRequest{Name: "x, O=SomeBank", P12Password: "long-enough-pass"}, "only letters"},
		{"dot dot", models.CreateClientRequest{Name: "..", P12Password: "long-enough-pass"}, "only letters"},
		{"short password", models.CreateClientRequest{Name: "laptop", P12Password: "pw"}, "at least 12 characters"},
		{"password one short", models.CreateClientRequest{Name: "laptop", P12Password: strings.Repeat("p", MinP12PasswordLength-1)}, "at least 12 characters"},
		{"validity too long", models.CreateClientRequest{Name: "laptop", P12Password: "long-enough-pass", ValidityDays: MaxClientValidityDays + 1}, "at most 1095 days"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := cg.GenerateClientCert(tc.req)
			reason, ok := RefusalReason(err)
			if !ok || !errors.Is(err, ErrRequestRefused) || !strings.Contains(reason, tc.want) {
				t.Errorf("GenerateClientCert() error = %v; want a refusal that says %q", err, tc.want)
			}
		})
	}
	if _, ok := RefusalReason(errors.New("other")); ok {
		t.Error("RefusalReason() took an unrelated error for a refusal")
	}

	// A password exactly at the minimum is accepted, and no part of it is kept.
	client, err := cg.GenerateClientCert(models.CreateClientRequest{Name: "laptop", P12Password: strings.Repeat("p", MinP12PasswordLength), ValidityDays: MaxClientValidityDays})
	if err != nil {
		t.Fatalf("GenerateClientCert() at the limits error = %v", err)
	}
	if client.P12PasswordHint != "" {
		t.Errorf("P12PasswordHint = %q, want none kept", client.P12PasswordHint)
	}
	if hint := mustQuery(t, db, `SELECT p12_password_hint FROM mtls_clients WHERE id = ?`, client.ID); hint != "" {
		t.Errorf("stored p12_password_hint = %q, want none", hint)
	}

	// A second certificate with the same name is refused as taken.
	if _, err := cg.GenerateClientCert(models.CreateClientRequest{Name: "laptop", P12Password: "long-enough-pass"}); !errors.Is(err, ErrClientNameTaken) {
		t.Errorf("a duplicate name: error = %v, want ErrClientNameTaken", err)
	}
	// The check before the key is made, when the table cannot be read.
	mustExec(t, db, `ALTER TABLE mtls_clients RENAME TO mtls_clients_gone`)
	if _, err := cg.GenerateClientCert(models.CreateClientRequest{Name: "phone", P12Password: "long-enough-pass"}); err == nil || !strings.Contains(err.Error(), "failed to check the client name") {
		t.Errorf("an unreadable client table: error = %v", err)
	}
}

// TestDuplicateNameRefusedAtInsert checks that a duplicate that lands after
// the name check is still reported as a taken name.
func TestDuplicateNameRefusedAtInsert(t *testing.T) {
	_, db, _ := newCA(t, "")
	mustExec(t, db, `INSERT INTO mtls_clients (id, name, cert, key, subject, created_at) VALUES ('a', 'dup', '', '', '', CURRENT_TIMESTAMP)`)
	_, err := db.Exec(`INSERT INTO mtls_clients (id, name, cert, key, subject, created_at) VALUES ('b', 'dup', '', '', '', CURRENT_TIMESTAMP)`)
	if err == nil || !isUniqueViolation(err) {
		t.Fatalf("a duplicate insert: error = %v, want a UNIQUE violation", err)
	}
	if isUniqueViolation(errors.New("disk full")) {
		t.Error("isUniqueViolation() took another error for a duplicate")
	}
}

// TestCAValidityLimit checks that a CA longer than ten years is refused, on
// creation and on rollover.
func TestCAValidityLimit(t *testing.T) {
	cg, _, base := newCA(t, "")
	tooLong := models.CreateCARequest{CommonName: "Forever CA", ValidityDays: MaxCAValidityDays + 1}
	if _, err := cg.GenerateCA(tooLong, base); !errors.Is(err, ErrRequestRefused) {
		t.Errorf("GenerateCA() for %d days: error = %v, want a refusal", tooLong.ValidityDays, err)
	}
	if _, err := cg.RolloverCA(models.RolloverCARequest{CreateCARequest: tooLong, OverlapDays: 5}); !errors.Is(err, ErrRequestRefused) {
		t.Errorf("RolloverCA() for %d days: error = %v, want a refusal", tooLong.ValidityDays, err)
	}
}
