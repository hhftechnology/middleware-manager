package util

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestContainedPath(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "conf")
	if err := os.MkdirAll(filepath.Join(root, "nested"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "traefik.yml"), []byte("x"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	outside := filepath.Join(base, "secret.yml")
	if err := os.WriteFile(outside, []byte("x"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	tests := []struct {
		name      string
		candidate string
		want      string // relative to root; empty means the call must fail
	}{
		{name: "existing file by name", candidate: "traefik.yml", want: "traefik.yml"},
		{name: "existing file by absolute path", candidate: filepath.Join(root, "traefik.yml"), want: "traefik.yml"},
		{name: "file that does not exist yet", candidate: "new.yml", want: "new.yml"},
		{name: "nested file that does not exist yet", candidate: "nested/new.yml", want: "nested/new.yml"},
		{name: "directory that does not exist yet", candidate: "deep/deeper/new.yml", want: "deep/deeper/new.yml"},
		{name: "the root itself", candidate: ".", want: "."},
		{name: "dot segments that stay inside", candidate: "nested/../traefik.yml", want: "traefik.yml"},
		{name: "traversal out of the root", candidate: "../secret.yml", want: ""},
		{name: "deep traversal out of the root", candidate: "nested/../../secret.yml", want: ""},
		{name: "absolute path outside the root", candidate: outside, want: ""},
		{name: "a system path", candidate: "/etc/crontab", want: ""},
		{name: "a sibling whose name starts with the root's", candidate: root + "-other/x.yml", want: ""},
		{name: "empty", candidate: "", want: ""},
		{name: "whitespace", candidate: "   ", want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ContainedPath(root, tt.candidate)
			if tt.want == "" {
				if err == nil {
					t.Fatalf("ContainedPath(%q, %q) = %q, want an error", root, tt.candidate, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ContainedPath(%q, %q) error = %v", root, tt.candidate, err)
			}
			want := filepath.Clean(filepath.Join(root, tt.want))
			if got != want {
				t.Errorf("ContainedPath(%q, %q) = %q, want %q", root, tt.candidate, got, want)
			}
		})
	}
}

// TestContainedPathRejectsSymlinkEscape is the case cleaning alone does not
// cover: the path never leaves the root textually, but the link does.
func TestContainedPathRejectsSymlinkEscape(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "conf")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	outsideDir := filepath.Join(base, "elsewhere")
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	outsideFile := filepath.Join(outsideDir, "secret.yml")
	if err := os.WriteFile(outsideFile, []byte("x"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	if err := os.Symlink(outsideFile, filepath.Join(root, "link.yml")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(outsideDir, filepath.Join(root, "linkdir")); err != nil {
		t.Fatalf("symlink dir: %v", err)
	}

	for _, candidate := range []string{"link.yml", "linkdir/secret.yml", "linkdir/new.yml"} {
		got, err := ContainedPath(root, candidate)
		if err == nil {
			t.Errorf("ContainedPath(%q, %q) = %q, want an error: the link leaves the root", root, candidate, got)
			continue
		}
		if !errors.Is(err, ErrOutsideRoot) {
			t.Errorf("ContainedPath(%q, %q) error = %v, want ErrOutsideRoot", root, candidate, err)
		}
	}
}

func TestContainedPathWithoutRoot(t *testing.T) {
	if _, err := ContainedPath("", "traefik.yml"); err == nil {
		t.Error("ContainedPath() error = nil, want an error when no root is configured")
	}
}

func TestHasExtension(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{path: "traefik.yml", want: true},
		{path: "traefik.YAML", want: true},
		{path: "traefik.toml", want: true},
		{path: "authorized_keys", want: false},
		{path: "crontab", want: false},
		{path: "traefik.yml.bak", want: false},
		{path: "traefik", want: false},
	}
	for _, tt := range tests {
		if got := HasExtension(tt.path, ".yml", ".yaml", ".toml"); got != tt.want {
			t.Errorf("HasExtension(%q) = %v, want %v", tt.path, got, tt.want)
		}
	}
}

// FuzzPathContainment checks ContainedPath from both sides. Whatever it
// accepts must resolve inside the root, and a plain relative name inside the
// root must be accepted. An absolute candidate is built by appending the input
// to the root as a string, which is how a sibling such as root+"-other" is
// reached.
func FuzzPathContainment(f *testing.F) {
	for _, seed := range []struct {
		candidate string
		absolute  bool
	}{
		{"dynamic.yml", false},
		{"sub/dir/file.yml", false},
		{"../outside.yml", false},
		{"a/../../outside.yml", false},
		{"/etc/passwd", false},
		{"/inside.yml", true},
		{"-sibling/file.yml", true},
		{"x/../../escape", true},
		{"/./a/../b", true},
		{"", false},
	} {
		f.Add(seed.candidate, seed.absolute)
	}
	root := filepath.Join(f.TempDir(), "conf")
	if err := os.Mkdir(root, 0o755); err != nil {
		f.Fatal(err)
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, candidate string, absolute bool) {
		if absolute {
			candidate = root + candidate
		}
		got, err := ContainedPath(root, candidate)
		if err == nil {
			resolved, rerr := resolveExisting(got)
			if rerr != nil {
				t.Fatalf("ContainedPath(%q) = %q, which cannot be resolved: %v", candidate, got, rerr)
			}
			rel, rerr := filepath.Rel(resolvedRoot, resolved)
			if rerr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
				t.Fatalf("ContainedPath(%q) = %q, which lies outside %q", candidate, got, resolvedRoot)
			}
			return
		}
		if plainLocalName(candidate) {
			t.Fatalf("ContainedPath(%q) refused a plain name inside the root: %v", candidate, err)
		}
	})
}

// plainLocalName reports whether name is a relative path that stays inside
// the directory it is joined to and that any filesystem will accept.
func plainLocalName(name string) bool {
	if !filepath.IsLocal(name) || strings.TrimSpace(name) == "" || strings.ContainsRune(name, 0) {
		return false
	}
	for _, element := range strings.Split(name, string(filepath.Separator)) {
		if len(element) > 200 {
			return false
		}
	}
	return true
}
