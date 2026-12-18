package services

import (
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hhftechnology/middleware-manager/util"
)

// caIdentity is the set of certificates that make up one CA: its issuing
// CA, the root above it and the CA a rollover replaced. A file in a ca
// folder belongs to that CA only if it holds one of these certificates or is
// a list one of them signed, so another installation's files in the same
// folder are never taken for its own.
type caIdentity struct {
	certs []*x509.Certificate
}

// identityOf reads the certificates in each PEM given. Parts that hold no
// certificate are skipped.
func identityOf(pems ...string) *caIdentity {
	id := &caIdentity{}
	for _, p := range pems {
		if p == "" {
			continue
		}
		if certs, err := parseCertsPEM(p); err == nil {
			id.certs = append(id.certs, certs...)
		}
	}
	return id
}

// identityOfState is the identity of the CA held in state.
func identityOfState(s *caState) *caIdentity {
	return identityOf(s.issuerPEM, s.rootPEM, s.prevPEM)
}

// empty reports whether the identity has no certificate, so nothing can be
// shown to belong to it.
func (id *caIdentity) empty() bool {
	return id == nil || len(id.certs) == 0
}

// pem returns the identity's certificates as PEM, the form it is saved in.
func (id *caIdentity) pem() string {
	var b strings.Builder
	for _, cert := range id.certs {
		_ = pem.Encode(&b, &pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})
	}
	return b.String()
}

// has reports whether cert is one of the identity's certificates.
func (id *caIdentity) has(cert *x509.Certificate) bool {
	return slices.ContainsFunc(id.certs, func(c *x509.Certificate) bool { return c.Equal(cert) })
}

// owns reports whether data, the content of a file named name, belongs to
// the CA: a bundle holding one of its certificates, or a CRL one of them
// signed. Anything else, including a file that cannot be read as either, is
// not its own.
func (id *caIdentity) owns(name string, data []byte) bool {
	if id.empty() {
		return false
	}
	rest := data
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			return false
		}
		switch {
		case block.Type == "CERTIFICATE" && name != crlFileName && name != previousCRLFileName:
			if cert, err := x509.ParseCertificate(block.Bytes); err == nil && id.has(cert) {
				return true
			}
		case block.Type == "X509 CRL" && (name == crlFileName || name == previousCRLFileName):
			list, err := x509.ParseRevocationList(block.Bytes)
			if err != nil {
				continue
			}
			for _, cert := range id.certs {
				if list.CheckSignatureFrom(cert) == nil {
					return true
				}
			}
		}
	}
}

// removeOwnedFiles removes from the ca folder of basePath each file named in
// names, or each file isCAFileName accepts when names is nil, that belongs to
// id. A file that is not there, or belongs to another CA, is left alone.
func (cg *CertGenerator) removeOwnedFiles(basePath string, id *caIdentity, names []string) error {
	basePath, err := cg.certsDir(basePath)
	if err != nil {
		return err
	}
	rel, err := util.RootRelative(cg.certsRoot, basePath)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrCertsPathRefused, err)
	}
	root, err := os.OpenRoot(cg.certsRoot)
	if err != nil {
		return fmt.Errorf("failed to open the certificates folder: %w", err)
	}
	defer root.Close()
	dir := filepath.Join(rel, "ca")
	if names == nil {
		entries, err := fs.ReadDir(root.FS(), filepath.ToSlash(dir))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("failed to read the ca folder: %w", err)
		}
		for _, entry := range entries {
			if !entry.IsDir() && isCAFileName(entry.Name()) {
				names = append(names, entry.Name())
			}
		}
	}
	var failed []error
	for _, name := range names {
		path := filepath.Join(dir, name)
		data, err := readRegularCAFile(root, path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			failed = append(failed, fmt.Errorf("failed to read %s: %w", name, err))
			continue
		}
		if data == nil || !id.owns(name, data) {
			continue
		}
		if err := root.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			failed = append(failed, fmt.Errorf("failed to remove %s: %w", name, err))
		}
	}
	return errors.Join(failed...)
}

// readRegularCAFile never reads non-regular files (including pipes or links).
// A directory at an expected file path is a cleanup error. Other special files
// are left alone; the nonblocking open handles a FIFO replacing a regular file.
func readRegularCAFile(root *os.Root, path string) ([]byte, error) {
	info, err := root.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, errors.New("expected a regular file, found a directory")
	}
	if !info.Mode().IsRegular() {
		return nil, nil
	}
	file, err := root.OpenFile(path, os.O_RDONLY|caReadNonblock, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err = file.Stat()
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, errors.New("expected a regular file, found a directory")
	}
	if !info.Mode().IsRegular() {
		return nil, nil
	}
	return io.ReadAll(file)
}

// removeCAFiles removes the CA bundles and the CRLs of id from a
// certificates folder: the content-addressed ca-*.crt bundles, ca/ca.crt and
// both CRL files, each only when it belongs to id.
func (cg *CertGenerator) removeCAFiles(basePath string, id *caIdentity) error {
	return cg.removeOwnedFiles(basePath, id, nil)
}

// caFilesLeft is one certificates folder that may still hold files of a
// deleted CA, with that CA's certificates, so the files can be told apart
// from those of any CA made since.
type caFilesLeft struct {
	Folder string `json:"folder"`
	CA     string `json:"ca"`
}

// parseFilesLeft reads the ca_files_left column. A value that cannot be read
// is logged and taken as empty, since nothing in it can be matched to a CA.
func parseFilesLeft(value string) []caFilesLeft {
	if value == "" {
		return nil
	}
	var entries []caFilesLeft
	if err := json.Unmarshal([]byte(value), &entries); err != nil {
		slog.Warn("the list of folders still holding a deleted CA's files could not be read", "error", err)
		return nil
	}
	return slices.DeleteFunc(entries, func(e caFilesLeft) bool { return e.Folder == "" || e.CA == "" })
}

// encodeFilesLeft writes the ca_files_left column.
func encodeFilesLeft(entries []caFilesLeft) string {
	if len(entries) == 0 {
		return ""
	}
	encoded, err := json.Marshal(entries)
	if err != nil {
		// A list of strings always encodes.
		panic(err)
	}
	return string(encoded)
}

// filesLeftFor lists each folder in folders against id, after the entries
// already kept. A folder already listed for the same CA is not repeated.
func filesLeftFor(kept []caFilesLeft, folders []string, id *caIdentity) []caFilesLeft {
	if id.empty() {
		return kept
	}
	ca := id.pem()
	for _, folder := range folders {
		entry := caFilesLeft{Folder: folder, CA: ca}
		if folder != "" && !slices.Contains(kept, entry) {
			kept = append(kept, entry)
		}
	}
	return kept
}

// folderNames returns the folders of entries, each once.
func folderNames(entries []caFilesLeft) []string {
	var folders []string
	for _, e := range entries {
		if !slices.Contains(folders, e.Folder) {
			folders = append(folders, e.Folder)
		}
	}
	return folders
}

// cleanFilesLeftLocked removes the files each entry names, and saves what is
// still left. A folder whose files could not all be removed stays listed for
// the next try, unless it is outside the certificates root, which no later
// try may touch either. Folders that were already reported, such as one of a
// CA deleted without a record of its certificates, are passed in reported and
// named in the error with the rest. Call it with cg.mu held.
func (cg *CertGenerator) cleanFilesLeftLocked(entries []caFilesLeft, reported []string, expected sql.NullString) error {
	var failures []error
	var kept []caFilesLeft
	left := slices.Clone(reported)
	manual := slices.Clone(reported)
	for _, folder := range reported {
		failures = append(failures, fmt.Errorf("%s: no record of the deleted CA's certificates, so its files there were left", folder))
	}
	for _, entry := range entries {
		err := cg.removeCAFiles(entry.Folder, identityOf(entry.CA))
		if err == nil {
			continue
		}
		slog.Warn("files of a deleted CA could not all be removed; remove them from the ca folder in this certificates folder so nothing still trusts it", "folder", entry.Folder, "error", err)
		failures = append(failures, fmt.Errorf("%s: %w", entry.Folder, err))
		if !slices.Contains(left, entry.Folder) {
			left = append(left, entry.Folder)
		}
		// Only a folder known to be outside the root is dropped: one that
		// could not be resolved, say for a missing permission, may be
		// reachable on the next try.
		if !errors.Is(err, util.ErrOutsideRoot) {
			kept = append(kept, entry)
		} else if !slices.Contains(manual, entry.Folder) {
			manual = append(manual, entry.Folder)
		}
	}
	progressErr := cg.saveCleanupProgress(expected, kept)
	if len(failures) > 0 || progressErr != nil {
		return &CAFilesLeftError{Folders: left, ManualFolders: manual, Err: errors.Join(failures...), ProgressErr: progressErr}
	}
	return nil
}

// saveCleanupProgress replaces only the snapshot cleaned by this process.
func (cg *CertGenerator) saveCleanupProgress(expected sql.NullString, kept []caFilesLeft) error {
	result, err := cg.db.Exec(`UPDATE mtls_config SET ca_files_left = ? WHERE id = 1 AND ca_files_left IS ?`,
		encodeFilesLeft(kept), expected)
	if err != nil {
		return fmt.Errorf("CA cleanup progress could not be saved: %w", err)
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to verify saved CA cleanup progress: %w", err)
	}
	if updated == 0 {
		return errors.New("the pending CA cleanup list changed; retry cleanup")
	}
	return nil
}

// CleanupCAFiles tries again to remove the files of deleted CAs that an
// earlier delete could not remove. It changes no CA, client or revocation,
// and removes only files that belong to the CA they were left by, so a CA
// made since is never touched. It returns a CAFilesLeftError naming the
// folders that still hold such files.
func (cg *CertGenerator) CleanupCAFiles() error {
	cg.mu.Lock()
	defer cg.mu.Unlock()
	var value sql.NullString
	if err := cg.db.QueryRow(`SELECT ca_files_left FROM mtls_config WHERE id = 1`).Scan(&value); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return fmt.Errorf("failed to read the folders still to clean: %w", err)
	}
	return cg.cleanFilesLeftLocked(parseFilesLeft(value.String), nil, value)
}
