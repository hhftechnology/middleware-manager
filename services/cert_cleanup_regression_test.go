package services

import (
	"crypto/x509"
	"database/sql"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestMovingToAliasKeepsOriginalFolderInCleanup(t *testing.T) {
	cg, _, base := newCA(t, "")
	alias := filepath.Join(filepath.Dir(base), "alias")
	if err := os.Symlink(filepath.Base(base), alias); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	lists := caFiles(t, base)
	if len(lists) == 0 {
		t.Fatal("no trust bundle was published")
	}
	if _, err := cg.UpdateCertsBasePath(t.Context(), alias); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(base, "ca", crlFileName)); err != nil {
		t.Fatalf("alias move removed the current CRL: %v", err)
	}
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err := cg.DeleteCA(); err != nil {
		t.Fatal(err)
	}
	for _, file := range lists {
		if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("original trust file survives deleting the CA: %q (%v)", file, err)
		}
	}
}

func TestMovePreservesNewCRLIfAlternateCleanupFails(t *testing.T) {
	cg, _, base := newCA(t, "")
	dst := filepath.Join(filepath.Dir(base), "new")
	alternate := filepath.Join(dst, "ca", previousCRLFileName)
	if err := os.MkdirAll(alternate, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(alternate, "keep"), []byte("not a CRL"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := cg.UpdateCertsBasePath(t.Context(), dst); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dst, "ca", crlFileName))
	if err != nil {
		t.Fatalf("new CRL was not preserved on disk: %v", err)
	}
	block, _ := pem.Decode(data)
	if block == nil {
		t.Fatal("the CRL has no PEM block")
	}
	if _, err := x509.ParseRevocationList(block.Bytes); err != nil {
		t.Fatalf("new CRL is invalid: %v", err)
	}
}

func TestCleanupProgressDoesNotOverwriteConcurrentRecord(t *testing.T) {
	cg, db, base := newCA(t, "")
	var snapshot sql.NullString
	if err := db.QueryRow(`SELECT ca_files_left FROM mtls_config WHERE id = 1`).Scan(&snapshot); err != nil {
		t.Fatal(err)
	}
	newPending := encodeFilesLeft(filesLeftFor(nil, []string{base}, currentIdentity(t, cg)))
	mustExec(t, db, `UPDATE mtls_config SET ca_files_left = ? WHERE id = 1`, newPending)
	var left *CAFilesLeftError
	if err := cg.cleanFilesLeftLocked(parseFilesLeft(snapshot.String), nil, snapshot); !errors.As(err, &left) || left.ProgressErr == nil || len(left.Folders) != 0 {
		t.Fatalf("stale cleanup returned %v; want only a bookkeeping failure", err)
	}
	if got := mustQuery(t, db, `SELECT ca_files_left FROM mtls_config WHERE id = 1`); got != newPending {
		t.Fatal("newly recorded pending cleanup was overwritten")
	}
}
