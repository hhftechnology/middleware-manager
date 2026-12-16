// Package util holds helpers shared by the API handlers and the services.
package util

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ErrOutsideRoot reports that a path resolved somewhere other than inside the
// root it was checked against.
var ErrOutsideRoot = errors.New("path is outside the permitted directory")

// ContainedPath resolves candidate against root and returns the cleaned
// absolute result, or an error if it lands anywhere else.
//
// This exists because a path that reaches a write can come from a request
// body. Writing to a path a caller chose, with no authentication in front of
// it, means anyone who can reach the port can have this process overwrite any
// file it has permission to write. Confining every such path to a directory
// the operator configured is what turns that into a bounded feature.
//
// A relative candidate is taken as relative to root, which is what a caller
// naming a file in the configured directory means. An absolute candidate is
// allowed only if it is already inside root.
//
// Symlinks are resolved before the check, so a link planted inside root
// cannot be used to reach a target outside it. A path that does not exist yet
// is the normal case for a file about to be created, so its nearest existing
// ancestor is resolved instead and the remaining segments are checked for
// containment; this is why creating a new file inside root succeeds while
// creating one through a symlinked parent that leaves root does not.
func ContainedPath(root, candidate string) (string, error) {
	if root == "" {
		return "", errors.New("no permitted directory configured")
	}
	if strings.TrimSpace(candidate) == "" {
		return "", errors.New("no path given")
	}

	absRoot, err := resolveExisting(root)
	if err != nil {
		return "", fmt.Errorf("permitted directory %q: %w", root, err)
	}

	target := filepath.Clean(candidate)
	if !filepath.IsAbs(target) {
		target = filepath.Join(absRoot, target)
	} else {
		target, err = filepath.Abs(target)
		if err != nil {
			return "", err
		}
	}

	resolved, err := resolveExisting(target)
	if err != nil {
		return "", err
	}
	if !contains(absRoot, resolved) {
		return "", fmt.Errorf("%w: %s", ErrOutsideRoot, target)
	}
	return target, nil
}

// resolveExisting returns path with every symlink in it resolved. When the
// path does not exist, the nearest ancestor that does is resolved and the
// remaining segments are appended, so a file that has not been created yet can
// still be checked.
func resolveExisting(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}

	remainder := ""
	current := filepath.Clean(abs)
	for {
		resolved, err := filepath.EvalSymlinks(current)
		if err == nil {
			if remainder == "" {
				return resolved, nil
			}
			return filepath.Join(resolved, remainder), nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent, leaf := filepath.Split(current)
		if leaf == "" || parent == "" {
			// Reached the filesystem root without finding anything that
			// exists, which cannot happen on a working system; treat the path
			// as unresolvable rather than looping.
			return "", fmt.Errorf("cannot resolve %q", path)
		}
		remainder = filepath.Join(leaf, remainder)
		current = filepath.Clean(parent)
	}
}

// contains reports whether path is root or sits beneath it. Comparing against
// root plus a separator is what stops a sibling directory whose name merely
// starts with root's name from passing.
func contains(root, path string) bool {
	return path == root || strings.HasPrefix(path, root+string(os.PathSeparator))
}

// HasExtension reports whether path ends in one of the given extensions,
// compared without regard to case. Extensions are given with their dot.
//
// Containment alone still allows a caller to overwrite any file inside the
// configured directory, including one that is not a configuration file at all.
// Requiring a known extension is the second half of the guard.
func HasExtension(path string, extensions ...string) bool {
	actual := strings.ToLower(filepath.Ext(path))
	for _, want := range extensions {
		if actual == strings.ToLower(want) {
			return true
		}
	}
	return false
}
