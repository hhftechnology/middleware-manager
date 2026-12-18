package services

import (
	"errors"
	"sync"
	"testing"

	"github.com/hhftechnology/middleware-manager/models"
)

// TestTakeClientP12HandsTheBundleOutOnce covers the one-time download: the
// first take gets the bundle, the stored bundle and key are gone after it,
// the client reads as downloaded, and every later take is refused.
func TestTakeClientP12HandsTheBundleOutOnce(t *testing.T) {
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)
	root := t.TempDir()
	cg.SetCertsRoot(root)
	if _, err := cg.GenerateCA(models.CreateCARequest{CommonName: "Once CA"}, root); err != nil {
		t.Fatalf("GenerateCA() error = %v", err)
	}
	client, err := cg.GenerateClientCert(models.CreateClientRequest{Name: "once", P12Password: "password123-long"})
	if err != nil {
		t.Fatalf("GenerateClientCert() error = %v", err)
	}
	if got, _ := cg.GetClient(client.ID); got.Downloaded {
		t.Fatal("a new client reads as downloaded")
	}

	p12, name, err := cg.TakeClientP12(client.ID)
	if err != nil || len(p12) == 0 || name != "once" {
		t.Fatalf("first take = %d bytes, %q, %v; want the bundle", len(p12), name, err)
	}

	var stored []byte
	var key string
	if err := db.QueryRow(`SELECT p12, key FROM mtls_clients WHERE id = ?`, client.ID).Scan(&stored, &key); err != nil {
		t.Fatalf("reading the client row: %v", err)
	}
	if stored != nil || key != "" {
		t.Errorf("after the download the row still holds %d bundle bytes and a %d-byte key", len(stored), len(key))
	}

	got, err := cg.GetClient(client.ID)
	if err != nil || !got.Downloaded {
		t.Errorf("GetClient() after the download = %+v, %v; want downloaded", got, err)
	}
	list, err := cg.GetClients()
	if err != nil || len(list) != 1 || !list[0].Downloaded {
		t.Errorf("GetClients() after the download = %+v, %v; want one downloaded client", list, err)
	}

	if again, _, err := cg.TakeClientP12(client.ID); !errors.Is(err, ErrClientDownloaded) || again != nil {
		t.Errorf("second take = %d bytes, %v; want ErrClientDownloaded", len(again), err)
	}
}

// TestTakeClientP12RacingTakesGetOneBundle starts several takes at once: only
// one of them may leave with the private key.
func TestTakeClientP12RacingTakesGetOneBundle(t *testing.T) {
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)
	root := t.TempDir()
	cg.SetCertsRoot(root)
	if _, err := cg.GenerateCA(models.CreateCARequest{CommonName: "Race CA"}, root); err != nil {
		t.Fatalf("GenerateCA() error = %v", err)
	}
	client, err := cg.GenerateClientCert(models.CreateClientRequest{Name: "race", P12Password: "password123-long"})
	if err != nil {
		t.Fatalf("GenerateClientCert() error = %v", err)
	}

	const takers = 8
	var wg sync.WaitGroup
	var mu sync.Mutex
	got, refused := 0, 0
	for i := 0; i < takers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p12, _, err := cg.TakeClientP12(client.ID)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil && len(p12) > 0:
				got++
			case errors.Is(err, ErrClientDownloaded):
				refused++
			default:
				t.Errorf("take = %d bytes, %v", len(p12), err)
			}
		}()
	}
	wg.Wait()
	if got != 1 || refused != takers-1 {
		t.Errorf("bundles handed out = %d, refused = %d; want 1 and %d", got, refused, takers-1)
	}
}
