package util

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func openRoot(t *testing.T) (string, *os.Root) {
	t.Helper()
	dir := t.TempDir()
	r, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatalf("open root: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return dir, r
}

func TestRootRelative(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "certs")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, root, target, want string
		outside                  bool
	}{
		{name: "a path under the root", root: root, target: filepath.Join(root, "ca", "ca.crt"), want: filepath.Join("ca", "ca.crt")},
		{name: "the root itself", root: root, target: root, want: "."},
		{name: "a root reached through a link", root: link, target: filepath.Join(resolved, "ca"), want: "ca"},
		{name: "a sibling", root: root, target: filepath.Join(base, "certs-other", "x"), outside: true},
		{name: "the parent", root: root, target: base, outside: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := RootRelative(tt.root, tt.target)
			if tt.outside {
				if !errors.Is(err, ErrOutsideRoot) {
					t.Errorf("RootRelative(%q, %q) = %q, %v; want ErrOutsideRoot", tt.root, tt.target, got, err)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Errorf("RootRelative(%q, %q) = %q, %v; want %q", tt.root, tt.target, got, err, tt.want)
			}
		})
	}
}

func TestCreateUniqueNeverOpensWhatIsThere(t *testing.T) {
	dir, r := openRoot(t)
	f, name, err := CreateUnique(r, ".", "file.%s.tmp", 0o600)
	if err != nil {
		t.Fatalf("CreateUnique: %v", err)
	}
	_ = f.Close()
	if !strings.HasPrefix(name, "file.") || !strings.HasSuffix(name, ".tmp") {
		t.Errorf("name = %q, want the pattern filled in", name)
	}

	// A pattern without a place for the random value names the same file
	// every time, so every try collides and none is opened.
	if err := os.WriteFile(filepath.Join(dir, "fixed"), []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := CreateUnique(r, ".", "fixed%.0s", 0o600); err == nil || !strings.Contains(err.Error(), "free name") {
		t.Errorf("CreateUnique over an existing name = %v, want no free name", err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "fixed")); string(got) != "kept" {
		t.Errorf("the existing file was changed: %q", got)
	}

	if _, _, err := CreateUnique(r, "missing", "x.%s", 0o600); err == nil {
		t.Error("CreateUnique in a missing folder succeeded")
	}
}

func TestWriteNewAndWriteFileAtomic(t *testing.T) {
	dir, r := openRoot(t)
	name, err := WriteNew(r, ".", "backup.%s", []byte("one"), 0o600)
	if err != nil {
		t.Fatalf("WriteNew: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, name)); string(got) != "one" {
		t.Errorf("WriteNew wrote %q", got)
	}
	if _, err := WriteNew(r, "missing", "x.%s", []byte("one"), 0o600); err == nil {
		t.Error("WriteNew in a missing folder succeeded")
	}

	if err := WriteFileAtomic(r, "ca.crt", []byte("first"), 0o644); err != nil {
		t.Fatalf("WriteFileAtomic: %v", err)
	}
	if err := WriteFileAtomic(r, "ca.crt", []byte("second"), 0o644); err != nil {
		t.Fatalf("WriteFileAtomic over the file: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "ca.crt")); string(got) != "second" {
		t.Errorf("ca.crt = %q, want the second write", got)
	}

	// A folder where the file should go cannot be replaced, and the scratch
	// file is taken away again.
	if err := os.Mkdir(filepath.Join(dir, "taken"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "taken", "keep"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileAtomic(r, "taken", []byte("x"), 0o644); err == nil {
		t.Error("WriteFileAtomic replaced a folder")
	}
	if leftovers, _ := filepath.Glob(filepath.Join(dir, "taken.tmp.*")); len(leftovers) != 0 {
		t.Errorf("scratch files left behind: %v", leftovers)
	}

	// A link out of the root is not followed.
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("untouched"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "escape")); err != nil {
		t.Fatal(err)
	}
	_ = WriteFileAtomic(r, "escape", []byte("changed"), 0o644)
	if got, _ := os.ReadFile(outside); string(got) != "untouched" {
		t.Errorf("a write through a link reached outside the root: %q", got)
	}
}
