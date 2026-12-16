package services

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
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
}

// NewCertGenerator creates a new certificate generator
func NewCertGenerator(db *sql.DB) *CertGenerator {
	return &CertGenerator{db: db}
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

// GetConfig retrieves the current mTLS configuration
func (cg *CertGenerator) GetConfig() (*models.MTLSConfig, error) {
	var config models.MTLSConfig
	var caExpiry sql.NullTime
	var enabled int

	err := cg.db.QueryRow(`
		SELECT id, enabled, ca_cert, ca_cert_path, ca_subject, ca_expiry, certs_base_path, created_at, updated_at
		FROM mtls_config WHERE id = 1
	`).Scan(&config.ID, &enabled, &config.CACert, &config.CACertPath, &config.CASubject, &caExpiry, &config.CertsBasePath, &config.CreatedAt, &config.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("failed to get mTLS config: %w", err)
	}

	config.Enabled = enabled == 1
	config.HasCA = config.CACert != ""
	if caExpiry.Valid {
		config.CAExpiry = &caExpiry.Time
	}

	return &config, nil
}

// EnableMTLS enables mTLS globally
func (cg *CertGenerator) EnableMTLS() error {
	// Check if CA exists
	config, err := cg.GetConfig()
	if err != nil {
		return err
	}
	if !config.HasCA {
		return fmt.Errorf("cannot enable mTLS: CA not configured")
	}

	_, err = cg.db.Exec(`UPDATE mtls_config SET enabled = 1, updated_at = ? WHERE id = 1`, time.Now())
	if err != nil {
		return fmt.Errorf("failed to enable mTLS: %w", err)
	}

	// Ensure CA cert is written to filesystem. A CA saved by an earlier
	// release points at ca/ca.crt; it is moved to the file named after its
	// content, matched on the CA so one replaced meanwhile keeps its own path.
	certPath, err := cg.writeCA(config.CertsBasePath, []byte(config.CACert))
	if err != nil {
		slog.Warn("the mTLS CA certificate could not be written for Traefik; it is kept in the database, so check that the certificates folder is writable and save the mTLS settings again", "error", err)
		return nil
	}
	if certPath != config.CACertPath {
		if _, err := cg.db.Exec(`UPDATE mtls_config SET ca_cert_path = ?, updated_at = ? WHERE id = 1 AND ca_cert = ?`,
			certPath, time.Now(), config.CACert); err != nil {
			return fmt.Errorf("failed to save the CA certificate's path: %w", err)
		}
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

// DeleteCA removes the CA and all client certificates
func (cg *CertGenerator) DeleteCA() error {
	tx, err := cg.db.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	// Delete all clients
	_, err = tx.Exec(`DELETE FROM mtls_clients`)
	if err != nil {
		return fmt.Errorf("failed to delete clients: %w", err)
	}

	// Reset CA config
	_, err = tx.Exec(`
		UPDATE mtls_config SET
			enabled = 0,
			ca_cert = '',
			ca_key = '',
			ca_cert_path = '',
			ca_subject = '',
			ca_expiry = NULL,
			updated_at = ?
		WHERE id = 1
	`, time.Now())
	if err != nil {
		return fmt.Errorf("failed to reset CA config: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}

	return nil
}

// GetClients retrieves all client certificates
func (cg *CertGenerator) GetClients() ([]models.MTLSClient, error) {
	rows, err := cg.db.Query(`
		SELECT id, name, cert, p12_password_hint, subject, expiry, revoked, revoked_at, created_at, p12 IS NULL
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

		err := rows.Scan(&client.ID, &client.Name, &client.Cert, &client.P12PasswordHint, &client.Subject, &expiry, &revoked, &revokedAt, &client.CreatedAt, &client.Downloaded)
		if err != nil {
			return nil, fmt.Errorf("failed to scan client row: %w", err)
		}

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

	err := cg.db.QueryRow(`
		SELECT id, name, cert, p12_password_hint, subject, expiry, revoked, revoked_at, created_at, p12 IS NULL
		FROM mtls_clients WHERE id = ?
	`, id).Scan(&client.ID, &client.Name, &client.Cert, &client.P12PasswordHint, &client.Subject, &expiry, &revoked, &revokedAt, &client.CreatedAt, &client.Downloaded)
	if err != nil {
		return nil, fmt.Errorf("failed to get client: %w", err)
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

// RevokeClient marks a client certificate as revoked
func (cg *CertGenerator) RevokeClient(id string) error {
	result, err := cg.db.Exec(`
		UPDATE mtls_clients SET revoked = 1, revoked_at = ? WHERE id = ?
	`, time.Now(), id)
	if err != nil {
		return fmt.Errorf("failed to revoke client: %w", err)
	}

	rowsAffected, _ := result.RowsAffected()
	if rowsAffected == 0 {
		return fmt.Errorf("client not found: %s", id)
	}

	return nil
}

// DeleteClient removes a client certificate
func (cg *CertGenerator) DeleteClient(id string) error {
	result, err := cg.db.Exec(`DELETE FROM mtls_clients WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("failed to delete client: %w", err)
	}

	rowsAffected, _ := result.RowsAffected()
	if rowsAffected == 0 {
		return fmt.Errorf("client not found: %s", id)
	}

	return nil
}

// WriteCACertToFilesystem writes the CA certificate to the filesystem for Traefik
func (cg *CertGenerator) WriteCACertToFilesystem(basePath string, caCertPEM []byte) error {
	_, err := cg.writeCA(basePath, caCertPEM)
	return err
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

// writeCA writes the CA certificate under basePath as ca/ca-<hash>.crt, the
// file Traefik is pointed at, and as ca/ca.crt, the fixed name earlier
// releases used and that a hand-written Traefik file may still name. It
// returns the path of the first. A stored path is checked again here, because
// one saved before the guard existed, or under a different root, must not be
// written to either. Every directory and file is then made through an os.Root
// opened at the certificates root, so a link under it, even one planted after
// the check, cannot carry the write outside.
func (cg *CertGenerator) writeCA(basePath string, caCertPEM []byte) (string, error) {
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
	name := caFileName(caCertPEM)
	for _, file := range []string{name, "ca.crt"} {
		if err := util.WriteFileAtomic(root, filepath.Join(rel, "ca", file), caCertPEM, 0o644); err != nil {
			return "", fmt.Errorf("failed to write CA certificate: %w", err)
		}
	}

	certPath := filepath.Join(basePath, "ca", name)
	slog.Info("mTLS CA certificate written", "file", certPath)
	return certPath, nil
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
	config, err := cg.GetConfig()
	if err != nil {
		return "", err
	}
	if !config.HasCA {
		if _, err := cg.db.ExecContext(ctx, `
			UPDATE mtls_config SET certs_base_path = ?, updated_at = ? WHERE id = 1
		`, dir, time.Now()); err != nil {
			return "", fmt.Errorf("failed to update certs base path: %w", err)
		}
		return dir, nil
	}

	certPath, err := cg.writeCA(dir, []byte(config.CACert))
	if err != nil {
		return "", fmt.Errorf("the CA certificate could not be written under the new folder, so the folder was not changed: %w", err)
	}
	// The CA is matched as well, so a CA made or removed in the meantime is
	// not given a path written for the one before it.
	result, err := cg.db.ExecContext(ctx, `
		UPDATE mtls_config SET certs_base_path = ?, ca_cert_path = ?, updated_at = ? WHERE id = 1 AND ca_cert = ?
	`, dir, certPath, time.Now(), config.CACert)
	if err != nil {
		return "", fmt.Errorf("failed to update certs base path: %w", err)
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return "", errors.New("the certificate authority changed while the folder was being moved; try again")
	}
	return dir, nil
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
