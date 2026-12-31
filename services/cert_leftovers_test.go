package services

import (
	"context"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/models"
)

// caFiles lists the content-addressed bundles in a ca folder.
func caFiles(t *testing.T, base string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(base, "ca", "ca-*.crt"))
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// TestCleanupNeverTouchesANewCA checks that trying again to remove what a
// delete left removes only the deleted CA's files: a CA made in the same
// folder since, its clients and its files all stay.
func TestCleanupNeverTouchesANewCA(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root removes files from a read-only folder")
	}
	cg, db, base := newCA(t, "")
	oldFiles := caFiles(t, base)
	caDir := filepath.Join(base, "ca")
	if err := os.Chmod(caDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(caDir, 0o755) })
	var left *CAFilesLeftError
	if err := cg.DeleteCA(); !errors.As(err, &left) {
		t.Fatalf("DeleteCA() error = %v, want the files left reported", err)
	}
	if err := os.Chmod(caDir, 0o755); err != nil {
		t.Fatal(err)
	}

	config, err := cg.CreateCA(models.CreateCARequest{CommonName: "Next CA", ValidityDays: 30})
	if err != nil {
		t.Fatalf("CreateCA() error = %v", err)
	}
	if config.CertsBasePath != base {
		t.Fatalf("the new CA was made in %q, want %q", config.CertsBasePath, base)
	}
	client := issue(t, cg, "phone")
	if got, _ := cg.GetConfig(); !slices.Equal(got.CAFilesLeft, []string{base}) {
		t.Fatalf("folders left shown = %q, want %q", got.CAFilesLeft, base)
	}

	if err := cg.CleanupCAFiles(); err != nil {
		t.Fatalf("CleanupCAFiles() error = %v", err)
	}
	for _, file := range oldFiles {
		if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the deleted CA's file %s is still there: %v", file, err)
		}
	}
	if _, err := os.Stat(config.CACertPath); err != nil {
		t.Errorf("the new CA's file was removed: %v", err)
	}
	for _, name := range []string{"ca.crt", crlFileName} {
		if _, err := os.Stat(filepath.Join(caDir, name)); err != nil {
			t.Errorf("the new CA's %s was removed: %v", name, err)
		}
	}
	if got, err := cg.GetClient(client.ID); err != nil || got == nil {
		t.Errorf("the new CA's client is gone: %v", err)
	}
	if ca := mustQuery(t, db, `SELECT ca_cert FROM mtls_config WHERE id = 1`); ca == "" {
		t.Error("the cleanup removed the new CA")
	}
	if got, _ := cg.GetConfig(); len(got.CAFilesLeft) != 0 {
		t.Errorf("folders left shown after the cleanup = %q", got.CAFilesLeft)
	}
	// With nothing left, a cleanup has nothing to do.
	if err := cg.CleanupCAFiles(); err != nil {
		t.Errorf("a second CleanupCAFiles() error = %v", err)
	}
}

// TestDeleteLeavesAnotherInstallsFiles checks that a delete removes only the
// files of the CA it deletes, when a second installation writes its own CA
// into the same folder.
func TestDeleteLeavesAnotherInstallsFiles(t *testing.T) {
	cg, _, base := newCA(t, "")
	mine := caFiles(t, base)
	other := NewCertGenerator(newTestSQLDB(t))
	other.SetCertsRoot(cg.certsRoot)
	theirs, err := other.GenerateCA(models.CreateCARequest{CommonName: "Their CA", ValidityDays: 30}, base)
	if err != nil {
		t.Fatal(err)
	}
	unreadable := filepath.Join(base, "ca", "ca-0123456789abcdef.crt")
	if err := os.WriteFile(unreadable, []byte("not a certificate"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := cg.DeleteCA(); err != nil {
		t.Fatalf("DeleteCA() error = %v", err)
	}
	for _, file := range mine {
		if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the deleted CA's file %s is still there: %v", file, err)
		}
	}
	for _, file := range []string{theirs.CACertPath, unreadable, filepath.Join(base, "ca", "ca.crt"), filepath.Join(base, "ca", crlFileName)} {
		if _, err := os.Stat(file); err != nil {
			t.Errorf("a file of the other installation was removed: %v", err)
		}
	}
}

// TestAFolderThatCannotBeResolvedIsKept checks that a folder whose path
// cannot be resolved for now, here for a missing permission, stays listed,
// so a cleanup once it can be reached removes its files.
func TestAFolderThatCannotBeResolvedIsKept(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads folders without permission")
	}
	cg, db, base := newCA(t, "")
	root := filepath.Dir(base)
	ctx := context.Background()
	archived, err := cg.UpdateCertsBasePath(ctx, "archive/certs")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cg.UpdateCertsBasePath(ctx, "current"); err != nil {
		t.Fatal(err)
	}
	archivedFiles := caFiles(t, archived)
	if len(archivedFiles) == 0 {
		t.Fatal("no CA file in the folder moved out of")
	}
	archive := filepath.Join(root, "archive")
	if err := os.Chmod(archive, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(archive, 0o755) })

	var left *CAFilesLeftError
	if err := cg.DeleteCA(); !errors.As(err, &left) || !slices.Contains(left.Folders, archived) {
		t.Fatalf("DeleteCA() error = %v, want %q reported", err, archived)
	}
	if got := folderNames(parseFilesLeft(mustQuery(t, db, `SELECT ca_files_left FROM mtls_config WHERE id = 1`))); !slices.Equal(got, []string{archived}) {
		t.Fatalf("folders still to clean = %q, want %q", got, archived)
	}
	if err := os.Chmod(archive, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := cg.CleanupCAFiles(); err != nil {
		t.Fatalf("CleanupCAFiles() error = %v", err)
	}
	for _, file := range archivedFiles {
		if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is still there after the cleanup: %v", file, err)
		}
	}
}

// TestAMoveThatIsNotSavedLeavesNoUntrackedFile checks that a move which
// writes the CA under the new folder and then cannot save it still leaves
// that folder where deleting the CA finds it.
func TestAMoveThatIsNotSavedLeavesNoUntrackedFile(t *testing.T) {
	cg, db, base := newCA(t, "")
	mustExec(t, db, `CREATE TRIGGER refuse_move BEFORE UPDATE OF certs_base_path ON mtls_config BEGIN SELECT RAISE(FAIL, 'refused'); END`)
	dest := filepath.Join(filepath.Dir(base), "dest")
	if _, err := cg.UpdateCertsBasePath(context.Background(), "dest"); err == nil {
		t.Fatal("UpdateCertsBasePath() saved the move despite the refusal")
	}
	written := caFiles(t, dest)
	if len(written) == 0 {
		t.Fatal("the move wrote no CA file to test with")
	}
	if got := parseRetiredPaths(mustQuery(t, db, `SELECT retired_certs_paths FROM mtls_config WHERE id = 1`)); !slices.Equal(got, []string{dest}) {
		t.Fatalf("folders recorded = %q, want %q", got, dest)
	}
	mustExec(t, db, `DROP TRIGGER refuse_move`)
	if err := cg.DeleteCA(); err != nil {
		t.Fatalf("DeleteCA() error = %v", err)
	}
	for _, file := range written {
		if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the file the failed move wrote is still there: %v", err)
		}
	}
	// The record is matched on the CA, so one replaced meanwhile is not
	// given a folder written for the one before it.
	cg2, db2, _ := newCA(t, "")
	mustExec(t, db2, `CREATE TRIGGER swap_ca BEFORE UPDATE OF retired_certs_paths ON mtls_config BEGIN SELECT RAISE(IGNORE); END`)
	if _, err := cg2.UpdateCertsBasePath(context.Background(), "elsewhere"); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Errorf("UpdateCertsBasePath() when the record matches no CA = %v, want the change reported", err)
	}
}

// TestCreateCAUsesTheFolderSetWhenItIsSaved checks that a CA is made in the
// certificates folder set when it is saved, not the one set when the request
// came in, and that a folder changed by another process meanwhile stops the
// save.
func TestCreateCAUsesTheFolderSetWhenItIsSaved(t *testing.T) {
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)
	root := t.TempDir()
	cg.SetCertsRoot(root)
	if _, err := cg.CreateCA(models.CreateCARequest{CommonName: "Home CA"}); !errors.Is(err, ErrCertsPathRefused) {
		t.Fatalf("CreateCA() with the default folder outside the root = %v, want ErrCertsPathRefused", err)
	}
	if _, err := cg.UpdateCertsBasePath(context.Background(), "first"); err != nil {
		t.Fatal(err)
	}

	// A folder change saved while the keys are made is the one used.
	cg.mu.Lock()
	done := make(chan error, 1)
	var made *models.MTLSConfig
	go func() {
		var err error
		made, err = cg.CreateCA(models.CreateCARequest{CommonName: "Home CA", ValidityDays: 30})
		done <- err
	}()
	second := filepath.Join(root, "second")
	mustExec(t, db, `UPDATE mtls_config SET certs_base_path = ? WHERE id = 1`, second)
	cg.mu.Unlock()
	if err := <-done; err != nil {
		t.Fatalf("CreateCA() error = %v", err)
	}
	if made.CertsBasePath != second {
		t.Errorf("the CA was made in %q, want the folder set when it was saved, %q", made.CertsBasePath, second)
	}

	// A change by another process between choosing the folder and saving stops it.
	cg2 := NewCertGenerator(newTestSQLDB(t))
	cg2.SetCertsRoot(root)
	if _, err := cg2.UpdateCertsBasePath(context.Background(), "third"); err != nil {
		t.Fatal(err)
	}
	beforeCASaved = func() { mustExec(t, cg2.db, `UPDATE mtls_config SET certs_base_path = 'elsewhere' WHERE id = 1`) }
	t.Cleanup(func() { beforeCASaved = func() {} })
	if _, err := cg2.CreateCA(models.CreateCARequest{CommonName: "Home CA", ValidityDays: 30}); !errors.Is(err, ErrCertsFolderChanged) {
		t.Errorf("CreateCA() when the folder changed before the save = %v, want ErrCertsFolderChanged", err)
	}
	if ca := mustQuery(t, cg2.db, `SELECT ca_cert FROM mtls_config WHERE id = 1`); ca != "" {
		t.Error("a CA was saved for a folder that is no longer set")
	}
}

// TestReplacingACAKeepsItsFoldersToClean checks that a CA made over another
// records the old CA's folders, so a cleanup removes its files and keeps the
// new CA's.
func TestReplacingACAKeepsItsFoldersToClean(t *testing.T) {
	cg, _, base := newCA(t, "")
	oldFiles := caFiles(t, base)
	config, err := cg.GenerateCA(models.CreateCARequest{CommonName: "Replacement", ValidityDays: 30}, base)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := cg.GetConfig(); !slices.Equal(got.CAFilesLeft, []string{base}) {
		t.Fatalf("folders left shown = %q, want %q", got.CAFilesLeft, base)
	}
	if err := cg.CleanupCAFiles(); err != nil {
		t.Fatalf("CleanupCAFiles() error = %v", err)
	}
	for _, file := range oldFiles {
		if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the replaced CA's file %s is still there: %v", file, err)
		}
	}
	if _, err := os.Stat(config.CACertPath); err != nil {
		t.Errorf("the new CA's file was removed: %v", err)
	}
}

// TestCAIdentityOwnsOnlyItsFiles checks what counts as a CA's own file.
func TestCAIdentityOwnsOnlyItsFiles(t *testing.T) {
	cg, _, base := newCA(t, "")
	id := currentIdentity(t, cg)
	other, _, otherBase := newCA(t, "")
	bundle, err := os.ReadFile(caFiles(t, base)[0])
	if err != nil {
		t.Fatal(err)
	}
	list, err := os.ReadFile(filepath.Join(base, "ca", crlFileName))
	if err != nil {
		t.Fatal(err)
	}
	otherList, err := os.ReadFile(filepath.Join(otherBase, "ca", crlFileName))
	if err != nil {
		t.Fatal(err)
	}
	broken := pem.EncodeToMemory(&pem.Block{Type: "X509 CRL", Bytes: []byte("nope")})
	for _, tc := range []struct {
		name string
		id   *caIdentity
		file string
		data []byte
		want bool
	}{
		{"its bundle", id, "ca.crt", bundle, true},
		{"its list", id, crlFileName, list, true},
		{"another CA's list", id, crlFileName, otherList, false},
		{"another CA's bundle", currentIdentity(t, other), "ca.crt", bundle, false},
		{"a list under a bundle's name", id, "ca.crt", list, false},
		{"a bundle under a list's name", id, crlFileName, bundle, false},
		{"a list that cannot be read", id, crlFileName, broken, false},
		{"not PEM", id, "ca.crt", []byte("text"), false},
		{"no identity", identityOf(""), "ca.crt", bundle, false},
	} {
		if got := tc.id.owns(tc.file, tc.data); got != tc.want {
			t.Errorf("%s: owns() = %v, want %v", tc.name, got, tc.want)
		}
	}
	if !identityOf("not a certificate").empty() {
		t.Error("an identity made of no certificate is not empty")
	}
	if got := parseFilesLeft("not json"); got != nil {
		t.Errorf("parseFilesLeft() of a broken value = %v, want none", got)
	}
	if got := parseFilesLeft(`[{"folder":"a","ca":""},{"folder":"","ca":"x"},{"folder":"b","ca":"x"}]`); len(got) != 1 || got[0].Folder != "b" {
		t.Errorf("parseFilesLeft() = %v, want only the complete entry", got)
	}
	if got := filesLeftFor(nil, []string{"a"}, identityOf("")); got != nil {
		t.Errorf("filesLeftFor() with no identity = %v, want none", got)
	}
	if got := filesLeftFor(nil, []string{"a", "a", ""}, id); len(got) != 1 {
		t.Errorf("filesLeftFor() = %v, want one entry", got)
	}
	if got := folderNames([]caFilesLeft{{Folder: "a"}, {Folder: "a"}, {Folder: "b"}}); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("folderNames() = %v", got)
	}
}

// TestDeletingWithoutACARecordNamesItsFolders checks that folders recorded
// with no CA to match their files against are named for removal by hand,
// not cleaned, and then forgotten.
func TestDeletingWithoutACARecordNamesItsFolders(t *testing.T) {
	cg, db, base := newCA(t, "")
	mustExec(t, db, `UPDATE mtls_config SET ca_cert = '', ca_root_cert = '', previous_ca_cert = '', retired_certs_paths = ? WHERE id = 1`, encodeRetiredPaths([]string{base}))
	var left *CAFilesLeftError
	if err := cg.DeleteCA(); !errors.As(err, &left) || !slices.Equal(left.Folders, []string{base}) {
		t.Fatalf("DeleteCA() error = %v, want %q named", err, base)
	}
	if len(caFiles(t, base)) == 0 {
		t.Error("files were removed with no CA to match them against")
	}
	if err := cg.DeleteCA(); err != nil {
		t.Errorf("a second DeleteCA() error = %v, want the folder forgotten", err)
	}
}

// TestCleanupReportsAFailedRead checks that a cleanup that cannot read its
// list reports it.
func TestCleanupReportsAFailedRead(t *testing.T) {
	cg, db, _ := newCA(t, "")
	mustExec(t, db, `ALTER TABLE mtls_config RENAME COLUMN ca_files_left TO gone`)
	if err := cg.CleanupCAFiles(); err == nil || !strings.Contains(err.Error(), "folders still to clean") {
		t.Errorf("CleanupCAFiles() = %v, want the failed read reported", err)
	}
}
