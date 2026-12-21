package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// openRaw opens a database file without applying migrations, so backup and
// restore never change a schema they only copy.
func openRaw(path string, readOnly bool) (*sql.DB, error) {
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(10000)")
	if readOnly {
		q.Set("mode", "ro")
	}
	db, err := sql.Open("sqlite", dsn(path, q))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func integrity(ctx context.Context, db *sql.DB) error {
	var res string
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&res); err != nil {
		return err
	}
	if res != "ok" {
		return fmt.Errorf("integrity check failed: %s", res)
	}
	return nil
}

// Backup writes a consistent copy of the database at src to dest while a
// server may be writing to it. VACUUM INTO reads one snapshot, so the copy
// never mixes pages from before and after a commit the way copying the file
// (and its WAL) by hand can. dest must not exist; it is created with mode 0600.
func Backup(ctx context.Context, src, dest string) error {
	if _, err := os.Stat(src); err != nil {
		return fmt.Errorf("database %s: %w", src, err)
	}
	if _, err := os.Lstat(dest); err == nil {
		return fmt.Errorf("%s already exists; backups are never overwritten", dest)
	}
	db, err := openRaw(src, true)
	if err != nil {
		return err
	}
	defer db.Close()
	tmp := dest + ".partial"
	os.Remove(tmp)
	if _, err := db.ExecContext(ctx, "VACUUM INTO "+quoteSQL(tmp)); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("copy database: %w", err)
	}
	if err := verifyBackup(ctx, tmp); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := syncFile(tmp); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dest); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func quoteSQL(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// verifyBackup opens a backup read-only and checks that it is intact and not
// from a newer server.
func verifyBackup(ctx context.Context, path string) error {
	db, err := openRaw(path, true)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := integrity(ctx, db); err != nil {
		return err
	}
	var v sql.NullInt64
	if err := db.QueryRowContext(ctx, "SELECT MAX(version) FROM schema_migrations").Scan(&v); err != nil {
		return fmt.Errorf("not a Recapito database: %w", err)
	}
	if int(v.Int64) > SchemaVersion() {
		return fmt.Errorf("backup schema version %d is newer than this server supports (%d); restore it with the newer version", v.Int64, SchemaVersion())
	}
	return nil
}

func syncFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

// Restore replaces the database at dbPath with the backup at backup. The
// server must be stopped. The database being replaced is never deleted: it
// and its -wal and -shm files are renamed with a ".pre-restore-<time>" suffix,
// whose name Restore returns, so a wrong restore can be undone by renaming
// them back.
func Restore(ctx context.Context, backup, dbPath string, now time.Time) (movedAside string, err error) {
	if err := verifyBackup(ctx, backup); err != nil {
		return "", fmt.Errorf("backup %s: %w", backup, err)
	}
	if same, _ := sameFile(backup, dbPath); same {
		return "", errors.New("the backup is the live database file")
	}
	stage := dbPath + ".restore-tmp"
	if err := copyFile(backup, stage); err != nil {
		os.Remove(stage)
		return "", err
	}
	suffix := ".pre-restore-" + now.UTC().Format("20060102T150405Z")
	for _, ext := range []string{"", "-wal", "-shm"} {
		if _, statErr := os.Lstat(dbPath + ext); statErr != nil {
			continue
		}
		if err := os.Rename(dbPath+ext, dbPath+suffix+ext); err != nil {
			os.Remove(stage)
			return "", err
		}
		if ext == "" {
			movedAside = dbPath + suffix
		}
	}
	if err := os.Rename(stage, dbPath); err != nil {
		os.Remove(stage)
		return movedAside, err
	}
	return movedAside, nil
}

func sameFile(a, b string) (bool, error) {
	ai, err := os.Stat(a)
	if err != nil {
		return false, err
	}
	bi, err := os.Stat(b)
	if err != nil {
		return false, err
	}
	return os.SameFile(ai, bi), nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
