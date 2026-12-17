package services

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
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

func TestRetiredFoldersAreBounded(t *testing.T) {
	value := ""
	for i := range maxRetiredPaths + 4 {
		value = withRetiredPath(value, fmt.Sprintf("/certs/%d", i), "/certs/now")
	}
	paths := splitRetiredPaths(value)
	if len(paths) != maxRetiredPaths || paths[0] != "/certs/4" {
		t.Errorf("kept %d folders starting at %q, want the newest %d", len(paths), paths[0], maxRetiredPaths)
	}
	// Moving back to a remembered folder takes it off the list, and a folder
	// is listed once.
	value = withRetiredPath(value, "/certs/now", "/certs/7")
	value = withRetiredPath(value, "/certs/now", "/certs/7")
	if strings.Contains(value, "/certs/7\n") || strings.HasSuffix(value, "/certs/7") {
		t.Errorf("the folder in use is still listed: %q", value)
	}
	if strings.Count(value, "/certs/now") != 1 {
		t.Errorf("a folder is listed twice: %q", value)
	}
	if withRetiredPath("", "", "/x") != "" || withRetiredPath("", "/x", "/x") != "" {
		t.Error("an empty or current folder was listed")
	}
}

// TestMovingFromAFolderOutsideTheRootStillCleansTheNewOne covers a root that
// changed after the CA was saved: the old folder may not be touched, but a
// stale list in the new folder is still removed.
func TestMovingFromAFolderOutsideTheRootStillCleansTheNewOne(t *testing.T) {
	cg, db, _ := newCA(t, "a long passphrase")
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
	if err := os.WriteFile(staleList, []byte("stale"), 0o600); err != nil {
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
	var retired string
	if err := db.QueryRow(`SELECT retired_certs_paths FROM mtls_config WHERE id = 1`).Scan(&retired); err != nil || retired != "" {
		t.Errorf("a folder outside the root was remembered: %q, %v", retired, err)
	}
}
