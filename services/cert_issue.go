package services

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"log/slog"
	"math/big"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	"github.com/hhftechnology/middleware-manager/models"
	"software.sslmate.com/src/go-pkcs12"
)

// GenerateCA creates a new Certificate Authority
func (cg *CertGenerator) GenerateCA(req models.CreateCARequest, basePath string) (*models.MTLSConfig, error) {
	// Checked before the key is generated, so a refused path costs nothing
	// and nothing about it is stored.
	basePath, err := cg.certsDir(basePath)
	if err != nil {
		return nil, err
	}

	// Set defaults
	if req.ValidityDays <= 0 {
		req.ValidityDays = 1825 // 5 years
	}

	// Generate RSA 4096-bit private key
	privateKey, err := rsa.GenerateKey(rand.Reader, 4096)
	if err != nil {
		return nil, fmt.Errorf("failed to generate private key: %w", err)
	}

	// Generate serial number
	serialNumber, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, fmt.Errorf("failed to generate serial number: %w", err)
	}

	// Build subject
	subject := pkix.Name{
		CommonName: req.CommonName,
	}
	if req.Organization != "" {
		subject.Organization = []string{req.Organization}
	}
	if req.Country != "" {
		subject.Country = []string{req.Country}
	}

	notBefore := time.Now()
	notAfter := notBefore.AddDate(0, 0, req.ValidityDays)

	// Create CA certificate template
	caTemplate := x509.Certificate{
		SerialNumber:          serialNumber,
		Subject:               subject,
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
	}

	// Self-sign the CA certificate
	caCertDER, err := x509.CreateCertificate(rand.Reader, &caTemplate, &caTemplate, &privateKey.PublicKey, privateKey)
	if err != nil {
		return nil, fmt.Errorf("failed to create CA certificate: %w", err)
	}

	// Encode certificate to PEM
	caCertPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: caCertDER,
	})

	// Encode private key to PEM
	caKeyPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(privateKey),
	})

	// Build subject string for display
	subjectStr := fmt.Sprintf("CN=%s", req.CommonName)
	if req.Organization != "" {
		subjectStr += fmt.Sprintf(", O=%s", req.Organization)
	}
	if req.Country != "" {
		subjectStr += fmt.Sprintf(", C=%s", req.Country)
	}

	// The CA file is named after its content, so a new CA gives Traefik a new
	// path and a running Traefik loads it; see caFileName.
	certPath := filepath.Join(basePath, "ca", caFileName(caCertPEM))

	// Create mTLS config
	config := &models.MTLSConfig{
		ID:            1,
		Enabled:       false,
		CACert:        string(caCertPEM),
		CAKey:         string(caKeyPEM),
		CACertPath:    certPath,
		CASubject:     subjectStr,
		CAExpiry:      &notAfter,
		CertsBasePath: basePath,
		HasCA:         true,
		CreatedAt:     time.Now(),
		UpdatedAt:     time.Now(),
	}

	// Save to database
	_, err = cg.db.Exec(`
		UPDATE mtls_config SET
			ca_cert = ?,
			ca_key = ?,
			ca_cert_path = ?,
			ca_subject = ?,
			ca_expiry = ?,
			certs_base_path = ?,
			updated_at = ?
		WHERE id = 1
	`, config.CACert, config.CAKey, config.CACertPath, config.CASubject, config.CAExpiry, config.CertsBasePath, config.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("failed to save CA to database: %w", err)
	}

	// Write CA certificate to filesystem for Traefik
	if err := cg.WriteCACertToFilesystem(basePath, caCertPEM); err != nil {
		slog.Warn("the mTLS CA certificate could not be written for Traefik; it is kept in the database, so check that the certificates folder is writable and save the mTLS settings again", "error", err)
		// Don't fail - cert is in database, user can manually extract
	}

	return config, nil
}

// GenerateClientCert creates a new client certificate signed by the CA
func (cg *CertGenerator) GenerateClientCert(req models.CreateClientRequest) (*models.MTLSClient, error) {
	// Set defaults
	if req.ValidityDays <= 0 {
		req.ValidityDays = 730 // 2 years
	}

	// Get CA from database
	var caCertPEM, caKeyPEM, caSubject string
	err := cg.db.QueryRow(`
		SELECT ca_cert, ca_key, ca_subject FROM mtls_config WHERE id = 1
	`).Scan(&caCertPEM, &caKeyPEM, &caSubject)
	if err != nil {
		return nil, fmt.Errorf("failed to get CA from database: %w", err)
	}

	if caCertPEM == "" || caKeyPEM == "" {
		return nil, fmt.Errorf("CA not configured - please create a CA first")
	}

	// Parse CA certificate
	caCertBlock, _ := pem.Decode([]byte(caCertPEM))
	if caCertBlock == nil {
		return nil, fmt.Errorf("failed to decode CA certificate PEM")
	}
	caCert, err := x509.ParseCertificate(caCertBlock.Bytes)
	if err != nil {
		return nil, fmt.Errorf("failed to parse CA certificate: %w", err)
	}

	// Parse CA private key
	caKeyBlock, _ := pem.Decode([]byte(caKeyPEM))
	if caKeyBlock == nil {
		return nil, fmt.Errorf("failed to decode CA private key PEM")
	}
	caKey, err := x509.ParsePKCS1PrivateKey(caKeyBlock.Bytes)
	if err != nil {
		return nil, fmt.Errorf("failed to parse CA private key: %w", err)
	}

	// Generate client private key
	clientKey, err := rsa.GenerateKey(rand.Reader, 4096)
	if err != nil {
		return nil, fmt.Errorf("failed to generate client private key: %w", err)
	}

	// Generate serial number
	serialNumber, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, fmt.Errorf("failed to generate serial number: %w", err)
	}

	// Build client subject based on CA subject but with client name
	clientSubject := pkix.Name{
		CommonName: req.Name + "." + caCert.Subject.CommonName,
	}
	if len(caCert.Subject.Organization) > 0 {
		clientSubject.Organization = caCert.Subject.Organization
	}
	if len(caCert.Subject.Country) > 0 {
		clientSubject.Country = caCert.Subject.Country
	}

	notBefore := time.Now()
	notAfter := notBefore.AddDate(0, 0, req.ValidityDays)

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

	// Encode client private key to PEM
	clientKeyPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(clientKey),
	})

	// Parse the client certificate for PKCS#12
	clientCert, err := x509.ParseCertificate(clientCertDER)
	if err != nil {
		return nil, fmt.Errorf("failed to parse client certificate: %w", err)
	}

	// Generate PKCS#12 (.p12) file
	encoder := pkcs12.Modern
	if req.LegacyP12 {
		encoder = pkcs12.Legacy
	}
	p12Data, err := encoder.Encode(clientKey, clientCert, []*x509.Certificate{caCert}, req.P12Password)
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

	// Create password hint (first and last character)
	passwordHint := ""
	if len(req.P12Password) >= 2 {
		passwordHint = string(req.P12Password[0]) + "***" + string(req.P12Password[len(req.P12Password)-1])
	}

	// Create client record
	client := &models.MTLSClient{
		ID:              clientID,
		Name:            req.Name,
		Cert:            string(clientCertPEM),
		Key:             string(clientKeyPEM),
		P12:             p12Data,
		P12PasswordHint: passwordHint,
		Subject:         subjectStr,
		Expiry:          &notAfter,
		Revoked:         false,
		CreatedAt:       time.Now(),
	}

	// Save to database
	_, err = cg.db.Exec(`
		INSERT INTO mtls_clients (id, name, cert, key, p12, p12_password_hint, subject, expiry, revoked, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, client.ID, client.Name, client.Cert, client.Key, client.P12, client.P12PasswordHint, client.Subject, client.Expiry, 0, client.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("failed to save client to database: %w", err)
	}

	return client, nil
}
