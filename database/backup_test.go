package database

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hhftechnology/middleware-manager/internal/buildinfo"
)

// TestBackupBeforeMigrating covers the copy taken before this release's
// migrations run: it is the only way back to 4.x data if the upgrade turns out
// to be wrong, so it has to exist, hold the data, and not be taken twice.
func TestBackupBeforeMigrating(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "middleware.db")

	// A database created from nothing has nothing to back up.
	first, err := InitDB(dbPath)
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	if backups := listBackups(t, dir); len(backups) != 0 {
		t.Errorf("a fresh database was backed up: %v", backups)
	}

	// Data an upgrade must not lose.
	if _, err := first.Exec(
		`INSERT INTO middlewares (id, name, type, config) VALUES ('keep-me', 'Keep Me', 'rateLimit', '{"average":1}')`,
	); err != nil {
		t.Fatalf("insert: %v", err)
	}
	first.Close()

	// A start of a release this database has not been migrated for.
	if err := clearMigratedVersion(dbPath); err != nil {
		t.Fatalf("clear the recorded version: %v", err)
	}

	second, err := InitDB(dbPath)
	if err != nil {
		t.Fatalf("second InitDB: %v", err)
	}
	defer second.Close()

	backups := listBackups(t, dir)
	if len(backups) != 1 {
		t.Fatalf("backups = %v, want exactly one", backups)
	}
	if !strings.Contains(backups[0], buildinfo.Version) {
		t.Errorf("backup %q does not name the release it was taken for", backups[0])
	}

	// The copy is a working database holding the row. It is opened from
	// somewhere else, because opening a database writes beside it and this
	// test is counting the files in that directory.
	restorePath := filepath.Join(t.TempDir(), "restored.db")
	copyFile(t, filepath.Join(dir, backups[0]), restorePath)

	restored, err := InitDB(restorePath)
	if err != nil {
		t.Fatalf("the backup does not open as a database: %v", err)
	}
	defer restored.Close()

	var name string
	if err := restored.QueryRow(`SELECT name FROM middlewares WHERE id = 'keep-me'`).Scan(&name); err != nil {
		t.Fatalf("the backup does not hold the row that was there before the migration: %v", err)
	}
	if name != "Keep Me" {
		t.Errorf("restored name = %q, want %q", name, "Keep Me")
	}

	// A restart of the same release does not copy it again.
	second.Close()
	third, err := InitDB(dbPath)
	if err != nil {
		t.Fatalf("third InitDB: %v", err)
	}
	defer third.Close()

	if after := listBackups(t, dir); len(after) != 1 {
		t.Errorf("a restart on the same release took another backup: %v", after)
	}
}

// TestBackupPathFor covers the name, which an operator reads in a directory
// listing to tell which release a copy came from.
func TestBackupPathFor(t *testing.T) {
	got := backupPathFor("/data/middleware.db", "5.0.0", mustTime(t, "2026-12-12T03:04:05Z"))
	want := "/data/middleware.db.backup-5.0.0-20261212T030405Z"
	if got != want {
		t.Errorf("backupPathFor() = %q, want %q", got, want)
	}
}

// TestQuoteSQLiteString covers the literal the backup statement is built with:
// a path holding a quote must stay one literal rather than ending it early.
func TestQuoteSQLiteString(t *testing.T) {
	tests := map[string]string{
		"/data/middleware.db": "'/data/middleware.db'",
		"/data/it's here/db":  "'/data/it''s here/db'",
		"'; SELECT 1--":       "'''; SELECT 1--'",
	}
	for in, want := range tests {
		if got := quoteSQLiteString(in); got != want {
			t.Errorf("quoteSQLiteString(%q) = %q, want %q", in, got, want)
		}
	}
}

// mustTime parses a timestamp a test wrote itself.
func mustTime(t *testing.T, value string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		t.Fatalf("parse %q: %v", value, err)
	}
	return parsed
}

// copyFile copies one file, for a test that wants the bytes somewhere else.
func copyFile(t *testing.T, from, to string) {
	t.Helper()
	data, err := os.ReadFile(from)
	if err != nil {
		t.Fatalf("read %s: %v", from, err)
	}
	if err := os.WriteFile(to, data, 0o600); err != nil {
		t.Fatalf("write %s: %v", to, err)
	}
}

// listBackups names the backup files beside a database.
func listBackups(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	var backups []string
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".backup-") {
			backups = append(backups, entry.Name())
		}
	}
	return backups
}

// writeLineage gives a database a backup lineage, as a first start does
// before its backup.
func writeLineage(t *testing.T, path string) {
	t.Helper()
	raw, err := sql.Open("sqlite3", sqliteDSN(path))
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := ensureLineage(raw); err != nil {
		t.Fatal(err)
	}
}

// lineageOf reads a database's backup lineage.
func lineageOf(t *testing.T, path string) string {
	t.Helper()
	raw, err := sql.Open("sqlite3", sqliteDSN(path))
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	var lineage string
	if err := raw.QueryRow("SELECT value FROM "+schemaMetaTable+" WHERE key = ?", lineageKey).Scan(&lineage); err != nil {
		t.Fatal(err)
	}
	return lineage
}

// clearMigratedVersion makes a database look like one an earlier release left
// behind, which is the state an upgrade starts from.
func clearMigratedVersion(dbPath string) error {
	db, err := InitDB(dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.Exec("DELETE FROM "+schemaMetaTable+" WHERE key = ?", appVersionKey)
	return err
}

// TestBackupBeforeMigrating_KeepsTheFirstCopy covers a release that crashed
// after taking its backup and before recording that it had migrated: the next
// start must keep the copy of the pre-upgrade data, not replace it.
func TestBackupBeforeMigrating_KeepsTheFirstCopy(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "older.db")
	writeOlderDatabase(t, dbPath, "")
	// The first start wrote the lineage, then took its copy.
	writeLineage(t, dbPath)
	earlier := backupPathFor(dbPath, buildinfo.Version, mustTime(t, "2026-01-02T03:04:05Z"))
	first, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(earlier, first, 0o600); err != nil {
		t.Fatal(err)
	}

	db, err := InitDB(dbPath)
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	if backups := listBackups(t, dir); len(backups) != 1 || backups[0] != filepath.Base(earlier) {
		t.Errorf("backups = %v, want only %s", backups, filepath.Base(earlier))
	}
	if got, _ := os.ReadFile(earlier); !bytes.Equal(got, first) {
		t.Error("the first copy was overwritten")
	}
}

// TestBackupBeforeMigrating_SkipsUnusableCopies covers files that only look
// like this release's backup: a copy cut short and a link to some other
// file. Neither is a way back, so a new backup is taken, the odd files are
// left alone, and no scratch file is left behind.
func TestBackupBeforeMigrating_SkipsUnusableCopies(t *testing.T) {
	for _, tc := range []struct {
		name  string
		place func(t *testing.T, path string)
	}{
		{"a copy cut short", func(t *testing.T, path string) {
			if err := os.WriteFile(path, []byte("SQLite format 3\x00 cut"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"a link", func(t *testing.T, path string) {
			target := filepath.Join(t.TempDir(), "elsewhere.db")
			writeOlderDatabase(t, target, "")
			if err := os.Symlink(target, path); err != nil {
				t.Fatal(err)
			}
		}},
		{"another healthy database", func(t *testing.T, path string) {
			writeOlderDatabase(t, path, "")
		}},
		{"another database with a lineage of its own", func(t *testing.T, path string) {
			writeOlderDatabase(t, path, "")
			writeLineage(t, path)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			dbPath := filepath.Join(dir, "older.db")
			writeOlderDatabase(t, dbPath, "")
			odd := backupPathFor(dbPath, buildinfo.Version, mustTime(t, "2026-01-02T03:04:05Z"))
			tc.place(t, odd)

			db, err := InitDB(dbPath)
			if err != nil {
				t.Fatalf("InitDB: %v", err)
			}
			defer db.Close()

			backups := listBackups(t, dir)
			if len(backups) != 2 {
				t.Fatalf("backups = %v, want the odd file and a new backup", backups)
			}
			for _, name := range backups {
				if strings.Contains(name, ".partial-") {
					t.Errorf("a scratch file was left behind: %s", name)
				}
				if name != filepath.Base(odd) {
					if err := checkBackup(filepath.Join(dir, name), lineageOf(t, dbPath)); err != nil {
						t.Errorf("the new backup %s does not check out: %v", name, err)
					}
				}
			}
		})
	}
}

// TestBackupBeforeMigrating_Failures covers the cases where no copy can be
// taken: each must stop the upgrade with ErrBackupFailed rather than migrate
// a database there is no way back from.
func TestBackupBeforeMigrating_Failures(t *testing.T) {
	dir := t.TempDir()
	notADir := filepath.Join(dir, "a-file")
	if err := os.WriteFile(notADir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name   string
		dbPath string
		closed bool
	}{
		{name: "the database file cannot be looked at", dbPath: filepath.Join(notADir, "db.sqlite")},
		{name: "the database cannot be read", dbPath: filepath.Join(dir, "a-file"), closed: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := newTestDB(t)
			if tc.closed {
				_ = db.Close()
			} else {
				t.Cleanup(func() { _ = db.Close() })
			}
			path, err := backupBeforeMigrating(db.DB, tc.dbPath, "9.9.9")
			if !errors.Is(err, ErrBackupFailed) {
				t.Fatalf("err = %v, want ErrBackupFailed", err)
			}
			if path != "" {
				t.Errorf("path = %q, want none", path)
			}
		})
	}
}

// TestBackupBeforeMigrating_OnlyItsOwnNames covers a healthy copy of this
// very database at a name this service does not write, such as a scratch
// copy or one named by hand: it is not taken for the backup, so a backup is
// taken under a proper name.
func TestBackupBeforeMigrating_OnlyItsOwnNames(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "older.db")
	writeOlderDatabase(t, dbPath, "")
	writeLineage(t, dbPath)
	misnamed := dbPath + ".backup-" + buildinfo.Version + "-copy"
	copyFile(t, dbPath, misnamed)

	db, err := InitDB(dbPath)
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()

	backups := listBackups(t, dir)
	if len(backups) != 2 {
		t.Fatalf("backups = %v, want the misnamed copy and a new backup", backups)
	}
	for _, name := range backups {
		if name == filepath.Base(misnamed) {
			continue
		}
		stamp := strings.TrimPrefix(name, filepath.Base(dbPath)+".backup-"+buildinfo.Version+"-")
		if !backupStamp.MatchString(stamp) {
			t.Errorf("the new backup %s is not named as backupPathFor names one", name)
		}
	}
}

// TestEnsureLineageIsWrittenOnce covers the lineage: the same database keeps
// the same one, and a backup carries it.
func TestEnsureLineageIsWrittenOnce(t *testing.T) {
	db := newTestDB(t)
	t.Cleanup(func() { _ = db.Close() })
	first, err := ensureLineage(db.DB)
	if err != nil || len(first) != 32 {
		t.Fatalf("ensureLineage() = %q, %v", first, err)
	}
	second, err := ensureLineage(db.DB)
	if err != nil || second != first {
		t.Fatalf("second ensureLineage() = %q, %v; want %q", second, err, first)
	}
	if err := writeBackup(db.DB, filepath.Join(t.TempDir(), "copy.db"), "another-lineage"); err == nil {
		t.Error("a backup was accepted under a lineage it does not carry")
	}
	_ = db.Close()
	if _, err := ensureLineage(db.DB); err == nil {
		t.Error("ensureLineage() on a closed database = nil error")
	}
}
