package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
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
			renameFile = func(*os.Root, string, string) error { return tt.renameErr }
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
			if left, _ := filepath.Glob(path + ".tmp*"); len(left) != 0 {
				t.Errorf("the temporary file was left behind: %v", left)
			}
		})
	}
}

// TestWriteInPlaceReportsAFileItCannotOpen covers the fallback's own failure.
func TestWriteInPlaceReportsAFileItCannotOpen(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := writeInPlace(root, filepath.Join("missing", "traefik.yml"), []byte("x")); err == nil {
		t.Fatal("writeInPlace() = nil for a file that does not exist")
	}
}

// TestStaticConfigWriteDoesNotFollowLinks covers links planted in the
// configured directory: at the old backup and temporary names, which are no
// longer used, and at the file itself pointing outside. Nothing is written
// outside the directory.
func TestStaticConfigWriteDoesNotFollowLinks(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	path := filepath.Join(dir, "traefik.yml")
	if err := os.WriteFile(path, []byte("entryPoints: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"traefik.yml.tmp", "traefik.yml.bak." + time.Now().Format("20060102150405")} {
		if err := os.Symlink(filepath.Join(outside, name), filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	handler := NewPluginHandler(nil, path, nil)
	plugins := map[string]interface{}{"experimental": map[string]interface{}{"plugins": map[string]interface{}{
		"geoblock": map[string]interface{}{"moduleName": "github.com/PascalMinder/geoblock", "version": "v0.3.3"},
	}}}
	if err := handler.writeTraefikStaticConfig(path, plugins); err != nil {
		t.Fatalf("writeTraefikStaticConfig() error = %v", err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("files were written outside the directory: %v", entries)
	}

	// The file itself a link out of the directory: refused, and the target
	// is not touched.
	target := filepath.Join(outside, "elsewhere.yml")
	if err := os.WriteFile(target, []byte("kept\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(dir, "linked.yml")
	if err := os.Symlink(target, linked); err != nil {
		t.Fatal(err)
	}
	if err := handler.writeTraefikStaticConfig(linked, plugins); err == nil {
		t.Error("writeTraefikStaticConfig() through a link out of the directory = nil error, want it refused")
	}
	if raw, _ := os.ReadFile(target); string(raw) != "kept\n" {
		t.Errorf("the file outside the directory changed: %q", raw)
	}
}

// TestConcurrentPluginInstallsKeepEveryChange installs several plugins at
// once. Each read, edit and write holds the same lock, so every plugin is in
// the file at the end.
func TestConcurrentPluginInstallsKeepEveryChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "traefik.yml")
	if err := os.WriteFile(path, []byte("entryPoints: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	handler := NewPluginHandler(nil, path, nil)
	const installs = 8
	var wg sync.WaitGroup
	for i := range installs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			body := fmt.Sprintf(`{"moduleName":"github.com/example/plugin%d","version":"v1.0.0"}`, i)
			rec := httptest.NewRecorder()
			handler.InstallPlugin(rec, httptest.NewRequest(http.MethodPost, "/api/plugins/install", strings.NewReader(body)))
			if rec.Code != http.StatusOK {
				t.Errorf("install %d = %d: %s", i, rec.Code, rec.Body.String())
			}
		}()
	}
	wg.Wait()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := range installs {
		if !strings.Contains(string(raw), fmt.Sprintf("github.com/example/plugin%d", i)) {
			t.Errorf("plugin%d is missing from the file:\n%s", i, raw)
		}
	}
}
