package services

import (
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/hhftechnology/middleware-manager/models"
)

// The CA that signed a client certificate, as GetClients reports it.
const (
	CAStatusCurrent  = "current"
	CAStatusPrevious = "previous"
	CAStatusRetired  = "retired"
)

// Limits on a rollover's overlap, the days the replaced CA stays trusted.
const (
	defaultOverlapDays = 30
	maxOverlapDays     = 365
)

// ErrRolloverInProgress is returned for a rollover while the previous one's
// overlap is still running: only one replaced CA is kept.
var ErrRolloverInProgress = errors.New("a CA rollover is already in progress; end its overlap before starting another")

// ErrCAChanged is returned when the CA was replaced while a certificate was
// being made; making it again uses the new CA.
var ErrCAChanged = errors.New("the certificate authority changed while the certificate was being made; try again")

// ErrOverlapChanged is returned when the CAs changed while an overlap was
// being ended, so it was left as it is.
var ErrOverlapChanged = errors.New("the certificate authorities changed since the overlap was shown or while it was being ended; nothing was changed")

// ErrNoCA is returned when an action needs a CA and none is configured.
var ErrNoCA = errors.New("CA not configured - please create a CA first")

// ErrOverlapTooLong is returned for a rollover overlap past maxOverlapDays.
var ErrOverlapTooLong = fmt.Errorf("the overlap can be at most %d days", maxOverlapDays)

// caState is the stored CA as one read: the CA that signs clients now, the
// root above it, and the CA a rollover replaced.
type caState struct {
	issuerPEM, issuerKey string
	rootPEM              string
	// prevPEM is the replaced CA's trust bundle (its root and its issuing
	// CA, or the one certificate of a single-level CA), and prevKey the key
	// of its issuing CA, kept to sign the CRL for its clients.
	prevPEM, prevKey string
	prevUntil        sql.NullTime
	basePath         string
	certPath         string
	crlNumber        int64
	// foreignRootPEM is a stored root that did not sign the issuing CA, set
	// aside by dropForeignCA.
	foreignRootPEM string
}

type rowScanner interface {
	QueryRow(query string, args ...any) *sql.Row
}

func loadCAState(db rowScanner) (*caState, error) {
	var s caState
	var certPath, basePath sql.NullString
	err := db.QueryRow(`
		SELECT ca_cert, ca_key, ca_root_cert, previous_ca_cert, previous_ca_key,
		       previous_ca_until, ca_cert_path, certs_base_path, crl_number
		FROM mtls_config WHERE id = 1
	`).Scan(&s.issuerPEM, &s.issuerKey, &s.rootPEM, &s.prevPEM, &s.prevKey,
		&s.prevUntil, &certPath, &basePath, &s.crlNumber)
	if err != nil {
		return nil, fmt.Errorf("failed to read the CA: %w", err)
	}
	s.certPath = certPath.String
	s.basePath = basePath.String
	s.dropForeignCA()
	return &s, nil
}

// dropForeignCA forgets a root and a replaced CA that do not belong with the
// issuing CA. A release before 5.1.0 writes only the issuing CA, so one that
// made a new CA on this database leaves this release's root and replaced CA
// behind. Trusting them beside the new CA would trust two unrelated
// generations, the one meant to be gone among them. foreign records that
// they were dropped, so upkeep can clear them from the database too.
func (s *caState) dropForeignCA() {
	if s.issuerPEM == "" || s.rootPEM == "" || issuedBy(s.issuerPEM, s.rootPEM) {
		return
	}
	s.foreignRootPEM = s.rootPEM
	s.rootPEM = ""
	s.prevPEM, s.prevKey = "", ""
	s.prevUntil = sql.NullTime{}
}

// issuedBy reports whether rootPEM signed issuerPEM.
func issuedBy(issuerPEM, rootPEM string) bool {
	issuer, err := parseCertPEM(issuerPEM)
	if err != nil {
		return false
	}
	root, err := parseCertPEM(rootPEM)
	if err != nil {
		return false
	}
	return issuer.CheckSignatureFrom(root) == nil
}

// clearForeignCALocked removes from the database the root and replaced CA
// that dropForeignCA set aside, and writes the trust bundle without them. It
// matches both certificates, so a CA saved in the meantime is left alone.
// The caller holds cg.mu.
func (cg *CertGenerator) clearForeignCALocked(state *caState) error {
	result, err := cg.db.Exec(`
		UPDATE mtls_config SET ca_root_cert = '', ca_root_key = '', previous_ca_cert = '', previous_ca_key = '',
		       previous_ca_until = NULL, updated_at = ?
		WHERE id = 1 AND ca_cert = ? AND ca_root_cert = ?
	`, time.Now(), state.issuerPEM, state.foreignRootPEM)
	if err != nil {
		return fmt.Errorf("failed to clear the root and replaced CA left by an older release: %w", err)
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return nil
	}
	slog.Warn("the certificate authority was replaced by a release before 5.1.0; the root and replaced CA it left behind are no longer trusted")
	return cg.publishTrustLocked()
}

// overlapActive reports whether the replaced CA is still trusted.
func (s *caState) overlapActive(now time.Time) bool {
	return s.prevPEM != "" && s.prevUntil.Valid && now.Before(s.prevUntil.Time)
}

// trustBundle is the PEM Traefik is pointed at: the root, the issuing CA and,
// until the end of a rollover's overlap is saved, the CA it replaced. Go
// treats every certificate in the file as trusted, so a client certificate
// signed by any of them is accepted, whether or not the device sends its
// intermediate. The replaced CA leaves only through endOverlapLocked, which
// writes the bundle without it in the same change that forgets it, so the
// file and the saved state never disagree.
func (s *caState) trustBundle() string {
	bundle := caBundle(s.rootPEM, s.issuerPEM)
	if s.retirementPending() {
		bundle += s.prevPEM
	}
	return bundle
}

// previousIssuer is the issuing CA of the replaced CA: the last certificate
// of its bundle.
func (s *caState) previousIssuer() (*x509.Certificate, error) {
	certs, err := parseCertsPEM(s.prevPEM)
	if err != nil {
		return nil, err
	}
	return certs[len(certs)-1], nil
}

// clientCAStatus says which CA signed a client certificate.
func (s *caState) clientCAStatus(certPEM string, now time.Time) string {
	cert, err := parseCertPEM(certPEM)
	if err != nil {
		return ""
	}
	if issuer, err := parseCertPEM(s.issuerPEM); err == nil && cert.CheckSignatureFrom(issuer) == nil {
		return CAStatusCurrent
	}
	// The replaced CA's clients stay "previous" until the change that stops
	// trusting it is saved, even after its deadline: until then the bundle
	// Traefik reads still trusts it.
	if s.retirementPending() {
		if issuer, err := s.previousIssuer(); err == nil && cert.CheckSignatureFrom(issuer) == nil {
			return CAStatusPrevious
		}
	}
	return CAStatusRetired
}

// retirementPending reports whether a replaced CA is still saved, so the
// trust Traefik was last given still includes it. It stays true past the
// deadline until upkeep saves the change that ends the overlap.
func (s *caState) retirementPending() bool {
	return s.prevPEM != ""
}

// previousFingerprint is the SHA-256 of the replaced issuing CA, which an
// operator's request to end the overlap names so a stale one is refused.
func (s *caState) previousFingerprint() string {
	issuer, err := s.previousIssuer()
	if err != nil {
		return ""
	}
	return certFingerprint(issuer)
}

// certFingerprint is the hex SHA-256 of a certificate.
func certFingerprint(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.Raw)
	return hex.EncodeToString(sum[:])
}

// publishTrustLocked writes the trust bundle for Traefik and saves its path.
// The caller holds cg.mu.
func (cg *CertGenerator) publishTrustLocked() error {
	state, err := loadCAState(cg.db)
	if err != nil {
		return fmt.Errorf("%w: %w", errTrustNotSaved, err)
	}
	return cg.writeTrustLocked(state, state.trustBundle())
}

// errTrustNotSaved marks a failure to read or save the CA in the database,
// as against one to write its file, which the CA kept in the database can
// recover from.
var errTrustNotSaved = errors.New("the CA's trust could not be saved")

// writeTrustLocked writes bundle as the file Traefik trusts and saves its
// path. The caller holds cg.mu.
func (cg *CertGenerator) writeTrustLocked(state *caState, bundle string) error {
	if state.issuerPEM == "" {
		return nil
	}
	certPath, err := cg.stageCA(state.basePath, []byte(bundle))
	if err != nil {
		return err
	}
	if certPath != state.certPath {
		// Matched on the CA, so a CA replaced meanwhile keeps its own path.
		if _, err := cg.db.Exec(`UPDATE mtls_config SET ca_cert_path = ?, updated_at = ? WHERE id = 1 AND ca_cert = ?`,
			certPath, time.Now(), state.issuerPEM); err != nil {
			return fmt.Errorf("%w: failed to save the CA certificate's path: %w", errTrustNotSaved, err)
		}
	}
	cg.writeAliasAfterSave(state.basePath, []byte(bundle))
	return nil
}

// writeAliasAfterSave writes ca/ca.crt once a change is saved. The saved
// path is the content-addressed file, so a failure here leaves Traefik
// right; only a hand-written Traefik file that names ca/ca.crt lags.
func (cg *CertGenerator) writeAliasAfterSave(basePath string, bundle []byte) {
	if err := cg.writeCAAlias(basePath, bundle); err != nil {
		slog.Warn("ca/ca.crt could not be updated; Traefik reads the CA from its content-addressed file, but a Traefik file that names ca/ca.crt still has the old CA", "error", err)
	}
}

// RolloverCA makes a new CA that signs every client certificate from now on.
// The CA it replaces stays trusted for the overlap, so its clients keep
// working while they are given new certificates; after the overlap Traefik
// no longer trusts it.
func (cg *CertGenerator) RolloverCA(req models.RolloverCARequest) (*models.MTLSConfig, error) {
	if req.OverlapDays <= 0 {
		req.OverlapDays = defaultOverlapDays
	}
	if req.OverlapDays > maxOverlapDays {
		return nil, ErrOverlapTooLong
	}

	// Checked before the slow key generation, and again after it.
	state, err := loadCAState(cg.db)
	if err != nil {
		return nil, err
	}
	if err := checkRollover(cg, state); err != nil {
		return nil, err
	}

	pair, err := newCAPair(req.CreateCARequest)
	if err != nil {
		return nil, err
	}
	issuerKey, err := cg.sealKey(pair.issuerKeyPEM)
	if err != nil {
		return nil, err
	}

	cg.mu.Lock()
	defer cg.mu.Unlock()

	current, err := loadCAState(cg.db)
	if err != nil {
		return nil, err
	}
	if current.issuerPEM != state.issuerPEM {
		return nil, errors.New("the certificate authority changed while the new one was being made; try again")
	}
	if err := checkRollover(cg, current); err != nil {
		return nil, err
	}

	// The settings the rollover leaves alone, read before it, so a reply
	// that cannot read them back afterwards still reports them as they are.
	before, beforeErr := cg.GetConfig()
	if beforeErr != nil {
		before = nil
	}
	now := time.Now()
	until := now.AddDate(0, 0, req.OverlapDays)
	notAfter := pair.notAfter
	previous := caBundle(current.rootPEM, current.issuerPEM)
	// The bundle that trusts both CAs is written before the new CA is saved,
	// so a client given a certificate by the new CA is never refused because
	// the file Traefik reads was not written.
	bundle := []byte(caBundle(string(pair.rootPEM), string(pair.issuerPEM)) + previous)
	certPath, err := cg.stageCA(current.basePath, bundle)
	if err != nil {
		return nil, fmt.Errorf("failed to write the CA certificates for Traefik: %w", err)
	}
	result, err := cg.db.Exec(`
		UPDATE mtls_config SET
			ca_cert = ?,
			ca_key = ?,
			ca_root_cert = ?,
			ca_root_key = '',
			retired_ca_certs = COALESCE(retired_ca_certs, '') || ?,
			previous_ca_cert = ?,
			previous_ca_key = ?,
			previous_ca_until = ?,
			ca_subject = ?,
			ca_expiry = ?,
			ca_cert_path = ?,
			updated_at = ?
		WHERE id = 1 AND ca_cert = ?
	`, string(pair.issuerPEM), issuerKey, string(pair.rootPEM),
		current.prevPEM, previous, current.issuerKey, until,
		pair.subject, notAfter, certPath, now, current.issuerPEM)
	if err != nil {
		return nil, fmt.Errorf("failed to save the new CA: %w", err)
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return nil, errors.New("the certificate authority changed while the new one was being made; try again")
	}
	cg.writeAliasAfterSave(current.basePath, bundle)

	if err := cg.refreshCRLLocked(); err != nil {
		slog.Warn("the mTLS certificate revocation list could not be written", "error", err)
	}
	slog.Info("mTLS CA rolled over", "previous_trusted_until", until.Format(time.RFC3339))
	config, err := cg.GetConfig()
	if err != nil {
		// The rollover is saved, so it is not reported as failed: retrying
		// would only be refused as a rollover already running.
		slog.Warn("the mTLS CA was rolled over, but its settings could not be read back", "error", err)
		return rolledOverConfig(before, pair, notAfter, certPath, until, current, now), nil
	}
	return config, nil
}

// rolledOverConfig describes a rollover from the values it saved, for when
// they cannot be read back. before holds the settings read just before the
// rollover, which it does not change, such as whether mTLS is on; it is nil
// when they could not be read either.
func rolledOverConfig(before *models.MTLSConfig, pair *caPair, notAfter time.Time, certPath string, until time.Time, previous *caState, now time.Time) *models.MTLSConfig {
	config := &models.MTLSConfig{ID: 1, CertsBasePath: previous.basePath}
	if before != nil {
		copied := *before
		config = &copied
	}
	config.HasCA = true
	config.CACert = ""
	config.CACertPath = certPath
	config.CASubject = pair.subject
	config.CAExpiry = &notAfter
	config.Layout = "intermediate"
	config.PreviousCAUntil = &until
	config.UpdatedAt = now
	config.IssuerExpiry = nil
	config.PreviousCASubject = ""
	config.PreviousCAFingerprint = ""
	if issuer, err := parseCertPEM(string(pair.issuerPEM)); err == nil {
		issuerExpiry := issuer.NotAfter
		config.IssuerExpiry = &issuerExpiry
	}
	if prev, err := parseCertPEM(previous.issuerPEM); err == nil {
		config.PreviousCASubject = prev.Subject.String()
		config.PreviousCAFingerprint = certFingerprint(prev)
	}
	return config
}

// checkRollover refuses a rollover with no CA, with one already running, or
// with the current CA's key out of reach: the replaced CA's key still signs
// the CRL for its clients.
func checkRollover(cg *CertGenerator, s *caState) error {
	if s.issuerPEM == "" {
		return ErrNoCA
	}
	if s.overlapActive(time.Now()) {
		return ErrRolloverInProgress
	}
	if _, err := cg.loadSigner(s.issuerKey); err != nil {
		return err
	}
	return nil
}

// EndCAOverlap stops trusting the CA a rollover replaced, before its overlap
// would end by itself. Its clients are refused from then on. previous is the
// fingerprint of the replaced CA the operator was shown; when it no longer
// names the replaced CA, nothing is changed. An empty one matches any.
func (cg *CertGenerator) EndCAOverlap(previous string) error {
	cg.mu.Lock()
	defer cg.mu.Unlock()
	err := cg.endOverlapLocked(previous)
	if errors.Is(err, errCRLNotSigned) {
		// The trust change is saved; the CRL is signed again by upkeep or by
		// the next request for it.
		slog.Warn("the mTLS certificate revocation list could not be written", "error", err)
		return nil
	}
	return err
}

// errCRLNotSigned marks an overlap that was ended and saved, after which the
// CRL could not be signed again.
var errCRLNotSigned = errors.New("the CRL could not be signed again")

func (cg *CertGenerator) endOverlapLocked(previous string) error {
	state, err := loadCAState(cg.db)
	if err != nil {
		return err
	}
	if state.prevPEM == "" {
		return nil
	}
	if previous != "" && previous != state.previousFingerprint() {
		return ErrOverlapChanged
	}
	// The bundle without the replaced CA is written first, and its path is
	// saved in the same change that forgets the replaced CA, so the two
	// cannot disagree. A failed write leaves the overlap saved, so it is
	// tried again rather than reported as ended while Traefik still trusts
	// it. The change is matched on both CAs: one that changed meanwhile is
	// left as it is.
	bundle := caBundle(state.rootPEM, state.issuerPEM)
	certPath, err := cg.stageCA(state.basePath, []byte(bundle))
	if err != nil {
		return fmt.Errorf("failed to write the CA certificates for Traefik without the previous CA: %w", err)
	}
	result, err := cg.db.Exec(`
		UPDATE mtls_config SET ca_cert_path = ?,
		       retired_ca_certs = COALESCE(retired_ca_certs, '') || previous_ca_cert,
		       previous_ca_cert = '', previous_ca_key = '', previous_ca_until = NULL, updated_at = ?
		WHERE id = 1 AND previous_ca_cert = ? AND ca_cert = ?
	`, certPath, time.Now(), state.prevPEM, state.issuerPEM)
	if err != nil {
		return fmt.Errorf("failed to end the CA overlap: %w", err)
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return ErrOverlapChanged
	}
	cg.writeAliasAfterSave(state.basePath, []byte(bundle))
	slog.Info("mTLS: the CA replaced by the last rollover is no longer trusted")
	if err := cg.refreshCRLLocked(); err != nil {
		return fmt.Errorf("%w: %w", errCRLNotSigned, err)
	}
	return nil
}

// maintenanceInterval is how often the CRL is signed again. A CRL is valid
// for crlValidity, well beyond this.
const maintenanceInterval = 6 * time.Hour

// maintenanceRetry is how soon upkeep that failed is tried again.
const maintenanceRetry = 5 * time.Minute

// StartMaintenance runs the CA's upkeep now and then again when it is next
// due: it ends a rollover's overlap when its time is up, and signs the CRL
// again before the last one expires.
func (cg *CertGenerator) StartMaintenance() {
	if !cg.task.begin() {
		return
	}
	go func() {
		defer cg.task.finish()
		timer := time.NewTimer(cg.maintain())
		defer timer.Stop()
		for {
			select {
			case <-cg.task.stopping():
				return
			case <-timer.C:
				timer.Reset(cg.maintain())
			}
		}
	}()
}

// StopMaintenance stops the loop StartMaintenance started and waits for it.
func (cg *CertGenerator) StopMaintenance() {
	cg.task.halt("mTLS CA maintenance")
}

// maintain does the upkeep that is due and returns how long to wait before
// the next run: sooner after a failure, and no later than the moment a
// rollover's overlap ends, so the replaced CA stops being trusted on time.
func (cg *CertGenerator) maintain() time.Duration {
	cg.mu.Lock()
	defer cg.mu.Unlock()
	state, err := loadCAState(cg.db)
	if err != nil {
		slog.Warn("mTLS maintenance could not read the CA", "error", err)
		return maintenanceRetry
	}
	if state.issuerPEM == "" {
		return maintenanceInterval
	}
	if state.foreignRootPEM != "" {
		if err := cg.clearForeignCALocked(state); err != nil {
			slog.Warn("mTLS maintenance could not clear the CA an older release left behind; it will try again", "error", err)
			return maintenanceRetry
		}
	}
	now := time.Now()
	if state.prevPEM != "" && !state.overlapActive(now) {
		if err := cg.endOverlapLocked(""); errors.Is(err, errCRLNotSigned) {
			slog.Warn("mTLS maintenance ended the CA overlap but could not sign the revocation list again; it will try again", "error", err)
			return maintenanceRetry
		} else if err != nil {
			slog.Warn("mTLS maintenance could not end the CA overlap; it will try again", "error", err)
			return maintenanceRetry
		}
		return maintenanceInterval // endOverlapLocked signed the CRL
	}
	if err := cg.refreshCRLLocked(); err != nil {
		slog.Warn("the mTLS certificate revocation list could not be signed again; it will try again", "error", err)
		return maintenanceRetry
	}
	if state.overlapActive(now) {
		if untilEnd := state.prevUntil.Time.Sub(now); untilEnd < maintenanceInterval {
			return untilEnd + time.Second
		}
	}
	return maintenanceInterval
}
