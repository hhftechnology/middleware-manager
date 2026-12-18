package database

import (
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"log/slog"
)

// addMTLSRevocationColumns adds each client certificate's serial number and
// fills it from the stored certificate, then records every client already
// marked revoked in mtls_revoked, which is what Traefik is told to refuse.
// Before this release a revocation was only a mark, so the certificates
// revoked then start being refused once the plugin that checks them is in
// place.
func addMTLSRevocationColumns(db *sql.DB) error {
	added, err := addColumns(db, "mtls_clients", []column{
		{"serial", "TEXT DEFAULT ''"},
	}, backfillMTLSSerials)
	if err != nil {
		return err
	}
	if added["serial"] {
		slog.Debug("client certificates now record their serial numbers")
	}
	return nil
}

func backfillMTLSSerials(tx *sql.Tx, added map[string]bool) error {
	if !added["serial"] {
		return nil
	}
	clients, err := readMTLSClientsForBackfill(tx)
	if err != nil {
		return err
	}
	if len(clients) > 0 {
		slog.Info("database upgraded: client certificates now record their serial numbers, and revoked ones are listed for Traefik to refuse", "clients", len(clients))
	}

	for _, c := range clients {
		if c.serial == "" {
			continue
		}
		if _, err := tx.Exec(`UPDATE mtls_clients SET serial = ? WHERE id = ?`, c.serial, c.id); err != nil {
			return fmt.Errorf("failed to record the serial of %s: %w", c.name, err)
		}
		if !c.revoked {
			continue
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO mtls_revoked (serial, name, issuer, expiry, revoked_at) VALUES (?, ?, ?, ?, ?)`,
			c.serial, c.name, c.issuer, c.expiry, c.revokedAt); err != nil {
			return fmt.Errorf("failed to list %s as revoked: %w", c.name, err)
		}
	}
	return nil
}

// addMTLSCALayoutColumns adds what the root and intermediate layout, CA
// rollover and signed CRLs keep. A CA made before this release has no root
// row: it signs client certificates itself, and keeps working as it is.
func addMTLSCALayoutColumns(db *sql.DB) error {
	_, err := addColumns(db, "mtls_config", []column{
		// The root that signed the issuing CA in ca_cert. Empty for a CA
		// that signs client certificates itself.
		{"ca_root_cert", "TEXT DEFAULT ''"},
		{"ca_root_key", "TEXT DEFAULT ''"},
		// The CA a rollover replaced, trusted next to the new one until
		// previous_ca_until: its certificates, root first, and its issuing key,
		// which still signs its CRL.
		{"previous_ca_cert", "TEXT DEFAULT ''"},
		{"previous_ca_key", "TEXT DEFAULT ''"},
		{"previous_ca_until", "TIMESTAMP"},
		// The number of the last CRL signed, which must only grow.
		{"crl_number", "INTEGER DEFAULT 0"},
		// The certificates folders the CA was moved out of, as a JSON array.
		// Their trust files are left in place, since something may still
		// read them, and are removed when the CA is deleted.
		{"retired_certs_paths", "TEXT DEFAULT ''"},
		// Public certificates from ended overlaps, used only to recognize
		// old on-disk trust files on deletion. Never part of the live bundle.
		{"retired_ca_certs", "TEXT DEFAULT ''"},
		// The folders that may still hold files of a deleted CA, each with
		// that CA's certificates, as a JSON array, so trying again removes
		// its files and not those of a CA made since.
		{"ca_files_left", "TEXT DEFAULT ''"},
	}, nil)
	return err
}

// dropMTLSClientKeys removes the copies of client private keys that earlier
// releases kept beside the encrypted bundle, and the bundles of revoked
// certificates. A bundle not yet downloaded still holds its key, so it stays
// downloadable. It runs at every start and changes nothing once done.
func dropMTLSClientKeys(db *sql.DB) error {
	result, err := db.Exec(`UPDATE mtls_clients SET key = '', p12 = CASE WHEN revoked = 1 THEN NULL ELSE p12 END
		WHERE key != '' OR (revoked = 1 AND p12 IS NOT NULL)`)
	if err != nil {
		return fmt.Errorf("failed to remove stored client keys: %w", err)
	}
	if n, err := result.RowsAffected(); err == nil && n > 0 {
		slog.Info("removed stored copies of client certificate keys", "clients", n)
	}
	return nil
}

// dropMTLSRootKey removes the root CA's private key, which releases before
// this one kept beside the issuing key. The root only signs the intermediate
// when a CA is made, so the running service has no use for its key, and
// keeping it would let anyone with the database and the passphrase make a
// new intermediate. It runs at every start and changes nothing once done.
func dropMTLSRootKey(db *sql.DB) error {
	result, err := db.Exec(`UPDATE mtls_config SET ca_root_key = '' WHERE ca_root_key != ''`)
	if err != nil {
		return fmt.Errorf("failed to remove the stored root CA key: %w", err)
	}
	if n, err := result.RowsAffected(); err == nil && n > 0 {
		slog.Info("removed the stored root CA key, which is no longer kept")
	}
	return nil
}

// dropMTLSPasswordHints removes the first and last characters of each .p12
// password that releases before this one kept as a hint, in the clear, next
// to the bundle that password protects.
func dropMTLSPasswordHints(db *sql.DB) error {
	result, err := db.Exec(`UPDATE mtls_clients SET p12_password_hint = '' WHERE p12_password_hint IS NOT NULL AND p12_password_hint != ''`)
	if err != nil {
		return fmt.Errorf("failed to remove the stored .p12 password hints: %w", err)
	}
	if n, err := result.RowsAffected(); err == nil && n > 0 {
		slog.Info("removed stored .p12 password hints", "clients", n)
	}
	return nil
}

func parseCertificatePEM(data string) (*x509.Certificate, error) {
	block, _ := pem.Decode([]byte(data))
	if block == nil {
		return nil, fmt.Errorf("no PEM certificate")
	}
	return x509.ParseCertificate(block.Bytes)
}

// mtlsBackfillClient is one stored client certificate, read for the serial
// number backfill.
type mtlsBackfillClient struct {
	id, name, serial, issuer string
	expiry, revokedAt        sql.NullTime
	revoked                  bool
}

// readMTLSClientsForBackfill reads every stored client certificate and works
// out its serial number and issuer.
func readMTLSClientsForBackfill(tx *sql.Tx) ([]mtlsBackfillClient, error) {
	rows, err := tx.Query(`SELECT id, name, cert, expiry, revoked, revoked_at FROM mtls_clients`)
	if err != nil {
		return nil, fmt.Errorf("failed to read client certificates: %w", err)
	}
	defer rows.Close()
	var clients []mtlsBackfillClient
	for rows.Next() {
		var c mtlsBackfillClient
		var cert string
		var revoked int
		if err := rows.Scan(&c.id, &c.name, &cert, &c.expiry, &revoked, &c.revokedAt); err != nil {
			return nil, fmt.Errorf("failed to read a client certificate: %w", err)
		}
		c.revoked = revoked == 1
		parsed, err := parseCertificatePEM(cert)
		if err != nil {
			// Kept without a serial: it cannot be listed, and the log says
			// which client it is.
			slog.Warn("a client certificate could not be read, so its serial number is not recorded", "client", c.name, "error", err)
		} else {
			c.serial = parsed.SerialNumber.String()
			c.issuer = hex.EncodeToString(parsed.RawIssuer)
		}
		clients = append(clients, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read client certificates: %w", err)
	}
	return clients, nil
}
