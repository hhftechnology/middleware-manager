package util

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// RootRelative returns target, a path ContainedPath accepted under root, as a
// path relative to root, for use with an os.Root opened there. Every write
// that follows goes through that os.Root, so a link planted under root after
// ContainedPath checked it still cannot carry the write outside.
func RootRelative(root, target string) (string, error) {
	bases := make([]string, 0, 2)
	if abs, err := filepath.Abs(root); err == nil {
		bases = append(bases, abs)
	}
	if resolved, err := resolveExisting(root); err == nil {
		bases = append(bases, resolved)
	}
	for _, base := range bases {
		rel, err := filepath.Rel(base, target)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && !filepath.IsAbs(rel) {
			return rel, nil
		}
	}
	return "", fmt.Errorf("%w: %s", ErrOutsideRoot, target)
}

// CreateUnique creates a new file in dir inside r, named after pattern with
// its "%s" replaced by a random value. The file must not exist, so nothing
// already at that name, a link included, is opened or followed.
func CreateUnique(r *os.Root, dir, pattern string, perm os.FileMode) (*os.File, string, error) {
	for range 10 {
		var random [8]byte
		if _, err := rand.Read(random[:]); err != nil {
			return nil, "", err
		}
		name := filepath.Join(dir, fmt.Sprintf(pattern, hex.EncodeToString(random[:])))
		f, err := r.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return nil, "", err
		}
		return f, name, nil
	}
	return nil, "", fmt.Errorf("could not find a free name for %s", filepath.Join(dir, pattern))
}

// WriteNew writes data to a new, uniquely named file made by CreateUnique,
// synced before it is closed, and returns its name. On failure the file is
// removed.
func WriteNew(r *os.Root, dir, pattern string, data []byte, perm os.FileMode) (string, error) {
	f, name, err := CreateUnique(r, dir, pattern, perm)
	if err != nil {
		return "", err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = r.Remove(name)
		return "", err
	}
	return name, nil
}

// WriteFileAtomic replaces name inside r with data: written to a new file
// beside it first, then renamed over it, so a reader sees the old file or
// the new one and never half of either.
func WriteFileAtomic(r *os.Root, name string, data []byte, perm os.FileMode) error {
	tmp, err := WriteNew(r, filepath.Dir(name), filepath.Base(name)+".tmp.%s", data, perm)
	if err != nil {
		return err
	}
	if err := r.Rename(tmp, name); err != nil {
		_ = r.Remove(tmp)
		return err
	}
	return nil
}
