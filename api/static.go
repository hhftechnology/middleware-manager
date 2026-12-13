package api

import (
	"errors"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// errOutsideRoot is returned when a request path resolves to a location that is
// not inside the configured UI root. It is deliberately not part of the
// api/errors catalogue: it never reaches a client, because the only possible
// response to it is the same 404 an absent file gets. Telling a caller that a
// path escaped the root tells them where the root is.
var errOutsideRoot = errors.New("resolved path is outside the UI root")

// staticFileServer serves the built single-page application from root.
//
// This replaces gin-contrib/static, which could not express two things this
// server needs. The first is containment: every candidate path is cleaned,
// joined to the root and then checked to be inside it, and symlinks are
// resolved and checked again, so a link planted in the UI directory cannot
// read a file elsewhere on the filesystem. The second is the split between a
// missing API route and a missing page: an unknown path under /api must be a
// 404 the client can parse, while any other unknown path belongs to the
// client-side router and must serve index.html so a deep link works on reload.
type staticFileServer struct {
	// root is absolute and cleaned, so prefix containment is meaningful.
	root string
	// files is the root opened as an os.Root. Every file is opened through
	// it, so a link swapped in after resolve checked a path still cannot
	// reach outside the root.
	files *os.Root
}

// newStaticFileServer prepares a server for the directory at uiPath. It fails
// when the directory or its index.html is missing, so a misconfigured UI path
// is reported once at startup rather than as a 404 per request.
func newStaticFileServer(uiPath string) (*staticFileServer, error) {
	root, err := filepath.Abs(uiPath)
	if err != nil {
		return nil, err
	}
	// Resolving the root itself means a root reached through a symlink still
	// matches the paths resolved below, which are compared against it.
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	stat, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !stat.IsDir() {
		return nil, errors.New("UI path is not a directory: " + root)
	}
	files, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	s := &staticFileServer{root: root, files: files}
	// The entry document is checked like any other file: one that is a link
	// out of the root is a misconfiguration, not something to serve.
	if _, err := s.resolve("/index.html"); err != nil {
		_ = files.Close()
		return nil, err
	}
	return s, nil
}

// resolve maps a request path to a file inside the root.
//
// The URL path is cleaned first, which removes "." and ".." segments and so
// already prevents the obvious traversal, and the result is then checked
// against the root anyway: the containment check is what the guarantee rests
// on, not the cleaning. A directory resolves to the index.html inside it, if
// there is one, which is how /assets/ behaves for a build that ships one.
func (s *staticFileServer) resolve(urlPath string) (string, error) {
	clean := path.Clean("/" + urlPath)
	candidate := filepath.Join(s.root, filepath.FromSlash(strings.TrimPrefix(clean, "/")))
	if !s.contains(candidate) {
		return "", errOutsideRoot
	}
	stat, err := os.Stat(candidate)
	if err != nil {
		return "", err
	}
	if stat.IsDir() {
		candidate = filepath.Join(candidate, "index.html")
		if _, err := os.Stat(candidate); err != nil {
			return "", err
		}
	}
	// A file inside the root may still be a symlink pointing out of it, so the
	// containment check is repeated on the resolved target.
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", err
	}
	if !s.contains(resolved) {
		return "", errOutsideRoot
	}
	return resolved, nil
}

// contains reports whether p is the root or sits beneath it. Comparing against
// root+separator is what stops a sibling directory whose name merely starts
// with the root's name from passing.
func (s *staticFileServer) contains(p string) bool {
	return p == s.root || strings.HasPrefix(p, s.root+string(os.PathSeparator))
}

// ServeHTTP serves the requested file, or the SPA entry document when the path
// belongs to the client-side router.
func (s *staticFileServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if file, err := s.resolve(r.URL.Path); err == nil {
		s.serveFile(w, r, file)
		return
	}
	// Anything unresolved that is not a real file is a client-side route. The
	// entry document goes through the same resolver, so it is held to the
	// same containment as a file asked for by name.
	index, err := s.resolve("/index.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	s.serveFile(w, r, index)
}

// serveFile writes an already-resolved file.
//
// The file is opened and handed to http.ServeContent rather than passed to
// http.ServeFile, because ServeFile re-derives its own view of the request:
// it rejects any URL path containing "..", which would turn a request such as
// /assets/../index.html into a 400 even though it resolves to a file inside
// the root, and it redirects paths ending in /index.html. Containment is
// settled by resolve, so the only job left here is to write bytes, with the
// content type, modification time and range handling ServeContent provides.
func (s *staticFileServer) serveFile(w http.ResponseWriter, r *http.Request, name string) {
	rel, err := filepath.Rel(s.root, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	f, err := s.files.Open(rel)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil || stat.IsDir() {
		http.NotFound(w, r)
		return
	}
	http.ServeContent(w, r, filepath.Base(name), stat.ModTime(), f)
}
