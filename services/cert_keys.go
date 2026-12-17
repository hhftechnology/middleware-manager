package services

import (
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"strconv"
)

// The CA private keys are kept in the database. With a passphrase set
// (MTLS_CA_KEY_PASSPHRASE or MTLS_CA_KEY_PASSPHRASE_FILE) each key is sealed
// with AES-256-GCM under a key derived from the passphrase with
// PBKDF2-SHA256, so a copy of the database or of a backup does not hand over
// the CA. The sealed form is a PEM block of its own type, with the salt,
// nonce and iteration count in its headers.
const (
	sealedKeyBlockType = "MIDDLEWARE MANAGER ENCRYPTED KEY"
	sealedKeyCipher    = "AES-256-GCM"
	sealedKeyKDF       = "PBKDF2-SHA256"
	// sealedKeyIterations follows OWASP's 2023 figure for PBKDF2-SHA256.
	sealedKeyIterations = 600000
	// A stored key's iteration count and salt are read from the database
	// before anything is checked, so they are held to these bounds: a value
	// from a damaged or altered row cannot make an unlock take hours, or
	// weaken the derivation far below what this release writes.
	minSealedKeyIterations = 100000
	maxSealedKeyIterations = 10000000
	minSealedKeySalt       = 16
	maxSealedKeySalt       = 64
	// sealedKeyContext binds a sealed key to its purpose.
	sealedKeyContext = "middleware-manager mTLS CA key"
)

// ErrCAKeyLocked reports a CA key that is encrypted while no passphrase is
// set, so nothing can be signed with it.
var ErrCAKeyLocked = errors.New("the CA private key is encrypted and no passphrase is set; set MTLS_CA_KEY_PASSPHRASE or MTLS_CA_KEY_PASSPHRASE_FILE to the passphrase it was encrypted with and restart")

// ErrCAKeyPassphraseUnreadable reports a passphrase file that is configured
// but could not be read. No CA key is stored while it lasts: a key written
// now would be plain PEM, which the operator asked not to have.
var ErrCAKeyPassphraseUnreadable = errors.New("the file named in MTLS_CA_KEY_PASSPHRASE_FILE could not be read, so no CA key is stored until it can be; fix the file and restart")

// ErrCAKeyPassphrase reports a passphrase that does not open the CA key.
var ErrCAKeyPassphrase = errors.New("the CA private key could not be decrypted: the passphrase in MTLS_CA_KEY_PASSPHRASE or MTLS_CA_KEY_PASSPHRASE_FILE is not the one it was encrypted with")

// Key protection states, as the API reports them.
const (
	KeyProtectionNone        = ""            // no CA
	KeyProtectionEncrypted   = "encrypted"   // sealed, and the passphrase opens it
	KeyProtectionUnencrypted = "unencrypted" // plain PEM, no passphrase set
	KeyProtectionLocked      = "locked"      // sealed, and no passphrase is set
	KeyProtectionWrong       = "wrong_passphrase"
)

// SetKeyPassphrase sets the passphrase that seals the CA private keys. Empty
// keeps them as plain PEM, as earlier releases did.
func (cg *CertGenerator) SetKeyPassphrase(passphrase []byte) {
	cg.passphrase = append([]byte(nil), passphrase...)
	cg.forgetKeyProtection()
}

// RequireKeyPassphrase says a passphrase was configured but could not be
// read. Until a passphrase is set, no new CA key is stored.
func (cg *CertGenerator) RequireKeyPassphrase() {
	cg.passphraseRequired = true
}

func isSealedKey(stored string) bool {
	block, _ := pem.Decode([]byte(stored))
	return block != nil && block.Type == sealedKeyBlockType
}

// sealKey seals a PEM private key with the passphrase, or returns it as it is
// when no passphrase is set. With a passphrase configured that could not be
// read, it refuses rather than store the key in plain.
func (cg *CertGenerator) sealKey(keyPEM []byte) (string, error) {
	if len(cg.passphrase) == 0 {
		if cg.passphraseRequired {
			return "", ErrCAKeyPassphraseUnreadable
		}
		return string(keyPEM), nil
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("failed to generate a salt: %w", err)
	}
	aead, err := keyCipher(cg.passphrase, salt, sealedKeyIterations)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("failed to generate a nonce: %w", err)
	}
	sealed := aead.Seal(nil, nonce, keyPEM, []byte(sealedKeyContext))
	return string(pem.EncodeToMemory(&pem.Block{
		Type: sealedKeyBlockType,
		Headers: map[string]string{
			"Cipher":     sealedKeyCipher,
			"KDF":        sealedKeyKDF,
			"Iterations": strconv.Itoa(sealedKeyIterations),
			"Salt":       hex.EncodeToString(salt),
			"Nonce":      hex.EncodeToString(nonce),
		},
		Bytes: sealed,
	})), nil
}

// openKey returns the PEM private key a stored value holds, opening a sealed
// one with the passphrase.
func (cg *CertGenerator) openKey(stored string) ([]byte, error) {
	block, _ := pem.Decode([]byte(stored))
	if block == nil {
		return nil, errors.New("the stored CA private key is not PEM")
	}
	if block.Type != sealedKeyBlockType {
		return []byte(stored), nil
	}
	if len(cg.passphrase) == 0 {
		return nil, ErrCAKeyLocked
	}
	if block.Headers["Cipher"] != sealedKeyCipher || block.Headers["KDF"] != sealedKeyKDF {
		return nil, fmt.Errorf("the stored CA private key uses %s with %s, which this release cannot open", block.Headers["Cipher"], block.Headers["KDF"])
	}
	iterations, err := strconv.Atoi(block.Headers["Iterations"])
	if err != nil || iterations < minSealedKeyIterations || iterations > maxSealedKeyIterations {
		return nil, errors.New("the stored CA private key has no valid iteration count")
	}
	salt, err := hex.DecodeString(block.Headers["Salt"])
	if err != nil || len(salt) < minSealedKeySalt || len(salt) > maxSealedKeySalt {
		return nil, errors.New("the stored CA private key has no valid salt")
	}
	nonce, err := hex.DecodeString(block.Headers["Nonce"])
	if err != nil {
		return nil, errors.New("the stored CA private key has no valid nonce")
	}
	aead, err := keyCipher(cg.passphrase, salt, iterations)
	if err != nil {
		return nil, err
	}
	if len(nonce) != aead.NonceSize() {
		return nil, errors.New("the stored CA private key has no valid nonce")
	}
	plain, err := aead.Open(nil, nonce, block.Bytes, []byte(sealedKeyContext))
	if err != nil {
		return nil, ErrCAKeyPassphrase
	}
	return plain, nil
}

func keyCipher(passphrase, salt []byte, iterations int) (cipher.AEAD, error) {
	key, err := pbkdf2.Key(sha256.New, string(passphrase), salt, iterations, 32)
	if err != nil {
		return nil, fmt.Errorf("failed to derive the key encryption key: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("failed to set up the key cipher: %w", err)
	}
	return cipher.NewGCM(block)
}

// loadSigner opens a stored CA key and parses it.
func (cg *CertGenerator) loadSigner(stored string) (crypto.Signer, error) {
	if stored == "" {
		return nil, errors.New("CA not configured - please create a CA first")
	}
	keyPEM, err := cg.openKey(stored)
	if err != nil {
		return nil, err
	}
	return parsePrivateKeyPEM(keyPEM)
}

// parsePrivateKeyPEM reads a PKCS#1 RSA, SEC 1 EC or PKCS#8 private key.
func parsePrivateKeyPEM(keyPEM []byte) (crypto.Signer, error) {
	block, _ := pem.Decode(keyPEM)
	if block == nil {
		return nil, errors.New("failed to decode CA private key PEM")
	}
	switch block.Type {
	case "RSA PRIVATE KEY":
		key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("failed to parse CA private key: %w", err)
		}
		return key, nil
	case "EC PRIVATE KEY":
		key, err := x509.ParseECPrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("failed to parse CA private key: %w", err)
		}
		return key, nil
	case "PRIVATE KEY":
		key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("failed to parse CA private key: %w", err)
		}
		switch k := key.(type) {
		case *rsa.PrivateKey:
			return k, nil
		case *ecdsa.PrivateKey:
			return k, nil
		case ed25519.PrivateKey:
			return k, nil
		}
		return nil, fmt.Errorf("the CA private key is a %T, which cannot sign certificates", key)
	}
	return nil, fmt.Errorf("the CA private key is a %s block, which this release cannot read", block.Type)
}

// keyProtection reports how a stored CA key is kept.
func (cg *CertGenerator) keyProtection(stored string) string {
	if stored == "" {
		return KeyProtectionNone
	}
	if !isSealedKey(stored) {
		return KeyProtectionUnencrypted
	}
	if len(cg.passphrase) == 0 {
		return KeyProtectionLocked
	}
	cg.protection.mu.Lock()
	defer cg.protection.mu.Unlock()
	if cg.protection.answer != "" && cg.protection.stored == stored {
		return cg.protection.answer
	}
	answer := KeyProtectionEncrypted
	if _, err := cg.openKey(stored); err != nil {
		answer = KeyProtectionWrong
	}
	cg.protection.stored, cg.protection.answer = stored, answer
	return answer
}

// forgetKeyProtection drops the remembered keyProtection answer, after the
// passphrase changes.
func (cg *CertGenerator) forgetKeyProtection() {
	cg.protection.mu.Lock()
	cg.protection.stored, cg.protection.answer = "", ""
	cg.protection.mu.Unlock()
}

// SealStoredKeys encrypts every CA private key still kept as plain PEM, once
// a passphrase is set. It runs at start, so an existing install only has to
// set the passphrase and restart. With no passphrase it does nothing.
func (cg *CertGenerator) SealStoredKeys() (int, error) {
	if len(cg.passphrase) == 0 {
		return 0, nil
	}
	sealed := 0
	for _, column := range []string{"ca_key", "previous_ca_key"} {
		var stored string
		// column is one of the fixed names above.
		if err := cg.db.QueryRow(`SELECT ` + column + ` FROM mtls_config WHERE id = 1`).Scan(&stored); err != nil {
			return sealed, fmt.Errorf("failed to read %s: %w", column, err)
		}
		if stored == "" || isSealedKey(stored) {
			continue
		}
		if _, err := parsePrivateKeyPEM([]byte(stored)); err != nil {
			return sealed, fmt.Errorf("the stored %s is not a private key, so it was left as it is: %w", column, err)
		}
		value, err := cg.sealKey([]byte(stored))
		if err != nil {
			return sealed, err
		}
		// Matched on the old value, so a key replaced meanwhile is not
		// overwritten with a sealed copy of the one before it.
		result, err := cg.db.Exec(`UPDATE mtls_config SET `+column+` = ? WHERE id = 1 AND `+column+` = ?`, value, stored)
		if err != nil {
			return sealed, fmt.Errorf("failed to save the encrypted %s: %w", column, err)
		}
		if n, _ := result.RowsAffected(); n == 1 {
			sealed++
		}
	}
	return sealed, nil
}

// ResealStoredKeys re-encrypts the CA private keys that were sealed with the
// previous passphrase under the current one, so the passphrase can be changed
// without the keys being stored plain on the way: set the new passphrase,
// give the old one as MTLS_CA_KEY_PASSPHRASE_PREVIOUS, restart once, then
// remove the old one. A key the current passphrase already opens is left as
// it is, so running it again does nothing. It returns how many keys it
// re-encrypted.
func (cg *CertGenerator) ResealStoredKeys(previous []byte) (int, error) {
	if len(cg.passphrase) == 0 || len(previous) == 0 {
		return 0, nil
	}
	old := &CertGenerator{passphrase: previous}
	resealed := 0
	for _, column := range []string{"ca_key", "previous_ca_key"} {
		var stored string
		// column is one of the fixed names above.
		if err := cg.db.QueryRow(`SELECT ` + column + ` FROM mtls_config WHERE id = 1`).Scan(&stored); err != nil {
			return resealed, fmt.Errorf("failed to read %s: %w", column, err)
		}
		if stored == "" || !isSealedKey(stored) {
			continue
		}
		if _, err := cg.openKey(stored); err == nil {
			continue
		}
		plain, err := old.openKey(stored)
		if err != nil {
			return resealed, fmt.Errorf("the stored %s opens with neither the current nor the previous passphrase: %w", column, err)
		}
		value, err := cg.sealKey(plain)
		if err != nil {
			return resealed, err
		}
		// Matched on the old value, as in SealStoredKeys.
		result, err := cg.db.Exec(`UPDATE mtls_config SET `+column+` = ? WHERE id = 1 AND `+column+` = ?`, value, stored)
		if err != nil {
			return resealed, fmt.Errorf("failed to save the re-encrypted %s: %w", column, err)
		}
		if n, _ := result.RowsAffected(); n == 1 {
			resealed++
		}
	}
	if resealed > 0 {
		cg.forgetKeyProtection()
	}
	return resealed, nil
}
