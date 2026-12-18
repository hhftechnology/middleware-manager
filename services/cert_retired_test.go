package services

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestOnlyGeneratedCAFilesAreTaken(t *testing.T) {
	for name, want := range map[string]bool{
		"ca.crt":                   true,
		crlFileName:                true,
		previousCRLFileName:        true,
		"ca-0123456789abcdef.crt":  true,
		"ca-backup.crt":            false,
		"ca-0123456789ABCDEF.crt":  false,
		"ca-0123456789abcdef0.crt": false,
		"ca-0123456789abcdef.pem":  false,
		"notes.txt":                false,
	} {
		if got := isCAFileName(name); got != want {
			t.Errorf("isCAFileName(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestDeletingACAClearsTheFoldersItWasMovedOutOf(t *testing.T) {
	cg, _, root := newCAGenerator(t)
	ctx := context.Background()
	first := filepath.Join(root, "certs", "ca")
	firstFiles, err := filepath.Glob(filepath.Join(first, "ca-*.crt"))
	if err != nil || len(firstFiles) == 0 {
		t.Fatalf("no CA bundle in the first folder: %v %v", firstFiles, err)
	}
	backup := filepath.Join(first, "ca-backup.crt")
	if err := os.WriteFile(backup, []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := cg.UpdateCertsBasePath(ctx, "second"); err != nil {
		t.Fatal(err)
	}
	// Moving leaves the old trust files, which something may still read.
	for _, file := range firstFiles {
		if _, err := os.Stat(file); err != nil {
			t.Fatalf("a move removed the old trust file %s: %v", file, err)
		}
	}
	if _, err := cg.UpdateCertsBasePath(ctx, "third"); err != nil {
		t.Fatal(err)
	}

	if err := cg.DeleteCA(); err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{"certs", "second", "third"} {
		left, _ := filepath.Glob(filepath.Join(root, folder, "ca", "ca-*.crt"))
		for _, file := range left {
			if file != backup {
				t.Errorf("deleting the CA left %s", file)
			}
		}
	}
	if _, err := os.Stat(backup); err != nil {
		t.Errorf("a file the operator put there was removed: %v", err)
	}
	var retired string
	if err := cg.db.QueryRow(`SELECT retired_certs_paths FROM mtls_config WHERE id = 1`).Scan(&retired); err != nil || retired != "" {
		t.Errorf("retired folders after the delete = %q, %v, want none", retired, err)
	}
}

func TestEveryRetiredFolderIsKept(t *testing.T) {
	var paths []string
	for i := range 40 {
		paths = withRetiredPath(paths, fmt.Sprintf("/certs/%d", i), "/certs/now")
	}
	// None is dropped, however many: each may still hold trust files.
	if len(paths) != 40 || paths[0] != "/certs/0" || paths[39] != "/certs/39" {
		t.Errorf("kept %d folders, %q ... , want all 40 in order", len(paths), paths[:1])
	}
	// Moving back to a remembered folder takes it off the list, and a folder
	// is listed once.
	paths = withRetiredPath(paths, "/certs/now", "/certs/7")
	paths = withRetiredPath(paths, "/certs/now", "/certs/7")
	if slices.Contains(paths, "/certs/7") {
		t.Errorf("the folder in use is still listed: %q", paths)
	}
	if n := len(slices.DeleteFunc(slices.Clone(paths), func(p string) bool { return p != "/certs/now" })); n != 1 {
		t.Errorf("a folder is listed %d times: %q", n, paths)
	}
	if withRetiredPath(nil, "", "/x") != nil || withRetiredPath(nil, "/x", "/x") != nil {
		t.Error("an empty or current folder was listed")
	}
}

func TestRetiredFolderNamesAreKeptExactly(t *testing.T) {
	names := []string{" leading space", "trailing space ", "two\nlines", "/certs/plain"}
	if got := parseRetiredPaths(encodeRetiredPaths(names)); !slices.Equal(got, names) {
		t.Errorf("read back %q, want %q", got, names)
	}
	if encodeRetiredPaths(nil) != "" || parseRetiredPaths("") != nil {
		t.Error("no folders is not stored as an empty value")
	}
	// An earlier build kept one folder a line.
	if got := parseRetiredPaths("/certs/a\n\n/certs/b c"); !slices.Equal(got, []string{"/certs/a", "/certs/b c"}) {
		t.Errorf("read the old form as %q", got)
	}
}

func TestAMoveSavesTheFolderItLeftWithTheNewFolder(t *testing.T) {
	cg, _, root := newCAGenerator(t)
	ctx := context.Background()
	if _, err := cg.UpdateCertsBasePath(ctx, "second"); err != nil {
		t.Fatal(err)
	}
	var retired string
	if err := cg.db.QueryRow(`SELECT retired_certs_paths FROM mtls_config WHERE id = 1`).Scan(&retired); err != nil {
		t.Fatal(err)
	}
	if got := parseRetiredPaths(retired); !slices.Equal(got, []string{filepath.Join(root, "certs")}) {
		t.Errorf("folders moved out of = %q, want the first folder", got)
	}
	// A move refused because the CA changed saves nothing, the folder it
	// would have left included.
	if _, err := cg.db.Exec(`UPDATE mtls_config SET ca_cert = 'another' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if err := cg.saveMovedFolder(ctx, filepath.Join(root, "third"), "x", "not the stored CA", filepath.Join(root, "second")); err == nil {
		t.Fatal("a move for a CA that changed was saved")
	}
	var after string
	if err := cg.db.QueryRow(`SELECT retired_certs_paths FROM mtls_config WHERE id = 1`).Scan(&after); err != nil || after != retired {
		t.Errorf("folders moved out of after a refused move = %q, %v, want %q", after, err, retired)
	}
}

// TestMovingFromAFolderOutsideTheRootStillCleansTheNewOne covers a root that
// changed after the CA was saved: the old folder may not be touched, but a
// stale list in the new folder is still removed.
func TestMovingFromAFolderOutsideTheRootStillCleansTheNewOne(t *testing.T) {
	cg, db, base := newCA(t, "a long passphrase")
	// A list this CA signed, so one it owns, kept before signing is stopped.
	ownList, err := os.ReadFile(filepath.Join(base, "ca", crlFileName))
	if err != nil {
		t.Fatal(err)
	}
	cg.SetKeyPassphrase(nil)
	outside := t.TempDir()
	outsideList := filepath.Join(outside, "ca", crlFileName)
	if err := os.MkdirAll(filepath.Dir(outsideList), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outsideList, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE mtls_config SET certs_base_path = ? WHERE id = 1`, outside); err != nil {
		t.Fatal(err)
	}
	dest, err := cg.certsDir("dest")
	if err != nil {
		t.Fatal(err)
	}
	staleList := filepath.Join(dest, "ca", crlFileName)
	if err := os.MkdirAll(filepath.Dir(staleList), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(staleList, ownList, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := cg.UpdateCertsBasePath(context.Background(), "dest"); err != nil {
		t.Fatalf("UpdateCertsBasePath() = %v", err)
	}
	if _, err := os.Stat(staleList); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the stale list in the new folder is still there: %v", err)
	}
	if _, err := os.Stat(outsideList); err != nil {
		t.Errorf("a file outside the certificates root was touched: %v", err)
	}
	// The folder outside the root is remembered, so deleting the CA can name
	// it, but its files are never touched.
	var retired string
	if err := db.QueryRow(`SELECT retired_certs_paths FROM mtls_config WHERE id = 1`).Scan(&retired); err != nil {
		t.Fatal(err)
	}
	if got := parseRetiredPaths(retired); !slices.Equal(got, []string{outside}) {
		t.Fatalf("folders moved out of = %q, want the folder outside the root", got)
	}
	err = cg.DeleteCA()
	var left *CAFilesLeftError
	if !errors.As(err, &left) || !slices.Equal(left.Folders, []string{outside}) {
		t.Fatalf("DeleteCA() error = %v, want the folder outside the root named", err)
	}
	if _, err := os.Stat(outsideList); err != nil {
		t.Errorf("deleting the CA touched a file outside the certificates root: %v", err)
	}
	if err := db.QueryRow(`SELECT retired_certs_paths FROM mtls_config WHERE id = 1`).Scan(&retired); err != nil || retired != "" {
		t.Errorf("folders moved out of after the delete = %q, %v, want none", retired, err)
	}
	if left := mustQuery(t, db, `SELECT ca_files_left FROM mtls_config WHERE id = 1`); left != "" {
		t.Errorf("folders still to clean after the delete = %q, want none", left)
	}
}
