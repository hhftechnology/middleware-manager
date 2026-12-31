package services

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/models"
)

// blockWrites makes every statement of kind ("UPDATE" or "DELETE") on table
// fail until the returned function is called.
func blockWrites(t *testing.T, db *sql.DB, kind, table string) func() {
	t.Helper()
	name := "block_" + strings.ToLower(kind) + "_" + table
	if _, err := db.Exec(`CREATE TRIGGER ` + name + ` BEFORE ` + kind + ` ON ` + table +
		` BEGIN SELECT RAISE(ABORT, 'blocked by the test'); END`); err != nil {
		t.Fatalf("creating trigger: %v", err)
	}
	return func() {
		if _, err := db.Exec(`DROP TRIGGER ` + name); err != nil {
			t.Fatalf("dropping trigger: %v", err)
		}
	}
}

func newCAGenerator(t *testing.T) (*CertGenerator, *sql.DB, string) {
	t.Helper()
	root := t.TempDir()
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)
	cg.SetCertsRoot(root)
	if _, err := cg.GenerateCA(models.CreateCARequest{CommonName: "Test CA", ValidityDays: 30}, filepath.Join(root, "certs")); err != nil {
		t.Fatal(err)
	}
	return cg, db, root
}

func TestEnableMTLSRequiresSavedChange(t *testing.T) {
	cg, db, _ := newCAGenerator(t)
	mustExec(t, db, `CREATE TRIGGER refuse_enable BEFORE UPDATE OF enabled ON mtls_config
		BEGIN SELECT RAISE(IGNORE); END`)
	if err := cg.EnableMTLS(); err == nil {
		t.Fatal("reported enabled when no CA row was updated")
	}
}

func TestCertGeneratorReportsFailedWrites(t *testing.T) {
	cg, db, _ := newCAGenerator(t)
	ctx := context.Background()

	unblock := blockWrites(t, db, "UPDATE", "mtls_config")
	if err := cg.EnableMTLS(); err == nil || !strings.Contains(err.Error(), "failed to enable mTLS") {
		t.Errorf("EnableMTLS() = %v, want the write error", err)
	}
	if err := cg.DeleteCA(); err == nil || !strings.Contains(err.Error(), "failed to reset CA config") {
		t.Errorf("DeleteCA() = %v, want the reset error", err)
	}
	if _, err := cg.UpdateCertsBasePath(ctx, "moved"); err == nil || !strings.Contains(err.Error(), "failed to update certs base path") {
		t.Errorf("UpdateCertsBasePath() = %v, want the write error", err)
	}
	unblock()

	if _, err := cg.GenerateClientCert(models.CreateClientRequest{Name: "laptop", ValidityDays: 2, P12Password: "test-pass-1234"}); err != nil {
		t.Fatal(err)
	}
	unblock = blockWrites(t, db, "DELETE", "mtls_clients")
	if err := cg.DeleteCA(); err == nil || !strings.Contains(err.Error(), "failed to delete clients") {
		t.Errorf("DeleteCA() = %v, want the client delete error", err)
	}
	unblock()
	if err := cg.DeleteCA(); err != nil {
		t.Fatalf("DeleteCA() after the faults = %v", err)
	}
}

func TestMovingTheFolderWithoutACAReportsAFailedWrite(t *testing.T) {
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)
	cg.SetCertsRoot(t.TempDir())
	defer blockWrites(t, db, "UPDATE", "mtls_config")()
	if _, err := cg.UpdateCertsBasePath(context.Background(), "elsewhere"); err == nil || !strings.Contains(err.Error(), "failed to update certs base path") {
		t.Errorf("UpdateCertsBasePath() = %v, want the write error", err)
	}
}

func TestCAFileThatCannotBeWritten(t *testing.T) {
	cg, _, root := newCAGenerator(t)
	config, err := cg.GetConfig()
	if err != nil {
		t.Fatal(err)
	}

	// A folder where the CA file belongs: switching mTLS on still works,
	// since the CA is kept in the database, and only a warning is logged.
	target := filepath.Join(config.CertsBasePath, "ca", "ca.crt")
	if err := os.RemoveAll(target); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(target, "inside"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := cg.EnableMTLS(); err != nil {
		t.Errorf("EnableMTLS() = %v, want it on despite the file", err)
	}

	// Moving to a folder whose CA file cannot be written leaves the paths
	// as they were.
	blocked := filepath.Join(root, "blocked", "ca", "ca.crt")
	if err := os.MkdirAll(filepath.Join(blocked, "inside"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := cg.UpdateCertsBasePath(context.Background(), "blocked"); err == nil || !strings.Contains(err.Error(), "failed to write CA certificate") {
		t.Errorf("UpdateCertsBasePath() = %v, want the CA write error", err)
	}
	after, err := cg.GetConfig()
	if err != nil {
		t.Fatal(err)
	}
	if after.CertsBasePath != config.CertsBasePath || after.CACertPath != config.CACertPath {
		t.Errorf("paths changed to %q and %q after a failed move", after.CertsBasePath, after.CACertPath)
	}
}
