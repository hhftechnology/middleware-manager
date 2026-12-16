package database

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// schemaMetaTable records what this database has already been migrated for.
const schemaMetaTable = "schema_meta"

// appVersionKey is the row of schemaMetaTable holding the release whose
// migrations have run against this database.
const appVersionKey = "app_version"

// lineageKey is the row of schemaMetaTable naming this database's line of
// backups. It is written once, before the first backup, so every backup taken
// from this database carries it, and a file that does not is not one of them.
const lineageKey = "backup_lineage"

// ErrBackupFailed is returned when a pre-migration backup could not be taken.
// It is not advisory: a migration that cannot be rolled back is not run.
var ErrBackupFailed = errors.New("the database could not be backed up before migrating")

// backupBeforeMigrating copies the database aside before this release's
// migrations touch it, and returns the path of the copy, or an empty string
// when there was nothing to back up.
//
// A backup is taken once per release. The database records which release it
// was last migrated for, so a restart does not fill the volume with copies,
// and an upgrade does not proceed without one.
//
// The copy is made with VACUUM INTO rather than by copying the file, because
// the database runs in write-ahead-logging mode: the file on disk is not a
// complete database on its own, and a copy of it alone can be missing
// everything committed since the last checkpoint. VACUUM INTO asks SQLite for
// a consistent snapshot in one file.
//
// Nothing is backed up for a database being created from nothing: there is no
// data to lose, and the backup would be an empty schema.
func backupBeforeMigrating(db *sql.DB, dbPath, version string) (string, error) {
	if alreadyMigrated(db, version) {
		return "", nil
	}

	if _, err := os.Stat(dbPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", fmt.Errorf("%w: %w", ErrBackupFailed, err)
	}

	// Opening a database creates the file, so its existence and size say
	// nothing about whether it holds anything. What matters is whether there
	// are tables in it: a database with none is one this process has just
	// created, and a copy of it would be an empty schema.
	if empty, err := hasNoTables(db); err != nil {
		return "", fmt.Errorf("%w: %w", ErrBackupFailed, err)
	} else if empty {
		return "", nil
	}

	lineage, err := ensureLineage(db)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrBackupFailed, err)
	}

	if existing, found, err := existingBackup(dbPath, version, lineage); err != nil {
		return "", fmt.Errorf("%w: %w", ErrBackupFailed, err)
	} else if found {
		// A previous start of this release already took one. Taking another
		// now would overwrite the copy of the pre-upgrade data with a copy of
		// data this release has already written.
		slog.Debug("the database was already backed up for this release", "version", version, "file", existing)
		return existing, nil
	}

	backupPath := backupPathFor(dbPath, version, time.Now().UTC())
	if err := writeBackup(db, backupPath, lineage); err != nil {
		return "", fmt.Errorf("%w: %w", ErrBackupFailed, err)
	}

	slog.Info("the database was backed up before upgrading it", "file", backupPath, "version", version)
	return backupPath, nil
}

// hasNoTables reports whether the database holds no tables of its own.
func hasNoTables(db *sql.DB) (bool, error) {
	var tables int
	query := "SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'"
	if err := db.QueryRow(query).Scan(&tables); err != nil {
		return false, fmt.Errorf("failed to count the tables in the database: %w", err)
	}
	return tables == 0, nil
}

// alreadyMigrated reports whether this database has been migrated for the
// given release.
//
// A missing table or row means no: an older release never wrote one, and that
// is exactly the case a backup is for. The table is not created here; the
// only row written before the backup is the lineage, by ensureLineage.
func alreadyMigrated(db *sql.DB, version string) bool {
	var stored string
	query := fmt.Sprintf("SELECT value FROM %s WHERE key = ?", schemaMetaTable)
	if err := db.QueryRow(query, appVersionKey).Scan(&stored); err != nil {
		return false
	}
	return stored == version
}

// recordMigratedVersion notes which release's migrations this database has
// been through, so the next start does not back it up again.
func recordMigratedVersion(db *sql.DB, version string) error {
	create := fmt.Sprintf(
		"CREATE TABLE IF NOT EXISTS %s (key TEXT PRIMARY KEY, value TEXT NOT NULL)",
		schemaMetaTable,
	)
	if _, err := db.Exec(create); err != nil {
		return fmt.Errorf("failed to create the %s table: %w", schemaMetaTable, err)
	}

	upsert := fmt.Sprintf(
		"INSERT INTO %s (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value",
		schemaMetaTable,
	)
	if _, err := db.Exec(upsert, appVersionKey, version); err != nil {
		return fmt.Errorf("failed to record the migrated version: %w", err)
	}
	return nil
}

// backupPathFor names a backup beside the database it was taken from.
func backupPathFor(dbPath, version string, when time.Time) string {
	return fmt.Sprintf("%s.backup-%s-%s", dbPath, version, when.Format("20060102T150405Z"))
}

// ensureLineage returns this database's backup lineage, writing a new one the
// first time. It is the one change made to a database before its backup is
// taken: a single row in a table earlier releases do not read, so a backup
// restored under an earlier release works as it did. It is what ties a backup
// to the database it was taken from, so another database's file put at a
// backup's name is never taken for the way back.
func ensureLineage(db *sql.DB) (string, error) {
	create := fmt.Sprintf(
		"CREATE TABLE IF NOT EXISTS %s (key TEXT PRIMARY KEY, value TEXT NOT NULL)",
		schemaMetaTable,
	)
	if _, err := db.Exec(create); err != nil {
		return "", fmt.Errorf("failed to create the %s table: %w", schemaMetaTable, err)
	}
	var lineage string
	query := fmt.Sprintf("SELECT value FROM %s WHERE key = ?", schemaMetaTable)
	switch err := db.QueryRow(query, lineageKey).Scan(&lineage); {
	case err == nil && lineage != "":
		return lineage, nil
	case err != nil && !errors.Is(err, sql.ErrNoRows):
		return "", fmt.Errorf("failed to read the backup lineage: %w", err)
	}
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return "", fmt.Errorf("failed to make a backup lineage: %w", err)
	}
	lineage = hex.EncodeToString(random)
	upsert := fmt.Sprintf(
		"INSERT INTO %s (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value",
		schemaMetaTable,
	)
	if _, err := db.Exec(upsert, lineageKey, lineage); err != nil {
		return "", fmt.Errorf("failed to record the backup lineage: %w", err)
	}
	return lineage, nil
}

// backupStamp is the time part of a backup's name, as backupPathFor writes it.
var backupStamp = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z$`)

// existingBackup reports whether a backup for this release, taken from this
// database, is already there.
func existingBackup(dbPath, version, lineage string) (string, bool, error) {
	dir := filepath.Dir(dbPath)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", false, err
	}

	prefix := filepath.Base(dbPath) + ".backup-" + version + "-"
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), prefix) {
			continue
		}
		candidate := filepath.Join(dir, entry.Name())
		if !backupStamp.MatchString(strings.TrimPrefix(entry.Name(), prefix)) {
			// A scratch copy, or a file named by hand, is not one this
			// service wrote under its final name.
			slog.Warn("a file named like a backup of this release is not one, so it is not used", "file", candidate)
			continue
		}
		if err := checkBackup(candidate, lineage); err != nil {
			// A link, a folder, a copy cut short or another database is
			// not a rollback image. It is left where it is, for the
			// operator to look at, and a new backup is taken.
			slog.Warn("a file named like a backup of this release is not a usable backup, so a new one is taken", "file", candidate, "error", err)
			continue
		}
		return candidate, true, nil
	}
	return "", false, nil
}

// writeBackup takes the snapshot under a name no backup search matches,
// checks it, and only then gives it its final name, so a backup that was
// cut short is never taken for a complete one.
func writeBackup(db *sql.DB, backupPath, lineage string) error {
	scratch := fmt.Sprintf("%s.partial-%d", backupPath, time.Now().UnixNano())
	if _, err := db.Exec(fmt.Sprintf("VACUUM INTO %s", quoteSQLiteString(scratch))); err != nil {
		_ = os.Remove(scratch)
		return err
	}
	if err := checkBackup(scratch, lineage); err != nil {
		_ = os.Remove(scratch)
		return fmt.Errorf("the new backup did not check out: %w", err)
	}
	if err := os.Rename(scratch, backupPath); err != nil {
		_ = os.Remove(scratch)
		return err
	}
	return nil
}

// checkBackup reports why a file is not a usable backup of the database with
// this lineage: it is not a plain file, it does not open as a database,
// SQLite's own check finds damage, it holds no tables, or it was taken from
// another database. It reads the file as immutable, so the check leaves no
// journal files beside the backup.
func checkBackup(path, lineage string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("it is not a plain file (%s)", info.Mode().Type())
	}
	u := url.URL{Scheme: "file", Opaque: (&url.URL{Path: path}).EscapedPath(), RawQuery: "mode=ro&immutable=1"}
	backup, err := sql.Open("sqlite3", u.String())
	if err != nil {
		return err
	}
	defer backup.Close()
	var result string
	if err := backup.QueryRow("PRAGMA quick_check").Scan(&result); err != nil {
		return fmt.Errorf("it does not read as a database: %w", err)
	}
	if result != "ok" {
		return fmt.Errorf("the database check found damage: %s", result)
	}
	if empty, err := hasNoTables(backup); err != nil {
		return err
	} else if empty {
		return errors.New("it holds no tables")
	}
	var got string
	query := fmt.Sprintf("SELECT value FROM %s WHERE key = ?", schemaMetaTable)
	if err := backup.QueryRow(query, lineageKey).Scan(&got); err != nil || got != lineage {
		return errors.New("it was not taken from this database")
	}
	return nil
}

// quoteSQLiteString renders a string literal for a statement that cannot take
// a bound parameter.
//
// VACUUM INTO takes an expression, and the driver will not bind a parameter
// there, so the path is written into the statement. The path comes from this
// process's own configuration rather than from a request, and doubling the
// quotes is what keeps it a single literal regardless.
func quoteSQLiteString(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}
