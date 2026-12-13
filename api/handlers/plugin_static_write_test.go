package handlers

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// TestWriteTraefikStaticConfigOnASingleFileMount checks the write when the
// rename over the file is refused: a mount of the file alone answers EBUSY,
// and one across devices EXDEV. The file is rewritten where it stands, keeps
// its inode, and no temporary file is left. Any other rename error is
// returned, with the file untouched and no temporary file left either.
func TestWriteTraefikStaticConfigOnASingleFileMount(t *testing.T) {
	tests := []struct {
		name      string
		renameErr error
		wantErr   bool
	}{
		{"a single-file bind mount (EBUSY)", &os.LinkError{Op: "rename", Err: syscall.EBUSY}, false},
		{"another device (EXDEV)", &os.LinkError{Op: "rename", Err: syscall.EXDEV}, false},
		{"permission denied", &os.LinkError{Op: "rename", Err: syscall.EACCES}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "traefik.yml")
			const before = "entryPoints: {}\n"
			if err := os.WriteFile(path, []byte(before), 0o644); err != nil {
				t.Fatal(err)
			}
			inode := func() uint64 {
				info, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				return info.Sys().(*syscall.Stat_t).Ino
			}
			was := inode()
			old := renameFile
			renameFile = func(string, string) error { return tt.renameErr }
			t.Cleanup(func() { renameFile = old })

			handler := NewPluginHandler(nil, path, nil)
			err := handler.writeTraefikStaticConfig(path, map[string]interface{}{
				"experimental": map[string]interface{}{"plugins": map[string]interface{}{
					"geoblock": map[string]interface{}{"moduleName": "github.com/PascalMinder/geoblock", "version": "v0.3.3"},
				}},
			})
			raw, _ := os.ReadFile(path)
			if tt.wantErr {
				var linkErr *os.LinkError
				if !errors.As(tt.renameErr, &linkErr) {
					t.Fatalf("the test's rename error %v is not an *os.LinkError", tt.renameErr)
				}
				if err == nil || !errors.Is(err, linkErr.Err) {
					t.Fatalf("error = %v, want the rename error", err)
				}
				if string(raw) != before {
					t.Errorf("the file changed after a refused write: %q", raw)
				}
			} else {
				if err != nil {
					t.Fatalf("error = %v, want the file written in place", err)
				}
				if !strings.Contains(string(raw), "PascalMinder/geoblock") {
					t.Errorf("the new content is not in the file: %q", raw)
				}
				if inode() != was {
					t.Error("the file was replaced, not rewritten where it stands")
				}
			}
			if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
				t.Errorf("the temporary file was left behind (%v)", err)
			}
		})
	}
}

// TestWriteInPlaceReportsAFileItCannotOpen covers the fallback's own failure.
func TestWriteInPlaceReportsAFileItCannotOpen(t *testing.T) {
	if err := writeInPlace(filepath.Join(t.TempDir(), "missing", "traefik.yml"), []byte("x")); err == nil {
		t.Fatal("writeInPlace() = nil for a file that does not exist")
	}
}
