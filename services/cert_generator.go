package services

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/hhftechnology/middleware-manager/models"
	"github.com/hhftechnology/middleware-manager/util"
)

// ErrCertsPathRefused reports that a certificates path resolves outside the
// directory the operator permitted for certificates.
var ErrCertsPathRefused = errors.New("the certificates path is outside the permitted directory")

// CertGenerator handles certificate generation and management
type CertGenerator struct {
	db *sql.DB
	// certsRoot is the only directory certificate files may be written under.
	// The certificates path arrives in an unauthenticated request body, so
	// without a root any caller could have this process create directories
	// and write files anywhere it has permission to. Empty refuses every
	// write.
	certsRoot string
	// passphrase seals the CA private keys; see cert_keys.go. Empty keeps
	// them as plain PEM.
	passphrase []byte
	// passphraseRequired is set when a passphrase was configured but could
	// not be read; new CA keys are then refused rather than stored plain.
	passphraseRequired bool
	// mu orders the changes to the CA and the CRL files, so a revocation and
	// a rollover never write over each other's files.
	mu sync.Mutex
	// task runs the maintenance loop; see StartMaintenance.
	task *backgroundTask
	// crlPEM is the CRL last signed, served at /api/mtls/crl. Guarded by mu.
	crlPEM []byte
	// crlUntil is when crlPEM expires, and crlStale says a signing failed
	// after it, so it may miss a revocation. Neither is served. Guarded by mu.
	crlUntil time.Time
	crlStale bool
	// protection remembers the answer keyProtection last worked out for a
	// sealed key. Opening one runs the key derivation, which is slow on
	// purpose, and GET /api/mtls/config asks on every read.
	protection protectionCache
}

// protectionCache holds one keyProtection answer for one stored value.
type protectionCache struct {
	mu     sync.Mutex
	stored string
	answer string
}

// NewCertGenerator creates a new certificate generator
func NewCertGenerator(db *sql.DB) *CertGenerator {
	return &CertGenerator{db: db, task: newBackgroundTask()}
}

// SetCertsRoot sets the directory certificate files must stay inside.
func (cg *CertGenerator) SetCertsRoot(root string) {
	cg.certsRoot = root
}

// certsDir resolves basePath inside the permitted root, so that every path
// stored or written is one the guard has already accepted.
func (cg *CertGenerator) certsDir(basePath string) (string, error) {
	dir, err := util.ContainedPath(cg.certsRoot, basePath)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrCertsPathRefused, err)
	}
	return dir, nil
}

// readSnapshot runs fn inside one read-only transaction, so that everything
// fn reads comes from the same moment and a rollover saved meanwhile cannot
// mix an old row with a new authority.
// what names the read in the error when it cannot start.
func (cg *CertGenerator) readSnapshot(what string, fn func(tx *sql.Tx) error) error {
	tx, err := cg.db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	defer tx.Rollback()
	return fn(tx)
}

// GetConfig retrieves the current mTLS configuration
func (cg *CertGenerator) GetConfig() (*models.MTLSConfig, error) {
	var config *models.MTLSConfig
	err := cg.readSnapshot("failed to get mTLS config", func(tx *sql.Tx) error {
		var err error
		config, err = cg.readConfig(tx)
		return err
	})
	if err != nil {
		return nil, err
	}
	return config, nil
}

// readConfig reads the configuration, the authority and the revoked count
// from one snapshot.
func (cg *CertGenerator) readConfig(tx *sql.Tx) (*models.MTLSConfig, error) {
	var config models.MTLSConfig
	var caExpiry sql.NullTime
	var enabled int
	var filesLeft sql.NullString

	err := tx.QueryRow(`
		SELECT id, enabled, ca_cert, ca_cert_path, ca_subject, ca_expiry, certs_base_path, ca_files_left, created_at, updated_at
		FROM mtls_config WHERE id = 1
	`).Scan(&config.ID, &enabled, &config.CACert, &config.CACertPath, &config.CASubject, &caExpiry, &config.CertsBasePath, &filesLeft, &config.CreatedAt, &config.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("failed to get mTLS config: %w", err)
	}
	config.CAFilesLeft = folderNames(parseFilesLeft(filesLeft.String))

	config.Enabled = enabled == 1
	config.HasCA = config.CACert != ""
	if caExpiry.Valid {
		config.CAExpiry = &caExpiry.Time
	}
	if !config.HasCA {
		return &config, nil
	}

	state, err := loadCAState(tx)
	if err != nil {
		return nil, err
	}
	config.Layout = "single"
	if state.rootPEM != "" {
		config.Layout = "intermediate"
	}
	if issuer, err := parseCertPEM(state.issuerPEM); err == nil {
		notAfter := issuer.NotAfter
		config.IssuerExpiry = &notAfter
	}
	config.KeyProtection = cg.keyProtection(state.issuerKey)
	// The replaced CA is shown until the change that stops trusting it is
	// saved, even past its deadline, because Traefik still trusts it.
	if state.retirementPending() {
		if prev, err := state.previousIssuer(); err == nil {
			config.PreviousCASubject = prev.Subject.String()
			config.PreviousCAFingerprint = certFingerprint(prev)
		}
		if state.prevUntil.Valid {
			until := state.prevUntil.Time
			config.PreviousCAUntil = &until
		}
	}
	// The count is shown, not acted on, so a failure to read it does not
	// make a change that was saved, such as a rollover, look as if it failed.
	if revoked, err := activeRevoked(tx, time.Now()); err != nil {
		slog.Warn("the revoked certificates could not be counted", "error", err)
		config.RevokedCount = 0
	} else {
		config.RevokedCount = len(revoked)
	}

	return &config, nil
}

// EnableMTLS enables mTLS globally
func (cg *CertGenerator) EnableMTLS() error {
	cg.mu.Lock()
	defer cg.mu.Unlock()

	// Check if CA exists
	config, err := cg.GetConfig()
	if err != nil {
		return err
	}
	if !config.HasCA {
		return fmt.Errorf("cannot enable mTLS: CA not configured")
	}

	result, err := cg.db.Exec(`UPDATE mtls_config SET enabled = 1, updated_at = ? WHERE id = 1 AND ca_cert = ?`, time.Now(), config.CACert)
	if err != nil {
		return fmt.Errorf("failed to enable mTLS: %w", err)
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return errors.New("failed to enable mTLS: the certificate authority changed")
	}

	// Ensure CA cert is written to filesystem. A CA saved by an earlier
	// release points at ca/ca.crt; it is moved to the file named after its
	// content, matched on the CA so one replaced meanwhile keeps its own path.
	if err := cg.publishTrustLocked(); err != nil {
		// A database failure leaves the saved path wrong, so it is reported;
		// a file that could not be written is tried again on the next save.
		if errors.Is(err, errTrustNotSaved) {
			return err
		}
		slog.Warn("the mTLS CA certificate could not be written for Traefik; it is kept in the database, so check that the certificates folder is writable and save the mTLS settings again", "error", err)
		return nil
	}
	if err := cg.refreshCRLLocked(); err != nil {
		slog.Warn("the mTLS certificate revocation list could not be written", "error", err)
	}
	return nil
}

// DisableMTLS disables mTLS globally
func (cg *CertGenerator) DisableMTLS() error {
	_, err := cg.db.Exec(`UPDATE mtls_config SET enabled = 0, updated_at = ? WHERE id = 1`, time.Now())
	if err != nil {
		return fmt.Errorf("failed to disable mTLS: %w", err)
	}
	return nil
}

// ErrCAInUse prevents deletion or replacement of a protected resource's trust anchor.
var ErrCAInUse = errors.New("resources still have mutual TLS enabled")

// Check in the transaction that would discard the CA and its revocations.
// A disabled router can return with its policy intact, even after a global pause.
func requireUnusedCA(tx *sql.Tx) error {
	var inUse bool
	if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM resources WHERE mtls_enabled != 0)`).Scan(&inUse); err != nil {
		return fmt.Errorf("failed to check resources using mutual TLS: %w", err)
	}
	if inUse {
		return ErrCAInUse
	}
	return nil
}

// DeleteCA removes the CA and all client certificates, and the CA and CRL
// files it wrote for Traefik. A trust file left on disk would let anything
// that still names it, such as a hand-written Traefik file or a second
// install on the same volume, keep accepting the deleted CA's certificates.
func (cg *CertGenerator) DeleteCA() error {
	cg.mu.Lock()
	defer cg.mu.Unlock()

	tx, err := cg.db.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()
	if err := requireUnusedCA(tx); err != nil {
		return err
	}

	var basePath, retired, caCert, rootCert, prevCert, retiredCAs, filesLeft sql.NullString
	if err := tx.QueryRow(`SELECT certs_base_path, retired_certs_paths, ca_cert, ca_root_cert, previous_ca_cert, retired_ca_certs, ca_files_left FROM mtls_config WHERE id = 1`).Scan(&basePath, &retired, &caCert, &rootCert, &prevCert, &retiredCAs, &filesLeft); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("failed to read the certificates folder: %w", err)
	}
	// Every folder that may still hold this CA's files: the one in use and
	// those it was moved out of. Each is recorded with the CA's certificates
	// until its files are gone, after any a delete before this one could not
	// clean, so a later try removes this CA's files and no one else's. The
	// folder in use holds CA files only while there is a CA.
	id := identityOf(caCert.String, rootCert.String, prevCert.String, retiredCAs.String)
	inUse := ""
	if caCert.String != "" {
		inUse = basePath.String
	}
	folders := withRetiredPath(parseRetiredPaths(retired.String), inUse, "")
	// Folders remembered with no CA to match their files against are named
	// for removal by hand and forgotten, since nothing in them can be shown
	// to be this service's.
	var unmatched []string
	if id.empty() {
		unmatched = folders
	}
	pending := filesLeftFor(parseFilesLeft(filesLeft.String), folders, id)

	// Delete all clients
	_, err = tx.Exec(`DELETE FROM mtls_clients`)
	if err != nil {
		return fmt.Errorf("failed to delete clients: %w", err)
	}
	// Their revocations go with them: nothing trusts the CA that signed them.
	if _, err := tx.Exec(`DELETE FROM mtls_revoked`); err != nil {
		return fmt.Errorf("failed to delete the revoked certificates: %w", err)
	}

	// Reset CA config
	_, err = tx.Exec(`
		UPDATE mtls_config SET
			enabled = 0,
			ca_cert = '',
			ca_key = '',
			ca_root_cert = '',
			ca_root_key = '',
			previous_ca_cert = '',
			previous_ca_key = '',
			previous_ca_until = NULL,
			ca_cert_path = '',
			ca_subject = '',
			ca_expiry = NULL,
			retired_certs_paths = '',
			retired_ca_certs = '',
			ca_files_left = ?,
			updated_at = ?
		WHERE id = 1
	`, encodeFilesLeft(pending), time.Now())
	if err != nil {
		return fmt.Errorf("failed to reset CA config: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}
	cg.crlPEM = nil

	// The database is what counts: a file that cannot be removed does not
	// undo the delete, but it is reported to the caller and its folder stays
	// recorded, for CleanupCAFiles to try again without touching any CA.
	return cg.cleanFilesLeftLocked(pending, unmatched, sql.NullString{String: encodeFilesLeft(pending), Valid: true})
}

// CAFilesLeftError is what DeleteCA returns when the CA was deleted but some
// of its files could not be removed. Folders lists the certificates folders
// whose ca folder may still hold them.
type CAFilesLeftError struct {
	Folders       []string
	ManualFolders []string
	Err           error
	ProgressErr   error
}

func (e *CAFilesLeftError) Error() string {
	return "CA file cleanup is incomplete: " + e.Unwrap().Error()
}

func (e *CAFilesLeftError) Unwrap() error { return errors.Join(e.Err, e.ProgressErr) }

// parseRetiredPaths reads the retired_certs_paths column: a JSON array, so a
// folder name keeps every character it was saved with, spaces and line
// breaks included. An earlier build of this release kept one folder a line,
// which is still read.
func parseRetiredPaths(value string) []string {
	if value == "" {
		return nil
	}
	var paths []string
	if err := json.Unmarshal([]byte(value), &paths); err != nil {
		paths = strings.Split(value, "\n")
	}
	return slices.DeleteFunc(paths, func(path string) bool { return path == "" })
}

// encodeRetiredPaths writes the retired_certs_paths column.
func encodeRetiredPaths(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	encoded, err := json.Marshal(paths)
	if err != nil {
		// A list of strings always encodes.
		panic(err)
	}
	return string(encoded)
}

// withRetiredPath adds old to the remembered folders and drops current, the
// folder now in use, so a move back to an earlier folder does not mark it
// for removal. Nothing else is dropped: every folder listed may still hold
// trust files, and forgetting one would leave them after the CA is deleted.
func withRetiredPath(paths []string, old, current string) []string {
	var kept []string
	for _, path := range paths {
		if path != "" && path != old && path != current && !slices.Contains(kept, path) {
			kept = append(kept, path)
		}
	}
	if old != "" && old != current {
		kept = append(kept, old)
	}
	return kept
}

// isCAFileName reports whether name is a file this service writes in the ca
// folder: a CA bundle or a CRL.
func isCAFileName(name string) bool {
	switch name {
	case "ca.crt", crlFileName, previousCRLFileName:
		return true
	}
	return generatedBundleName.MatchString(name)
}

// generatedBundleName matches the content-addressed bundle names
// caBundleName gives: ca- and sixteen hex digits. A file an operator put in
// the folder, such as ca-backup.crt, is not one and is left alone.
var generatedBundleName = regexp.MustCompile(`^ca-[0-9a-f]{16}\.crt$`)

// GetClients retrieves all client certificates
func (cg *CertGenerator) GetClients() ([]models.MTLSClient, error) {
	var clients []models.MTLSClient
	err := cg.readSnapshot("failed to query clients", func(tx *sql.Tx) error {
		var err error
		clients, err = readClients(tx)
		return err
	})
	if err != nil {
		return nil, err
	}
	return clients, nil
}

// readClients reads every client and sorts each one against the authority
// of the same snapshot.
func readClients(tx *sql.Tx) ([]models.MTLSClient, error) {
	state, err := loadCAState(tx)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	rows, err := tx.Query(`
		SELECT id, name, cert, p12_password_hint, subject, serial, expiry, revoked, revoked_at, created_at, p12 IS NULL
		FROM mtls_clients
		ORDER BY created_at DESC
	`)
	if err != nil {
		return nil, fmt.Errorf("failed to query clients: %w", err)
	}
	defer rows.Close()

	var clients []models.MTLSClient
	for rows.Next() {
		var client models.MTLSClient
		var expiry, revokedAt sql.NullTime
		var revoked int

		err := rows.Scan(&client.ID, &client.Name, &client.Cert, &client.P12PasswordHint, &client.Subject, &client.Serial, &expiry, &revoked, &revokedAt, &client.CreatedAt, &client.Downloaded)
		if err != nil {
			return nil, fmt.Errorf("failed to scan client row: %w", err)
		}
		client.CAStatus = state.clientCAStatus(client.Cert, now)

		client.Revoked = revoked == 1
		if expiry.Valid {
			client.Expiry = &expiry.Time
		}
		if revokedAt.Valid {
			client.RevokedAt = &revokedAt.Time
		}

		clients = append(clients, client)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read client rows: %w", err)
	}

	return clients, nil
}

// GetClient retrieves a specific client certificate
func (cg *CertGenerator) GetClient(id string) (*models.MTLSClient, error) {
	var client models.MTLSClient
	var expiry, revokedAt sql.NullTime
	var revoked int

	err := cg.readSnapshot("failed to get client", func(tx *sql.Tx) error {
		err := tx.QueryRow(`
			SELECT id, name, cert, p12_password_hint, subject, serial, expiry, revoked, revoked_at, created_at, p12 IS NULL
			FROM mtls_clients WHERE id = ?
		`, id).Scan(&client.ID, &client.Name, &client.Cert, &client.P12PasswordHint, &client.Subject, &client.Serial, &expiry, &revoked, &revokedAt, &client.CreatedAt, &client.Downloaded)
		if err != nil {
			return fmt.Errorf("failed to get client: %w", err)
		}
		if state, err := loadCAState(tx); err == nil {
			client.CAStatus = state.clientCAStatus(client.Cert, time.Now())
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	client.Revoked = revoked == 1
	if expiry.Valid {
		client.Expiry = &expiry.Time
	}
	if revokedAt.Valid {
		client.RevokedAt = &revokedAt.Time
	}

	return &client, nil
}

// TakeClientP12 hands out a client's PKCS#12 bundle once. The bundle holds
// the client's private key, and nothing here asks who is downloading it, so
// the bundle and the stored key are removed in the same transaction that
// reads them: a second request, or one racing the first, gets
// ErrClientDownloaded and a new client certificate has to be issued.
func (cg *CertGenerator) TakeClientP12(id string) ([]byte, string, error) {
	tx, err := cg.db.Begin()
	if err != nil {
		return nil, "", fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var p12Data []byte
	var name string
	var revoked int
	err = tx.QueryRow(`SELECT p12, name, revoked FROM mtls_clients WHERE id = ?`, id).Scan(&p12Data, &name, &revoked)
	if err != nil {
		return nil, "", fmt.Errorf("failed to get client P12: %w", err)
	}
	if revoked == 1 {
		return nil, name, ErrClientRevoked
	}
	if len(p12Data) == 0 {
		return nil, name, ErrClientDownloaded
	}

	result, err := tx.Exec(`UPDATE mtls_clients SET p12 = NULL, key = '' WHERE id = ? AND p12 IS NOT NULL`, id)
	if err != nil {
		return nil, name, fmt.Errorf("failed to remove the client bundle: %w", err)
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return nil, name, ErrClientDownloaded
	}
	if err := tx.Commit(); err != nil {
		return nil, name, fmt.Errorf("failed to commit transaction: %w", err)
	}
	return p12Data, name, nil
}

// ErrClientDownloaded is returned for a bundle that was already downloaded.
var ErrClientDownloaded = errors.New("the client bundle was already downloaded")

// ErrClientRevoked is returned for the download of a revoked certificate.
var ErrClientRevoked = errors.New("the client certificate is revoked")

// ErrClientNotFound is returned for a client id that does not exist.
var ErrClientNotFound = errors.New("client not found")

// RevokeClient revokes a client certificate. Its serial number is added to
// the revoked list, which the mtlswhitelist middleware is given, so Traefik
// refuses the certificate from the next configuration it loads, and to the
// CRL, which is signed again.
func (cg *CertGenerator) RevokeClient(id string) error {
	return cg.retireClient(id, false)
}

// DeleteClient removes a client certificate. A certificate that has not
// expired and was not revoked is revoked first: deleting it from the list
// must not leave a working certificate that nobody can see any more.
func (cg *CertGenerator) DeleteClient(id string) error {
	return cg.retireClient(id, true)
}

func (cg *CertGenerator) retireClient(id string, remove bool) error {
	// The lock is held from before the change until the CRL is signed
	// again, so a CRL request in between cannot be answered with the list
	// signed before this revocation.
	cg.mu.Lock()
	defer cg.mu.Unlock()

	tx, err := cg.db.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var name, certPEM, serial string
	err = tx.QueryRow(`SELECT name, cert, serial FROM mtls_clients WHERE id = ?`, id).Scan(&name, &certPEM, &serial)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: %s", ErrClientNotFound, id)
	}
	if err != nil {
		return fmt.Errorf("failed to read client: %w", err)
	}

	now := time.Now()
	if err := recordRevoked(tx, name, certPEM, serial, now); err != nil {
		// A record that holds no readable certificate can still be
		// removed: there is nothing Traefik could be told to refuse.
		if !remove || !errors.Is(err, errSerialUnknown) {
			return err
		}
	}
	if remove {
		_, err = tx.Exec(`DELETE FROM mtls_clients WHERE id = ?`, id)
	} else {
		// The bundle goes with it: a revoked certificate is never handed out.
		_, err = tx.Exec(`UPDATE mtls_clients SET revoked = 1, revoked_at = COALESCE(revoked_at, ?), p12 = NULL, key = '' WHERE id = ?`, now, id)
	}
	if err != nil {
		return fmt.Errorf("failed to revoke client: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}

	// The revocation is in force without the CRL; a CRL that cannot be
	// signed, because the key is locked, is only logged, and the CRL signed
	// before is then marked stale, so it is not served.
	if err := cg.refreshCRLLocked(); err != nil {
		slog.Warn("the mTLS certificate revocation list could not be signed", "error", err)
	}
	return nil
}

// caFileName names the CA file after its content. Traefik skips a provider
// configuration equal to the one it has, so a new CA written over the same
// path would not be loaded by a running Traefik: it would keep trusting the
// old CA until restarted. A name that changes with the certificate makes the
// configuration change with it.
func caFileName(caCertPEM []byte) string {
	sum := sha256.Sum256(caCertPEM)
	return "ca-" + hex.EncodeToString(sum[:8]) + ".crt"
}

// writeCA writes the CA bundle under its content-addressed name and as
// ca/ca.crt, the name earlier releases pointed Traefik at, and returns the
// content-addressed path.
func (cg *CertGenerator) writeCA(basePath string, caCertPEM []byte) (string, error) {
	certPath, err := cg.stageCA(basePath, caCertPEM)
	if err != nil {
		return "", err
	}
	return certPath, cg.writeCAAlias(basePath, caCertPEM)
}

// stageCA writes the CA bundle under its content-addressed name only. A path
// saved before stays as it was, so a change that is then not saved leaves
// Traefik trusting what it trusted.
func (cg *CertGenerator) stageCA(basePath string, caCertPEM []byte) (string, error) {
	name := caFileName(caCertPEM)
	dir, err := cg.writeCAFile(basePath, name, caCertPEM)
	if err != nil {
		return "", err
	}
	certPath := filepath.Join(dir, "ca", name)
	slog.Info("mTLS CA certificate written", "file", certPath)
	return certPath, nil
}

// writeCAAlias writes the CA bundle as ca/ca.crt. Call it once the change
// is saved: an installation that still points Traefik at ca/ca.crt trusts
// what this file holds.
func (cg *CertGenerator) writeCAAlias(basePath string, caCertPEM []byte) error {
	_, err := cg.writeCAFile(basePath, "ca.crt", caCertPEM)
	return err
}

// writeCAFile writes one file in the ca folder under basePath and returns
// the resolved basePath. A stored path is checked again here, because one
// saved before the guard existed, or under a different root, must not be
// written to either. Every directory and file is then made through an os.Root
// opened at the certificates root, so a link under it, even one planted after
// the check, cannot carry the write outside.
func (cg *CertGenerator) writeCAFile(basePath, name string, caCertPEM []byte) (string, error) {
	basePath, err := cg.certsDir(basePath)
	if err != nil {
		return "", err
	}
	rel, err := util.RootRelative(cg.certsRoot, basePath)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrCertsPathRefused, err)
	}
	root, err := os.OpenRoot(cg.certsRoot)
	if err != nil {
		return "", fmt.Errorf("failed to open the certificates folder: %w", err)
	}
	defer root.Close()

	for _, dir := range []string{"ca", "clients"} {
		if err := root.MkdirAll(filepath.Join(rel, dir), 0o755); err != nil {
			return "", fmt.Errorf("failed to create the %s folder: %w", dir, err)
		}
	}
	if err := util.WriteFileAtomic(root, filepath.Join(rel, "ca", name), caCertPEM, 0o644); err != nil {
		return "", fmt.Errorf("failed to write CA certificate: %w", err)
	}
	return basePath, nil
}

// GetClientCount returns the number of client certificates
func (cg *CertGenerator) GetClientCount() (int, error) {
	var count int
	err := cg.db.QueryRow(`SELECT COUNT(*) FROM mtls_clients`).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("failed to count clients: %w", err)
	}
	return count, nil
}

// UpdateCertsBasePath updates the base path for certificates
// and returns the path as stored: cleaned and resolved inside the permitted
// root. A path outside it is refused with ErrCertsPathRefused.
//
// With a CA in place, its certificate is written under the new folder first,
// and the folder and the certificate's path, which Traefik reads, are then
// saved together. If the write fails nothing is saved, so Traefik keeps
// reading the file it has.
func (cg *CertGenerator) UpdateCertsBasePath(ctx context.Context, basePath string) (string, error) {
	dir, err := cg.certsDir(basePath)
	if err != nil {
		return "", err
	}
	// Held from the start, so a CA cannot be made between the check below
	// and the write that assumes there is none.
	cg.mu.Lock()
	defer cg.mu.Unlock()
	config, err := cg.GetConfig()
	if err != nil {
		return "", err
	}
	if !config.HasCA {
		// Matched on there still being no CA, for a CA made by another
		// process on the same database.
		result, err := cg.db.ExecContext(ctx, `
			UPDATE mtls_config SET certs_base_path = ?, updated_at = ? WHERE id = 1 AND COALESCE(ca_cert, '') = ''
		`, dir, time.Now())
		if err != nil {
			return "", fmt.Errorf("failed to update certs base path: %w", err)
		}
		if n, _ := result.RowsAffected(); n == 0 {
			return "", errors.New("a certificate authority was created while the folder was being changed; try again")
		}
		return dir, nil
	}

	state, err := loadCAState(cg.db)
	if err != nil {
		return "", err
	}
	id := identityOfState(state)
	// The new folder is recorded before anything is written to it, so a
	// move that writes the CA there and then fails to save still leaves the
	// folder where deleting the CA finds it. A move that is saved takes it
	// off the list again, since it is then the folder in use.
	if dir != state.basePath {
		if err := cg.rememberFolder(ctx, dir, config.CACert); err != nil {
			return "", err
		}
	}
	certPath, err := cg.writeCA(dir, []byte(state.trustBundle()))
	if err != nil {
		return "", fmt.Errorf("the CA certificate could not be written under the new folder, so the folder was not changed: %w", err)
	}
	// The ca folders are compared, not the folders above them: a new folder
	// whose ca is a link to the old one holds the very lists just written.
	// Only a folder known to be the same is spared: one that cannot be
	// compared is treated as different.
	same := state.basePath != "" && sameDir(filepath.Join(state.basePath, "ca"), filepath.Join(dir, "ca"))
	// The old folder is touched only when it is still inside the
	// certificates root; the new one always is.
	_, oldErr := cg.certsDir(state.basePath)
	oldUsable := state.basePath != "" && oldErr == nil && !same
	// The old folder's trust files are left, since something may still read
	// them, and the folder is remembered so deleting the CA removes them. It
	// is saved in the same write as the new folder, so the move cannot be
	// kept while the folder it left is forgotten. A folder outside the root
	// is remembered too, though never touched, so deleting the CA can name
	// it for removal by hand.
	retiredFrom := ""
	if state.basePath != "" && state.basePath != dir {
		retiredFrom = state.basePath
	}
	if err := cg.saveMovedFolder(ctx, dir, certPath, config.CACert, retiredFrom); err != nil {
		return "", err
	}
	writtenCRLs := make(map[string]bool, 2)
	if err := cg.refreshTrackedCRLLocked(writtenCRLs); err != nil {
		slog.Warn("the mTLS certificate revocation list could not be written under the new folder", "error", err)
		// A list of this CA that was already in the new folder was not
		// written by this move and may miss revocations, so it is removed
		// rather than left looking current to a reader switched to this
		// folder.
		if !same {
			for _, name := range []string{crlFileName, previousCRLFileName} {
				if !writtenCRLs[name] {
					if err := cg.removeOwnedFiles(dir, id, []string{name}); err != nil {
						slog.Warn("an old revocation list in the new certificates folder could not be removed", "file", name, "error", err)
					}
				}
			}
		}
	}
	if oldUsable {
		// The CRLs left in the old folder would stop changing while still
		// looking valid, so anything still reading them would miss every
		// later revocation. They are removed, and such a reader finds no
		// list at all.
		if err := cg.retireCRLFiles(state.basePath, id); err != nil {
			slog.Warn("the revocation lists in the old certificates folder could not be removed; remove crl.pem and crl-previous.pem there", "error", err)
		}
	}
	return dir, nil
}

// rememberFolder adds dir to the folders the CA's files may be in, for as
// long as caCert is the CA, so deleting it removes what a move wrote there
// even when the move is not saved.
func (cg *CertGenerator) rememberFolder(ctx context.Context, dir, caCert string) error {
	tx, err := cg.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to update certs base path: the new folder could not be recorded: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var retired sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT retired_certs_paths FROM mtls_config WHERE id = 1`).Scan(&retired); err != nil {
		return fmt.Errorf("failed to update certs base path: the new folder could not be recorded: %w", err)
	}
	result, err := tx.ExecContext(ctx, `UPDATE mtls_config SET retired_certs_paths = ? WHERE id = 1 AND ca_cert = ?`,
		encodeRetiredPaths(withRetiredPath(parseRetiredPaths(retired.String), dir, "")), caCert)
	if err != nil {
		return fmt.Errorf("failed to update certs base path: the new folder could not be recorded: %w", err)
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return errors.New("the certificate authority changed while the folder was being moved; try again")
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to update certs base path: the new folder could not be recorded: %w", err)
	}
	return nil
}

// saveMovedFolder saves the new certificates folder, the path of the CA
// certificate in it and the folders the CA was moved out of, in one
// transaction. retiredFrom, when set, is added to those folders, and dir is
// dropped from them since it is in use again. The CA is matched as well, so a
// CA made or removed in the meantime is not given a path written for the one
// before it.
func (cg *CertGenerator) saveMovedFolder(ctx context.Context, dir, certPath, caCert, retiredFrom string) error {
	tx, err := cg.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to update certs base path: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var retired sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT retired_certs_paths FROM mtls_config WHERE id = 1`).Scan(&retired); err != nil {
		return fmt.Errorf("failed to update certs base path: %w", err)
	}
	result, err := tx.ExecContext(ctx, `
		UPDATE mtls_config SET certs_base_path = ?, ca_cert_path = ?, retired_certs_paths = ?, updated_at = ? WHERE id = 1 AND ca_cert = ?
	`, dir, certPath, encodeRetiredPaths(withRetiredPath(parseRetiredPaths(retired.String), retiredFrom, dir)), time.Now(), caCert)
	if err != nil {
		return fmt.Errorf("failed to update certs base path: %w", err)
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return errors.New("the certificate authority changed while the folder was being moved; try again")
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to update certs base path: %w", err)
	}
	return nil
}

// GetMiddlewareConfig retrieves the mTLS middleware plugin configuration
func (cg *CertGenerator) GetMiddlewareConfig() (*models.MTLSMiddlewareConfig, error) {
	var config models.MTLSMiddlewareConfig
	var rules, requestHeaders, rejectMessage sql.NullString
	var refreshInterval sql.NullInt64

	err := cg.db.QueryRow(`
		SELECT middleware_rules, middleware_request_headers, middleware_reject_message, middleware_refresh_interval
		FROM mtls_config WHERE id = 1
	`).Scan(&rules, &requestHeaders, &rejectMessage, &refreshInterval)
	if err != nil {
		return nil, fmt.Errorf("failed to get middleware config: %w", err)
	}

	if rules.Valid {
		config.Rules = rules.String
	}
	if requestHeaders.Valid {
		config.RequestHeaders = requestHeaders.String
	}
	if rejectMessage.Valid {
		config.RejectMessage = rejectMessage.String
	} else {
		config.RejectMessage = "Access denied: Valid client certificate required"
	}
	if refreshInterval.Valid {
		config.RefreshInterval = int(refreshInterval.Int64)
	} else {
		config.RefreshInterval = 300
	}

	return &config, nil
}

// UpdateMiddlewareConfig updates the mTLS middleware plugin configuration
func (cg *CertGenerator) UpdateMiddlewareConfig(config *models.MTLSMiddlewareConfig) error {
	_, err := cg.db.Exec(`
		UPDATE mtls_config SET
			middleware_rules = ?,
			middleware_request_headers = ?,
			middleware_reject_message = ?,
			middleware_refresh_interval = ?,
			updated_at = ?
		WHERE id = 1
	`, config.Rules, config.RequestHeaders, config.RejectMessage, config.RefreshInterval, time.Now())
	if err != nil {
		return fmt.Errorf("failed to update middleware config: %w", err)
	}
	return nil
}

// sameDir reports whether two paths name one folder, also when one of them
// reaches it through a link, so a move to a link back to the folder in use
// does not remove the lists it has just written there.
func sameDir(a, b string) bool {
	if a == b {
		return true
	}
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	return err == nil && os.SameFile(ai, bi)
}
