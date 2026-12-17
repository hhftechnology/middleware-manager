package services

import (
	"errors"
	"os"
	"path/filepath"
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

// TestDeleteCAWhenItsFilesCannotBeRemoved checks that the delete still
// succeeds when its files cannot be reached: the database is what counts.
func TestDeleteCAWhenItsFilesCannotBeRemoved(t *testing.T) {
	t.Run("folder outside the root", func(t *testing.T) {
		cg, db, _ := newCA(t, "")
		mustExec(t, db, `UPDATE mtls_config SET certs_base_path = ? WHERE id = 1`, t.TempDir())
		if err := cg.DeleteCA(); err != nil {
			t.Fatalf("DeleteCA() error = %v", err)
		}
		if ca := mustQuery(t, db, `SELECT ca_cert FROM mtls_config WHERE id = 1`); ca != "" {
			t.Error("the CA is still stored")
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
		if err := cg.removeCAFiles(base); err == nil {
			t.Error("removeCAFiles() read a ca folder that is a file")
		}
		if err := cg.DeleteCA(); err != nil {
			t.Fatalf("DeleteCA() error = %v", err)
		}
	})
	t.Run("root folder gone", func(t *testing.T) {
		cg, _, base := newCA(t, "")
		cg.SetCertsRoot(filepath.Join(base, "gone"))
		if err := cg.removeCAFiles(filepath.Join(base, "gone")); err == nil {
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
		if err := cg.removeCAFiles(base); err == nil {
			t.Error("removeCAFiles() reported no failure in a read-only folder")
		}
	})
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
