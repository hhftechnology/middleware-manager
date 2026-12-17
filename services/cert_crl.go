package services

import (
	"crypto"
	"crypto/rand"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hhftechnology/middleware-manager/util"
)

// crlValidity is how long a signed CRL says it is good for. The maintenance
// loop signs a new one every few hours, so a CRL only goes stale when this
// service has been down for days.
const crlValidity = 7 * 24 * time.Hour

// previousCRLFileName holds the CRL of the CA a rollover replaced, while its
// overlap runs. Each file holds one CRL, as most readers expect.
const previousCRLFileName = "crl-previous.pem"

// crlFileName is the CRL written beside the CA file, for anything outside
// Traefik that wants to check a certificate.
const crlFileName = "crl.pem"

// rowQuerier is what ActiveRevokedSerials needs of a database.
type rowQuerier interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

// revokedRow is one entry of mtls_revoked.
type revokedRow struct {
	serial    string
	issuer    string
	revokedAt time.Time
	expiry    sql.NullTime
}

// ActiveRevokedSerials lists the serial numbers, in decimal, of the revoked
// certificates that have not expired, in a stable order. These go into the
// mtlswhitelist middleware, which refuses them. An expired certificate is
// left out: Traefik refuses it anyway.
func ActiveRevokedSerials(db rowQuerier) ([]string, error) {
	rows, err := activeRevoked(db, time.Now())
	if err != nil {
		return nil, err
	}
	serials := make([]string, 0, len(rows))
	for _, row := range rows {
		serials = append(serials, row.serial)
	}
	sortSerials(serials)
	return serials, nil
}

// activeRevoked reads the revoked certificates that have not expired by now.
// The expiry is compared here as an instant, not in SQL: the database keeps
// it as text with whatever offset it was written with, and text does not
// order instants written with different offsets. A certificate with no
// expiry stays listed.
func activeRevoked(db rowQuerier, now time.Time) ([]revokedRow, error) {
	rows, err := db.Query(`SELECT serial, issuer, revoked_at, expiry FROM mtls_revoked`)
	if err != nil {
		return nil, fmt.Errorf("failed to read the revoked certificates: %w", err)
	}
	defer rows.Close()
	var out []revokedRow
	for rows.Next() {
		var r revokedRow
		var revokedAt sql.NullTime
		if err := rows.Scan(&r.serial, &r.issuer, &revokedAt, &r.expiry); err != nil {
			return nil, fmt.Errorf("failed to read the revoked certificates: %w", err)
		}
		if r.expiry.Valid && !r.expiry.Time.After(now) {
			continue
		}
		r.revokedAt = revokedAt.Time
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read the revoked certificates: %w", err)
	}
	return out, nil
}

// sortSerials orders decimal serial numbers by value.
func sortSerials(serials []string) {
	sort.Slice(serials, func(i, j int) bool {
		if len(serials[i]) != len(serials[j]) {
			return len(serials[i]) < len(serials[j])
		}
		return serials[i] < serials[j]
	})
}

func (cg *CertGenerator) revokedRows() ([]revokedRow, error) {
	return activeRevoked(cg.db, time.Now())
}

// crlIssuer is a CA that signs a CRL for the certificates it issued.
type crlIssuer struct {
	cert   *x509.Certificate
	signer crypto.Signer
}

// refreshCRLLocked signs a CRL for each CA that issues trusted client
// certificates (the current one and, during a rollover's overlap, the one
// it replaced), and writes each to its own file: ca/crl.pem for the current
// CA and ca/crl-previous.pem for the replaced one, which is removed once its
// overlap ends. The caller holds cg.mu.
//
// A signing that fails marks the CRL last signed as stale, so it is not
// served again: it may miss the revocation that could not be signed.
//
// Traefik does not read this file: the middleware is given the revoked
// serials directly, so a revocation takes effect whether or not the CA key
// can be opened. The CRL is for anything else that checks these
// certificates, and is also served at /api/mtls/crl.
func (cg *CertGenerator) refreshCRLLocked() (err error) {
	signed := false
	// A file that could not be written leaves the CRL just signed good to
	// serve; any earlier failure leaves none that is.
	defer func() { cg.crlStale = err != nil && !signed }()
	state, err := loadCAState(cg.db)
	if err != nil {
		return err
	}
	if state.issuerPEM == "" {
		cg.crlPEM = nil
		return nil
	}
	now := time.Now()

	issuerCert, err := parseCertPEM(state.issuerPEM)
	if err != nil {
		return fmt.Errorf("failed to parse CA certificate: %w", err)
	}
	signer, err := cg.loadSigner(state.issuerKey)
	if err != nil {
		return fmt.Errorf("the CRL was not signed: %w", err)
	}
	issuers := []crlIssuer{{issuerCert, signer}}
	// The replaced CA's CRL is kept for as long as the bundle trusts it,
	// which is until the end of its overlap is saved, not just its deadline.
	if state.retirementPending() && state.prevKey != "" {
		prevCert, err := state.previousIssuer()
		if err != nil {
			// Its clients are still refused through the middleware's list;
			// only the CRL file goes without them.
			slog.Warn("the CA replaced by the last rollover cannot be read, so its CRL is left out", "error", err)
		} else if prevSigner, err := cg.loadSigner(state.prevKey); err == nil {
			issuers = append(issuers, crlIssuer{prevCert, prevSigner})
		} else {
			return fmt.Errorf("the CRL of the previous CA was not signed: %w", err)
		}
	}

	revoked, err := cg.revokedRows()
	if err != nil {
		return err
	}

	number := state.crlNumber + 1
	var out []byte
	files := map[string][]byte{crlFileName: nil, previousCRLFileName: nil}
	for i, issuer := range issuers {
		der, err := signCRL(issuer, revoked, number, now)
		if err != nil {
			return err
		}
		block := pem.EncodeToMemory(&pem.Block{Type: "X509 CRL", Bytes: der})
		out = append(out, block...)
		if i == 0 {
			files[crlFileName] = block
		} else {
			files[previousCRLFileName] = block
		}
	}

	if _, err := cg.db.Exec(`UPDATE mtls_config SET crl_number = ? WHERE id = 1`, number); err != nil {
		return fmt.Errorf("failed to save the CRL number: %w", err)
	}
	cg.crlPEM = out
	cg.crlUntil = now.Add(crlValidity)
	signed = true
	return cg.writeCRLFiles(state.basePath, files)
}

// signCRL signs the CRL of one CA, listing the revoked certificates it
// issued. A certificate's issuer is stored as its raw issuer name, which is
// the CA's raw subject.
func signCRL(issuer crlIssuer, revoked []revokedRow, number int64, now time.Time) ([]byte, error) {
	name := hex.EncodeToString(issuer.cert.RawSubject)
	var entries []x509.RevocationListEntry
	for _, r := range revoked {
		if r.issuer != "" && r.issuer != name {
			continue
		}
		serial, ok := new(big.Int).SetString(r.serial, 10)
		if !ok {
			continue
		}
		at := r.revokedAt
		if at.IsZero() {
			at = now
		}
		entries = append(entries, x509.RevocationListEntry{SerialNumber: serial, RevocationTime: at.UTC()})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].SerialNumber.Cmp(entries[j].SerialNumber) < 0 })
	der, err := x509.CreateRevocationList(rand.Reader, &x509.RevocationList{
		Number:                    big.NewInt(number),
		ThisUpdate:                now.UTC(),
		NextUpdate:                now.Add(crlValidity).UTC(),
		RevokedCertificateEntries: entries,
	}, issuer.cert, issuer.signer)
	if err != nil {
		return nil, fmt.Errorf("failed to sign the CRL: %w", err)
	}
	return der, nil
}

// writeCRLFiles writes each named CRL file under basePath/ca, and removes
// one given no content, through the guarded certificates root.
func (cg *CertGenerator) writeCRLFiles(basePath string, files map[string][]byte) error {
	if basePath == "" {
		return nil
	}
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
	if err := root.MkdirAll(filepath.Join(rel, "ca"), 0o755); err != nil {
		return fmt.Errorf("failed to create the ca folder: %w", err)
	}
	for _, name := range []string{crlFileName, previousCRLFileName} {
		content, ok := files[name]
		if !ok {
			continue
		}
		path := filepath.Join(rel, "ca", name)
		if content == nil {
			if err := root.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("failed to remove the CRL %s: %w", name, err)
			}
			continue
		}
		if err := util.WriteFileAtomic(root, path, content, 0o644); err != nil {
			return fmt.Errorf("failed to write the CRL: %w", err)
		}
	}
	return nil
}

// retireCRLFiles removes the CRL files from a certificates folder that is no
// longer used. A folder or file that is not there is not an error.
func (cg *CertGenerator) retireCRLFiles(basePath string) error {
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
	for _, name := range []string{crlFileName, previousCRLFileName} {
		if err := root.Remove(filepath.Join(rel, "ca", name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("failed to remove the CRL %s: %w", name, err)
		}
	}
	return nil
}

// ErrNoCRL is returned when no CRL could be signed, because there is no CA
// or its key cannot be opened.
var ErrNoCRL = errors.New("no certificate revocation list is available")

// CRL returns the latest signed CRLs as PEM, one per CA, signing them again
// when none was signed since this service started, the last signing failed,
// or the last ones expired. A CRL that may miss a revocation is never served.
func (cg *CertGenerator) CRL() ([]byte, error) {
	cg.mu.Lock()
	defer cg.mu.Unlock()
	if cg.crlPEM == nil || cg.crlStale || !time.Now().Before(cg.crlUntil) {
		// A CRL signed now but not written to its file is still served.
		if err := cg.refreshCRLLocked(); err != nil && cg.crlStale {
			return nil, fmt.Errorf("%w: %w", ErrNoCRL, err)
		}
	}
	if cg.crlPEM == nil {
		return nil, ErrNoCRL
	}
	return append([]byte(nil), cg.crlPEM...), nil
}

// errSerialUnknown is returned for a stored certificate that cannot be read.
var errSerialUnknown = errors.New("the certificate cannot be read, so its serial number is unknown and Traefik cannot be told to refuse it")

// recordRevoked adds a client certificate to mtls_revoked, from its PEM.
func recordRevoked(tx *sql.Tx, name, certPEM, serial string, now time.Time) error {
	var issuer string
	var expiry any
	if cert, err := parseCertPEM(certPEM); err == nil {
		serial = cert.SerialNumber.String()
		issuer = issuerKey(cert)
		expiry = cert.NotAfter
	}
	if serial == "" {
		return errSerialUnknown
	}
	if _, err := tx.Exec(`INSERT OR IGNORE INTO mtls_revoked (serial, name, issuer, expiry, revoked_at) VALUES (?, ?, ?, ?, ?)`,
		serial, name, issuer, expiry, now); err != nil {
		return fmt.Errorf("failed to record the revoked certificate: %w", err)
	}
	return nil
}

// RevocationPluginModule is the one mtlswhitelist build Middleware Manager
// supports and recommends: HHF Technology's. It refuses revoked
// certificates, checks them against the chain Traefik verified, fails closed
// on an expired or damaged revocation list, and reads X-Forwarded-For only
// from trusted proxies. The original build does none of these.
const RevocationPluginModule = "github.com/hhftechnology/mtlswhitelist"

// OriginalMTLSPluginModule is the mtlswhitelist build HHF Technology's was
// forked from. It is not recommended anywhere: the catalogue offers HHF
// Technology's build in its place.
const OriginalMTLSPluginModule = "github.com/smerschjohann/mtlswhitelist"

// RevocationPluginVersion is the release of RevocationPluginModule that
// Middleware Manager installs, and the oldest one whose checks it relies on.
const RevocationPluginVersion = "v0.5.0"

// The states of Traefik's mtlswhitelist plugin, as the plugin check reports
// them.
const (
	MTLSPluginMissing    = "missing"     // no mtlswhitelist plugin in the static configuration
	MTLSPluginOtherBuild = "other_build" // a build other than HHF Technology's
	MTLSPluginOutdated   = "outdated"    // HHF Technology's, older than RevocationPluginVersion
	MTLSPluginReady      = "ready"       // HHF Technology's, RevocationPluginVersion or later
)

// MTLSPluginState says where Traefik's mtlswhitelist plugin stands against
// the one build Middleware Manager supports. A version that cannot be read,
// such as a branch name, counts as outdated: nothing shows it has the checks.
func MTLSPluginState(installed bool, module, version string) string {
	switch {
	case !installed:
		return MTLSPluginMissing
	case !strings.EqualFold(strings.Split(module, "@")[0], RevocationPluginModule):
		return MTLSPluginOtherBuild
	case !versionAtLeast(version, RevocationPluginVersion):
		return MTLSPluginOutdated
	}
	return MTLSPluginReady
}

// versionAtLeast compares two vMAJOR.MINOR.PATCH versions. A pre-release or
// a version that does not parse is not at least anything.
func versionAtLeast(version, minimum string) bool {
	have, ok := parseVersion(version)
	if !ok {
		return false
	}
	want, _ := parseVersion(minimum)
	for i := range have {
		if have[i] != want[i] {
			return have[i] > want[i]
		}
	}
	return true
}

func parseVersion(version string) ([3]int, bool) {
	var parts [3]int
	fields := strings.Split(strings.TrimPrefix(strings.TrimSpace(version), "v"), ".")
	if len(fields) != 3 {
		return parts, false
	}
	for i, field := range fields {
		n, err := strconv.Atoi(field)
		if err != nil || n < 0 {
			return parts, false
		}
		parts[i] = n
	}
	return parts, true
}
