package services

import (
	"testing"

	"github.com/hhftechnology/middleware-manager/models"
)

func TestResealStoredKeysChangesThePassphrase(t *testing.T) {
	cg, db, _ := newCA(t, "old passphrase")
	// A rollover leaves a previous issuing key, so both columns are sealed.
	if _, err := cg.RolloverCA(models.RolloverCARequest{CreateCARequest: models.CreateCARequest{CommonName: "Next", ValidityDays: 30}, OverlapDays: 5}); err != nil {
		t.Fatalf("RolloverCA() error = %v", err)
	}
	before := mustQuery(t, db, `SELECT ca_key FROM mtls_config WHERE id = 1`)

	next := NewCertGenerator(db)
	next.SetCertsRoot(cg.certsRoot)
	next.SetKeyPassphrase([]byte("new passphrase"))
	if c, _ := next.GetConfig(); c.KeyProtection != KeyProtectionWrong {
		t.Fatalf("before re-encrypting, key protection = %q, want the new passphrase not to open it", c.KeyProtection)
	}

	// No previous passphrase, or none set at all: nothing to do.
	if n, err := next.ResealStoredKeys(nil); n != 0 || err != nil {
		t.Errorf("ResealStoredKeys(nil) = %d, %v", n, err)
	}
	if n, err := NewCertGenerator(db).ResealStoredKeys([]byte("old passphrase")); n != 0 || err != nil {
		t.Errorf("with no current passphrase = %d, %v", n, err)
	}
	// A previous passphrase that is wrong too is reported and changes nothing.
	if _, err := next.ResealStoredKeys([]byte("not it either")); err == nil {
		t.Error("a previous passphrase that opens nothing was accepted")
	}
	if mustQuery(t, db, `SELECT ca_key FROM mtls_config WHERE id = 1`) != before {
		t.Fatal("a failed re-encryption changed the stored key")
	}

	n, err := next.ResealStoredKeys([]byte("old passphrase"))
	if err != nil || n != 2 {
		t.Fatalf("ResealStoredKeys() = %d, %v; want both keys re-encrypted", n, err)
	}
	if c, _ := next.GetConfig(); c.KeyProtection != KeyProtectionEncrypted {
		t.Errorf("after re-encrypting, key protection = %q", c.KeyProtection)
	}
	issue(t, next, "after-the-change")

	// Running it again finds nothing left to do.
	if n, err := next.ResealStoredKeys([]byte("old passphrase")); n != 0 || err != nil {
		t.Errorf("a second run = %d, %v; want nothing done", n, err)
	}
	// The old passphrase no longer opens the keys.
	old := NewCertGenerator(db)
	old.SetKeyPassphrase([]byte("old passphrase"))
	if c, _ := old.GetConfig(); c.KeyProtection != KeyProtectionWrong {
		t.Errorf("the old passphrase still opens the keys: %q", c.KeyProtection)
	}
}

func TestResealLeavesPlainKeysToSealStoredKeys(t *testing.T) {
	_, db, _ := newCA(t, "")
	next := NewCertGenerator(db)
	next.SetKeyPassphrase([]byte("new passphrase"))
	if n, err := next.ResealStoredKeys([]byte("old passphrase")); n != 0 || err != nil {
		t.Errorf("ResealStoredKeys() on plain keys = %d, %v; want nothing done", n, err)
	}
}

func TestKeyProtectionIsRemembered(t *testing.T) {
	cg, db, _ := newCA(t, "a passphrase")
	stored := mustQuery(t, db, `SELECT ca_key FROM mtls_config WHERE id = 1`)
	if got := cg.keyProtection(stored); got != KeyProtectionEncrypted {
		t.Fatalf("keyProtection = %q", got)
	}
	if cg.protection.stored != stored || cg.protection.answer != KeyProtectionEncrypted {
		t.Fatal("the answer was not remembered")
	}
	// A remembered answer is reused without opening the key again.
	cg.protection.answer = "remembered"
	if got := cg.keyProtection(stored); got != "remembered" {
		t.Errorf("keyProtection = %q, want the remembered answer", got)
	}
	// A new passphrase drops it.
	cg.SetKeyPassphrase([]byte("another"))
	if got := cg.keyProtection(stored); got != KeyProtectionWrong {
		t.Errorf("after a new passphrase, keyProtection = %q", got)
	}
}
