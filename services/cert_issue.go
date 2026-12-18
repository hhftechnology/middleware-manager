package services

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hhftechnology/middleware-manager/models"
	"software.sslmate.com/src/go-pkcs12"
)

// caPair is a new root and the intermediate it signed, which signs the client
// certificates. Keeping them apart means the root key is only used to sign an
// intermediate, and a replaced intermediate does not need every trust store
// changed. The root key signs the intermediate in memory and is then thrown
// away: it is never stored, so the running service cannot be made to sign
// with it.
type caPair struct {
	rootPEM                 []byte
	issuerPEM, issuerKeyPEM []byte
	notAfter                time.Time
	subject                 string
}

// newCAPair makes a root and an intermediate, both RSA 4096, valid for the
// requested number of days.
func newCAPair(req models.CreateCARequest) (*caPair, error) {
	if req.ValidityDays <= 0 {
		req.ValidityDays = 1825 // 5 years
	}
	if err := checkCAValidity(req.ValidityDays); err != nil {
		return nil, err
	}
	subject := pkix.Name{CommonName: req.CommonName}
	if req.Organization != "" {
		subject.Organization = []string{req.Organization}
	}
	if req.Country != "" {
		subject.Country = []string{req.Country}
	}
	notBefore := time.Now()
	notAfter := notBefore.AddDate(0, 0, req.ValidityDays)

	rootKey, err := rsa.GenerateKey(rand.Reader, 4096)
	if err != nil {
		return nil, fmt.Errorf("failed to generate private key: %w", err)
	}
	rootTemplate := &x509.Certificate{
		SerialNumber:          newSerial(),
		Subject:               subject,
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		// One intermediate may follow the root.
		MaxPathLen: 1,
	}
	if rootTemplate.SerialNumber == nil {
		return nil, errors.New("failed to generate serial number")
	}
	rootDER, err := x509.CreateCertificate(rand.Reader, rootTemplate, rootTemplate, &rootKey.PublicKey, rootKey)
	if err != nil {
		return nil, fmt.Errorf("failed to create CA certificate: %w", err)
	}
	rootCert, err := x509.ParseCertificate(rootDER)
	if err != nil {
		return nil, fmt.Errorf("failed to parse CA certificate: %w", err)
	}

	issuerKey, err := rsa.GenerateKey(rand.Reader, 4096)
	if err != nil {
		return nil, fmt.Errorf("failed to generate private key: %w", err)
	}
	issuerSubject := subject
	issuerSubject.CommonName = req.CommonName + " Intermediate"
	issuerTemplate := &x509.Certificate{
		SerialNumber:          newSerial(),
		Subject:               issuerSubject,
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
	}
	if issuerTemplate.SerialNumber == nil {
		return nil, errors.New("failed to generate serial number")
	}
	issuerDER, err := x509.CreateCertificate(rand.Reader, issuerTemplate, rootCert, &issuerKey.PublicKey, rootKey)
	if err != nil {
		return nil, fmt.Errorf("failed to create the intermediate CA certificate: %w", err)
	}

	subjectStr := fmt.Sprintf("CN=%s", req.CommonName)
	if req.Organization != "" {
		subjectStr += fmt.Sprintf(", O=%s", req.Organization)
	}
	if req.Country != "" {
		subjectStr += fmt.Sprintf(", C=%s", req.Country)
	}

	return &caPair{
		rootPEM:      pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: rootDER}),
		issuerPEM:    pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: issuerDER}),
		issuerKeyPEM: pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(issuerKey)}),
		notAfter:     notAfter,
		subject:      subjectStr,
	}, nil
}

// newSerial returns a random 128-bit serial number, or nil if the system has
// no randomness to give.
func newSerial() *big.Int {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil
	}
	return serial
}

// DefaultCertsBasePath is the certificates folder used until one is set.
const DefaultCertsBasePath = "/etc/traefik/certs"

// ErrCertsFolderChanged is returned when the certificates folder was changed
// by another process while a CA was being made there.
var ErrCertsFolderChanged = errors.New("the certificates folder changed while the certificate authority was being made; try again")

// CreateCA creates a new Certificate Authority in the certificates folder as
// it is set when the CA is saved, so a folder changed while the keys were
// being made is the one used.
func (cg *CertGenerator) CreateCA(req models.CreateCARequest) (*models.MTLSConfig, error) {
	// Checked before the key is generated, so a refused path costs nothing
	// and nothing about it is stored. It is read again once the lock is held.
	if _, _, err := cg.storedCertsDir(); err != nil {
		return nil, err
	}
	return cg.generateCA(req, "", false)
}

// GenerateCA creates a new Certificate Authority, a root and an intermediate
// that signs the client certificates, in basePath.
func (cg *CertGenerator) GenerateCA(req models.CreateCARequest, basePath string) (*models.MTLSConfig, error) {
	// Checked before the key is generated, so a refused path costs nothing
	// and nothing about it is stored.
	basePath, err := cg.certsDir(basePath)
	if err != nil {
		return nil, err
	}
	return cg.generateCA(req, basePath, true)
}

// storedCertsDir returns the certificates folder as set, resolved inside the
// permitted root, and the value stored for it, which is empty while the
// default is in use.
func (cg *CertGenerator) storedCertsDir() (string, string, error) {
	var stored sql.NullString
	if err := cg.db.QueryRow(`SELECT certs_base_path FROM mtls_config WHERE id = 1`).Scan(&stored); err != nil {
		return "", "", fmt.Errorf("failed to get mTLS config: %w", err)
	}
	path := stored.String
	if path == "" {
		path = DefaultCertsBasePath
	}
	dir, err := cg.certsDir(path)
	return dir, stored.String, err
}

// beforeCASaved runs between writing a new CA's file and saving the CA. Tests
// set it to change the database at that moment.
var beforeCASaved = func() {}

// generateCA makes the CA. With fixed set it is made in basePath; otherwise
// in the certificates folder as set once the lock is held, and saved only
// while that is still the folder set.
func (cg *CertGenerator) generateCA(req models.CreateCARequest, basePath string, fixed bool) (*models.MTLSConfig, error) {
	pair, err := newCAPair(req)
	if err != nil {
		return nil, err
	}
	issuerKey, err := cg.sealKey(pair.issuerKeyPEM)
	if err != nil {
		return nil, err
	}

	cg.mu.Lock()
	defer cg.mu.Unlock()

	stored := ""
	if !fixed {
		// Read under the lock, so a folder change saved while the keys were
		// being made is not undone by saving the folder read before it.
		basePath, stored, err = cg.storedCertsDir()
		if err != nil {
			return nil, err
		}
	}

	// The CA file holds the root and the intermediate, and is named after
	// its content, so a new CA gives Traefik a new path and a running Traefik
	// loads it; see caFileName.
	bundle := caBundle(string(pair.rootPEM), string(pair.issuerPEM))
	// The file is written before anything is saved: a new CA clears the
	// revoked list, and a CA whose file Traefik cannot read would leave the
	// old CA trusted with nothing it revoked still refused.
	certPath, err := cg.stageCA(basePath, []byte(bundle))
	if err != nil {
		return nil, fmt.Errorf("the CA certificate could not be written for Traefik, so nothing was changed: %w", err)
	}
	beforeCASaved()
	now := time.Now()
	notAfter := pair.notAfter

	config := &models.MTLSConfig{
		ID:            1,
		Enabled:       false,
		CACert:        string(pair.issuerPEM),
		CAKey:         issuerKey,
		CACertPath:    certPath,
		CASubject:     pair.subject,
		CAExpiry:      &notAfter,
		CertsBasePath: basePath,
		HasCA:         true,
		CreatedAt:     now,
		UpdatedAt:     now,
	}

	// A new CA starts with no previous CA and no revocations: the
	// certificates of the one it replaces are no longer trusted at all.
	tx, err := cg.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	// The folders of a CA this one replaces are recorded with that CA's
	// certificates, so its files there can still be removed, and never
	// this CA's.
	var oldCert, oldRoot, oldPrev, oldBase, retired, filesLeft sql.NullString
	if err := tx.QueryRow(`SELECT ca_cert, ca_root_cert, previous_ca_cert, certs_base_path, retired_certs_paths, ca_files_left FROM mtls_config WHERE id = 1`).
		Scan(&oldCert, &oldRoot, &oldPrev, &oldBase, &retired, &filesLeft); err != nil {
		return nil, fmt.Errorf("failed to read the CA being replaced: %w", err)
	}
	pending := parseFilesLeft(filesLeft.String)
	if oldCert.String != "" {
		pending = filesLeftFor(pending, withRetiredPath(parseRetiredPaths(retired.String), oldBase.String, ""), identityOf(oldCert.String, oldRoot.String, oldPrev.String))
	}
	result, err := tx.Exec(`
		UPDATE mtls_config SET
			ca_cert = ?,
			ca_key = ?,
			ca_root_cert = ?,
			ca_root_key = '',
			previous_ca_cert = '',
			previous_ca_key = '',
			previous_ca_until = NULL,
			ca_cert_path = ?,
			ca_subject = ?,
			ca_expiry = ?,
			certs_base_path = ?,
			retired_certs_paths = '',
			ca_files_left = ?,
			updated_at = ?
		WHERE id = 1 AND (? OR COALESCE(certs_base_path, '') = ?)
	`, config.CACert, issuerKey, string(pair.rootPEM), config.CACertPath, config.CASubject, config.CAExpiry, config.CertsBasePath, encodeFilesLeft(pending), config.UpdatedAt, fixed, stored)
	if err != nil {
		return nil, fmt.Errorf("failed to save CA to database: %w", err)
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return nil, ErrCertsFolderChanged
	}
	if _, err := tx.Exec(`DELETE FROM mtls_revoked`); err != nil {
		return nil, fmt.Errorf("failed to clear the revoked certificates: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to save CA to database: %w", err)
	}

	cg.writeAliasAfterSave(basePath, []byte(bundle))
	if err := cg.refreshCRLLocked(); err != nil {
		slog.Warn("the mTLS certificate revocation list could not be written", "error", err)
	}

	return config, nil
}

// caBundle joins a root and its issuing CA into the PEM Traefik trusts. A CA
// made before the intermediate layout has no root, and is its own bundle.
func caBundle(rootPEM, issuerPEM string) string {
	if rootPEM == "" {
		return issuerPEM
	}
	return rootPEM + issuerPEM
}

// issuingCA reads the CA that signs client certificates now: its certificate,
// its key, the chain a client presents with its own certificate, and the CA's
// PEM as stored, which the client is saved against.
func (cg *CertGenerator) issuingCA() (*x509.Certificate, crypto.Signer, []*x509.Certificate, string, error) {
	var caCertPEM, caKey, rootPEM string
	err := cg.db.QueryRow(`SELECT ca_cert, ca_key, ca_root_cert FROM mtls_config WHERE id = 1`).Scan(&caCertPEM, &caKey, &rootPEM)
	if err != nil {
		return nil, nil, nil, "", fmt.Errorf("failed to get CA from database: %w", err)
	}
	if caCertPEM == "" || caKey == "" {
		return nil, nil, nil, "", fmt.Errorf("CA not configured - please create a CA first")
	}
	caCert, err := parseCertPEM(caCertPEM)
	if err != nil {
		return nil, nil, nil, "", fmt.Errorf("failed to parse CA certificate: %w", err)
	}
	signer, err := cg.loadSigner(caKey)
	if err != nil {
		return nil, nil, nil, "", err
	}
	chain := []*x509.Certificate{caCert}
	// A root that did not sign this CA was left by an older release that
	// replaced the CA; see dropForeignCA.
	if rootPEM != "" && issuedBy(caCertPEM, rootPEM) {
		root, err := parseCertPEM(rootPEM)
		if err != nil {
			return nil, nil, nil, "", fmt.Errorf("failed to parse the root CA certificate: %w", err)
		}
		chain = append(chain, root)
	}
	return caCert, signer, chain, caCertPEM, nil
}

// parseCertPEM parses the first certificate in a PEM string.
func parseCertPEM(data string) (*x509.Certificate, error) {
	block, _ := pem.Decode([]byte(data))
	if block == nil {
		return nil, errors.New("failed to decode certificate PEM")
	}
	return x509.ParseCertificate(block.Bytes)
}

// parseCertsPEM parses every certificate in a PEM string, in order.
func parseCertsPEM(data string) ([]*x509.Certificate, error) {
	rest := []byte(data)
	var certs []*x509.Certificate
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, err
		}
		certs = append(certs, cert)
	}
	if len(certs) == 0 {
		return nil, errors.New("no PEM certificate")
	}
	return certs, nil
}

// ErrIssuerExpired is returned when the CA that signs client certificates
// has expired, so no certificate it signs could be used.
var ErrIssuerExpired = errors.New("the certificate authority that signs client certificates has expired")

// GenerateClientCert creates a new client certificate signed by the CA
func (cg *CertGenerator) GenerateClientCert(req models.CreateClientRequest) (*models.MTLSClient, error) {
	if err := checkClientRequest(req); err != nil {
		return nil, err
	}
	// Set defaults
	if req.ValidityDays <= 0 {
		req.ValidityDays = 730 // 2 years
	}
	caCert, caKey, chain, caPEM, err := cg.issuingCA()
	if err != nil {
		return nil, err
	}
	// Checked before the key is made, so the most common mistake costs
	// nothing; the insert below catches one that lands meanwhile.
	var taken int
	if err := cg.db.QueryRow(`SELECT COUNT(*) FROM mtls_clients WHERE name = ?`, req.Name).Scan(&taken); err != nil {
		return nil, fmt.Errorf("failed to check the client name: %w", err)
	}
	if taken > 0 {
		return nil, ErrClientNameTaken
	}

	// Generate client private key
	clientKey, err := rsa.GenerateKey(rand.Reader, 4096)
	if err != nil {
		return nil, fmt.Errorf("failed to generate client private key: %w", err)
	}

	serialNumber := newSerial()
	if serialNumber == nil {
		return nil, errors.New("failed to generate serial number")
	}

	// The client is named after the root, as it was before intermediates,
	// so header templates and rules that read the common name keep working.
	named := chain[len(chain)-1]
	clientSubject := pkix.Name{
		CommonName: req.Name + "." + named.Subject.CommonName,
	}
	if len(named.Subject.Organization) > 0 {
		clientSubject.Organization = named.Subject.Organization
	}
	if len(named.Subject.Country) > 0 {
		clientSubject.Country = named.Subject.Country
	}

	notBefore := time.Now()
	// An expired CA would give a certificate that ends before it starts.
	if !caCert.NotAfter.After(notBefore) {
		return nil, ErrIssuerExpired
	}
	notAfter := notBefore.AddDate(0, 0, req.ValidityDays)
	// A certificate cannot outlive the CA that signed it.
	if notAfter.After(caCert.NotAfter) {
		notAfter = caCert.NotAfter
	}

	// Create client certificate template
	clientTemplate := x509.Certificate{
		SerialNumber: serialNumber,
		Subject:      clientSubject,
		NotBefore:    notBefore,
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}

	// Sign client certificate with CA
	clientCertDER, err := x509.CreateCertificate(rand.Reader, &clientTemplate, caCert, &clientKey.PublicKey, caKey)
	if err != nil {
		return nil, fmt.Errorf("failed to create client certificate: %w", err)
	}

	// Encode client certificate to PEM
	clientCertPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: clientCertDER,
	})

	// Parse the client certificate for PKCS#12
	clientCert, err := x509.ParseCertificate(clientCertDER)
	if err != nil {
		return nil, fmt.Errorf("failed to parse client certificate: %w", err)
	}

	// Generate PKCS#12 (.p12) file. It carries the intermediate as well, so
	// the device can send it along with its own certificate.
	encoder := pkcs12.Modern
	if req.LegacyP12 {
		encoder = pkcs12.Legacy
	}
	p12Data, err := encoder.Encode(clientKey, clientCert, chain, req.P12Password)
	if err != nil {
		return nil, fmt.Errorf("failed to generate PKCS#12: %w", err)
	}

	// Build subject string for display
	subjectStr := fmt.Sprintf("CN=%s", clientSubject.CommonName)
	if len(clientSubject.Organization) > 0 {
		subjectStr += fmt.Sprintf(", O=%s", clientSubject.Organization[0])
	}
	if len(clientSubject.Country) > 0 {
		subjectStr += fmt.Sprintf(", C=%s", clientSubject.Country[0])
	}

	// Generate unique ID
	clientID := uuid.New().String()

	// No hint of the password is kept: any part of it stored next to the
	// bundle it protects makes the bundle easier to open.
	passwordHint := ""

	// Create client record
	client := &models.MTLSClient{
		ID:              clientID,
		Name:            req.Name,
		Cert:            string(clientCertPEM),
		P12:             p12Data,
		P12PasswordHint: passwordHint,
		Subject:         subjectStr,
		Serial:          serialNumber.String(),
		Expiry:          &notAfter,
		Revoked:         false,
		CAStatus:        CAStatusCurrent,
		CreatedAt:       time.Now(),
	}

	// Save to database. The private key is kept only inside the bundle,
	// which is encrypted with the bundle's password and removed when it is
	// downloaded or the certificate is revoked. The row is saved only while
	// the CA that signed it still signs clients: a rollover that landed
	// while the key was made would otherwise hand out a certificate of the
	// replaced CA as a current one.
	result, err := cg.db.Exec(`
		INSERT INTO mtls_clients (id, name, cert, key, p12, p12_password_hint, subject, serial, expiry, revoked, created_at)
		SELECT ?, ?, ?, '', ?, ?, ?, ?, ?, ?, ?
		WHERE EXISTS (SELECT 1 FROM mtls_config WHERE id = 1 AND ca_cert = ?)
	`, client.ID, client.Name, client.Cert, client.P12, client.P12PasswordHint, client.Subject, client.Serial, client.Expiry, 0, client.CreatedAt, caPEM)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrClientNameTaken
		}
		return nil, fmt.Errorf("failed to save client to database: %w", err)
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return nil, ErrCAChanged
	}

	return client, nil
}

// isUniqueViolation reports whether err is SQLite refusing a duplicate in a
// UNIQUE column.
func isUniqueViolation(err error) bool {
	return strings.Contains(err.Error(), "UNIQUE constraint failed")
}

// issuerKey names a certificate's issuer the way mtls_revoked keeps it.
func issuerKey(cert *x509.Certificate) string {
	return hex.EncodeToString(cert.RawIssuer)
}
