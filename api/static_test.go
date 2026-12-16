package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// newTestUI builds a UI directory that looks like a Vite build output and
// returns its path together with the path of a secret file outside it, which
// the containment checks must never expose.
func newTestUI(t *testing.T) (uiRoot, secret string) {
	t.Helper()
	base := t.TempDir()
	uiRoot = filepath.Join(base, "dist")
	if err := os.MkdirAll(filepath.Join(uiRoot, "assets"), 0o755); err != nil {
		t.Fatalf("mkdir assets: %v", err)
	}
	writeFile(t, filepath.Join(uiRoot, "index.html"), "<!doctype html>spa")
	writeFile(t, filepath.Join(uiRoot, "assets", "app.js"), "console.log(1)")
	writeFile(t, filepath.Join(uiRoot, "assets", "index.html"), "assets index")
	secret = filepath.Join(base, "secret.txt")
	writeFile(t, secret, "do-not-serve")
	return uiRoot, secret
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestNewStaticFileServer(t *testing.T) {
	uiRoot, _ := newTestUI(t)

	t.Run("accepts a build directory", func(t *testing.T) {
		s, err := newStaticFileServer(uiRoot)
		if err != nil {
			t.Fatalf("newStaticFileServer() error = %v", err)
		}
		if !filepath.IsAbs(s.root) {
			t.Errorf("root = %q, want an absolute path", s.root)
		}
	})

	t.Run("rejects a missing directory", func(t *testing.T) {
		if _, err := newStaticFileServer(filepath.Join(uiRoot, "nope")); err == nil {
			t.Error("newStaticFileServer() error = nil, want an error for a missing directory")
		}
	})

	t.Run("rejects a file", func(t *testing.T) {
		if _, err := newStaticFileServer(filepath.Join(uiRoot, "index.html")); err == nil {
			t.Error("newStaticFileServer() error = nil, want an error for a plain file")
		}
	})

	t.Run("rejects a directory with no index.html", func(t *testing.T) {
		empty := t.TempDir()
		if _, err := newStaticFileServer(empty); err == nil {
			t.Error("newStaticFileServer() error = nil, want an error for a directory with no index.html")
		}
	})
}

func TestStaticFileServerResolve(t *testing.T) {
	uiRoot, secret := newTestUI(t)
	s, err := newStaticFileServer(uiRoot)
	if err != nil {
		t.Fatalf("newStaticFileServer() error = %v", err)
	}

	tests := []struct {
		name    string
		urlPath string
		want    string // relative to the UI root; empty means resolve must fail
	}{
		{name: "root", urlPath: "/", want: "index.html"},
		{name: "index", urlPath: "/index.html", want: "index.html"},
		{name: "nested file", urlPath: "/assets/app.js", want: "assets/app.js"},
		{name: "directory with an index", urlPath: "/assets/", want: "assets/index.html"},
		{name: "redundant separators", urlPath: "//assets///app.js", want: "assets/app.js"},
		{name: "dot segment", urlPath: "/./assets/app.js", want: "assets/app.js"},
		{name: "traversal climbs back in", urlPath: "/assets/../index.html", want: "index.html"},
		{name: "traversal out of the root", urlPath: "/../secret.txt", want: ""},
		{name: "deep traversal out of the root", urlPath: "/assets/../../secret.txt", want: ""},
		{name: "absolute system path", urlPath: "/etc/passwd", want: ""},
		{name: "client-side route", urlPath: "/resources/42", want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := s.resolve(tt.urlPath)
			if tt.want == "" {
				if err == nil {
					t.Fatalf("resolve(%q) = %q, want an error", tt.urlPath, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("resolve(%q) error = %v", tt.urlPath, err)
			}
			want := filepath.Join(s.root, filepath.FromSlash(tt.want))
			if got != want {
				t.Errorf("resolve(%q) = %q, want %q", tt.urlPath, got, want)
			}
		})
	}

	// The secret exists, so a traversal attempt failing because the file is
	// absent is still the right outcome: cleaning clamps the path at the root,
	// so the lookup never reaches the secret at all. What must never happen is
	// resolve returning its path.
	for _, attempt := range []string{"/../secret.txt", "/assets/../../secret.txt", "/%2e%2e/secret.txt"} {
		got, err := s.resolve(attempt)
		if err == nil {
			t.Errorf("resolve(%q) = %q, want an error", attempt, got)
		}
		if got == secret {
			t.Errorf("resolve(%q) returned the file outside the root at %s", attempt, secret)
		}
	}
}

func TestStaticFileServerResolveSymlink(t *testing.T) {
	uiRoot, secret := newTestUI(t)
	escape := filepath.Join(uiRoot, "escape.txt")
	if err := os.Symlink(secret, escape); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	inside := filepath.Join(uiRoot, "alias.js")
	if err := os.Symlink(filepath.Join(uiRoot, "assets", "app.js"), inside); err != nil {
		t.Fatalf("symlink inside the root: %v", err)
	}

	s, err := newStaticFileServer(uiRoot)
	if err != nil {
		t.Fatalf("newStaticFileServer() error = %v", err)
	}

	if _, err := s.resolve("/escape.txt"); !errors.Is(err, errOutsideRoot) {
		t.Errorf("resolve(%q) error = %v, want errOutsideRoot: a symlink must not read outside the root", "/escape.txt", err)
	}

	got, err := s.resolve("/alias.js")
	if err != nil {
		t.Fatalf("resolve(%q) error = %v, want a symlink inside the root to be served", "/alias.js", err)
	}
	if want := filepath.Join(s.root, "assets", "app.js"); got != want {
		t.Errorf("resolve(%q) = %q, want %q", "/alias.js", got, want)
	}
}

func TestStaticFileServerServeHTTP(t *testing.T) {
	uiRoot, _ := newTestUI(t)
	s, err := newStaticFileServer(uiRoot)
	if err != nil {
		t.Fatalf("newStaticFileServer() error = %v", err)
	}

	tests := []struct {
		name       string
		method     string
		path       string
		wantStatus int
		wantBody   string
	}{
		{name: "asset", method: http.MethodGet, path: "/assets/app.js", wantStatus: http.StatusOK, wantBody: "console.log(1)"},
		{name: "root serves the SPA", method: http.MethodGet, path: "/", wantStatus: http.StatusOK, wantBody: "<!doctype html>spa"},
		{name: "client-side route serves the SPA", method: http.MethodGet, path: "/resources/42", wantStatus: http.StatusOK, wantBody: "<!doctype html>spa"},
		{name: "traversal serves the SPA", method: http.MethodGet, path: "/../secret.txt", wantStatus: http.StatusOK, wantBody: "<!doctype html>spa"},
		{name: "head", method: http.MethodHead, path: "/assets/app.js", wantStatus: http.StatusOK, wantBody: ""},
		{name: "post is rejected", method: http.MethodPost, path: "/assets/app.js", wantStatus: http.StatusMethodNotAllowed},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, httptest.NewRequest(tt.method, tt.path, nil))
			if rec.Code != tt.wantStatus {
				t.Fatalf("%s %s status = %d, want %d", tt.method, tt.path, rec.Code, tt.wantStatus)
			}
			if tt.wantStatus == http.StatusOK && rec.Body.String() != tt.wantBody {
				t.Errorf("%s %s body = %q, want %q", tt.method, tt.path, rec.Body.String(), tt.wantBody)
			}
			if tt.wantStatus == http.StatusMethodNotAllowed && rec.Header().Get("Allow") == "" {
				t.Error("405 response carries no Allow header")
			}
		})
	}
}

func TestIsAPIPath(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{path: "/api", want: true},
		{path: "/api/", want: true},
		{path: "/api/resources", want: true},
		{path: "/api/v1/traefik-config", want: true},
		{path: "/", want: false},
		{path: "/apifoo", want: false},
		{path: "/resources/api", want: false},
		{path: "", want: false},
	}
	for _, tt := range tests {
		if got := isAPIPath(tt.path); got != tt.want {
			t.Errorf("isAPIPath(%q) = %v, want %v", tt.path, got, tt.want)
		}
	}
}

// TestStaticFileServerFallbackStaysInTheRoot covers the entry document turned
// into a link out of the root: refused at start, and if it changes after the
// start, a client-side route gets a 404 rather than the file the link names.
func TestStaticFileServerFallbackStaysInTheRoot(t *testing.T) {
	uiRoot, secret := newTestUI(t)
	index := filepath.Join(uiRoot, "index.html")

	s, err := newStaticFileServer(uiRoot)
	if err != nil {
		t.Fatalf("newStaticFileServer() error = %v", err)
	}
	t.Cleanup(func() { _ = s.files.Close() })

	if err := os.Remove(index); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, index); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/resources/abc", nil))
	if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "do-not-serve") {
		t.Errorf("a client-side route with the entry document linked out = %d %q, want 404", rec.Code, rec.Body.String())
	}

	if _, err := newStaticFileServer(uiRoot); err == nil {
		t.Error("newStaticFileServer() accepted an entry document that links out of the root")
	}
}

// TestStaticFileServerServeFileOpensInsideTheRoot covers a path that resolve
// approved and that is then swapped for a link out: the open itself refuses.
func TestStaticFileServerServeFileOpensInsideTheRoot(t *testing.T) {
	uiRoot, secret := newTestUI(t)
	s, err := newStaticFileServer(uiRoot)
	if err != nil {
		t.Fatalf("newStaticFileServer() error = %v", err)
	}
	t.Cleanup(func() { _ = s.files.Close() })
	app := filepath.Join(s.root, "assets", "app.js")
	if err := os.Remove(app); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, app); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	s.serveFile(rec, httptest.NewRequest(http.MethodGet, "/assets/app.js", nil), app)
	if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "do-not-serve") {
		t.Errorf("serveFile through a swapped link = %d %q, want 404", rec.Code, rec.Body.String())
	}
}
