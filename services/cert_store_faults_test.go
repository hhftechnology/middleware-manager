package services

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/hhftechnology/middleware-manager/internal/testutil/faultdb"
	"github.com/hhftechnology/middleware-manager/models"
)

// TestCertStoreWriteFaults checks that a download or a folder move that the
// database cannot confirm reports a failure instead of claiming success.
func TestCertStoreWriteFaults(t *testing.T) {
	setup := func(t *testing.T) (*CertGenerator, *faultdb.Faults, string, string) {
		t.Helper()
		db := newTestDB(t)
		root := t.TempDir()
		cg := NewCertGenerator(db.DB)
		cg.SetCertsRoot(root)
		if _, err := cg.GenerateCA(models.CreateCARequest{CommonName: "Store CA"}, filepath.Join(root, "certs")); err != nil {
			t.Fatal(err)
		}
		client := issue(t, cg, "laptop")
		faulty, faults := faultdb.Wrap(t, db)
		broken := NewCertGenerator(faulty.DB)
		broken.SetCertsRoot(root)
		return broken, faults, client.ID, root
	}

	t.Run("download cannot begin", func(t *testing.T) {
		cg, faults, id, _ := setup(t)
		faults.FailBegin()
		if _, _, err := cg.TakeClientP12(id); err == nil {
			t.Error("TakeClientP12() succeeded without a transaction")
		}
	})

	t.Run("download not confirmed", func(t *testing.T) {
		cg, faults, id, _ := setup(t)
		faults.FailRowsAffected()
		if _, _, err := cg.TakeClientP12(id); !errors.Is(err, ErrClientDownloaded) {
			t.Errorf("TakeClientP12() error = %v, want ErrClientDownloaded", err)
		}
	})

	t.Run("folder move not confirmed", func(t *testing.T) {
		cg, faults, _, root := setup(t)
		faults.FailRowsAffected()
		if _, err := cg.UpdateCertsBasePath(context.Background(), filepath.Join(root, "moved")); err == nil {
			t.Error("UpdateCertsBasePath() succeeded though the database did not confirm the change")
		}
	})
}
