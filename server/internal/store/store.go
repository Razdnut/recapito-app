// Package store is Recapito's SQLite persistence layer.
package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"embed"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"modernc.org/sqlite" // registers the "sqlite" driver; pure Go, so no cgo in the multi-arch image
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// Errors returned for expected conditions.
var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("conflict")
	ErrInvalid  = errors.New("invalid")
	ErrLowSpace = errors.New("low free space")
)

// Store wraps one SQLite database.
type Store struct {
	db   *sql.DB
	path string
	now  func() time.Time
	busy time.Duration
}

// Option configures Open.
type Option func(*Store)

// WithBusyTimeout sets how long a write waits for a lock before failing (default 5 s).
func WithBusyTimeout(d time.Duration) Option { return func(s *Store) { s.busy = d } }

// WithClock replaces the wall clock, for tests.
func WithClock(now func() time.Time) Option { return func(s *Store) { s.now = now } }

// Open opens (creating if needed) the database at path and applies migrations.
func Open(path string, opts ...Option) (*Store, error) {
	s := &Store{path: path, now: func() time.Time { return time.Now().UTC() }, busy: 5 * time.Second}
	for _, o := range opts {
		o(s)
	}
	// synchronous=FULL makes a committed message survive a crash or power loss,
	// which "saved before answering" depends on. A single connection serializes
	// this process's writers instead of surfacing SQLITE_BUSY from deferred transaction upgrades.
	q := url.Values{}
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "synchronous(FULL)")
	q.Add("_pragma", fmt.Sprintf("busy_timeout(%d)", s.busy.Milliseconds()))
	q.Add("_pragma", "foreign_keys(ON)")
	db, err := sql.Open("sqlite", dsn(path, q))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s.db = db
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// pathEscaper protects the three characters SQLite's URI parser treats as
// structure, so a configured file path is always used literally.
var pathEscaper = strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23")

func dsn(path string, q url.Values) string {
	return "file:" + pathEscaper.Replace(path) + "?" + q.Encode()
}

// IsUnavailable reports whether err means storage cannot take the write right
// now (full disk, read-only, locked past the timeout, I/O failure), which
// callers answer with a retryable 503.
func IsUnavailable(err error) bool {
	var se *sqlite.Error
	if !errors.As(err, &se) {
		return false
	}
	switch se.Code() & 0xff {
	case 5, 6, 8, 10, 13, 14: // BUSY, LOCKED, READONLY, IOERR, FULL, CANTOPEN
		return true
	}
	return false
}

// IsFull reports whether err means that the volume has no room for the write.
func IsFull(err error) bool {
	var se *sqlite.Error
	return errors.As(err, &se) && se.Code()&0xff == 13
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// CheckWritable reports whether the database can take a write now: its write
// lock can be taken before ctx ends, and its volume has at least reserve bytes
// free (ErrLowSpace otherwise). Nothing is written.
func (s *Store) CheckWritable(ctx context.Context, reserve int64) error {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	// The pool has one connection, so this waits for the server's own writes
	// and only a lock held by another process can make BEGIN IMMEDIATE fail.
	// The driver ends its busy wait when ctx ends, before the busy timeout.
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	if _, err := conn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK"); err != nil {
		// A connection left inside the transaction would keep the write lock
		// from every later write, so it is closed instead of reused.
		conn.Raw(func(any) error { return driver.ErrBadConn })
		return err
	}
	free, known, err := availableBytes(filepath.Dir(s.path))
	if err != nil {
		return err
	}
	if known && free < reserve {
		return fmt.Errorf("%w: %d bytes available, %d needed", ErrLowSpace, free, reserve)
	}
	return nil
}

func (s *Store) ms(t time.Time) int64  { return t.UnixMilli() }
func (s *Store) at(ms int64) time.Time { return time.UnixMilli(ms).UTC() }
func (s *Store) nowMS() int64          { return s.now().UnixMilli() }
func nullTime(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := time.UnixMilli(v.Int64).UTC()
	return &t
}

type migration struct {
	version int
	name    string
	sql     string
}

func loadMigrations() ([]migration, error) {
	entries, err := migrationFiles.ReadDir("migrations")
	if err != nil {
		return nil, err
	}
	var out []migration
	for _, e := range entries {
		name := e.Name()
		numStr, _, ok := strings.Cut(strings.TrimSuffix(name, ".sql"), "_")
		n, err := strconv.Atoi(numStr)
		if !ok || err != nil {
			return nil, fmt.Errorf("bad migration file name %q", name)
		}
		body, err := migrationFiles.ReadFile("migrations/" + name)
		if err != nil {
			return nil, err
		}
		out = append(out, migration{version: n, name: name, sql: string(body)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].version < out[j].version })
	for i, m := range out {
		if m.version != i+1 {
			return nil, fmt.Errorf("migrations must be numbered 1..n without gaps; found %d at position %d", m.version, i+1)
		}
	}
	return out, nil
}

// SchemaVersion is the number of migrations this binary knows.
func SchemaVersion() int {
	ms, err := loadMigrations()
	if err != nil {
		return -1
	}
	return len(ms)
}

func (s *Store) migrate() error {
	migs, err := loadMigrations()
	if err != nil {
		return err
	}
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at INTEGER NOT NULL)`); err != nil {
		return err
	}
	var current sql.NullInt64
	if err := s.db.QueryRow("SELECT MAX(version) FROM schema_migrations").Scan(&current); err != nil {
		return err
	}
	// A database written by a newer binary may hold tables this one misreads;
	// refusing to start is safer than guessing.
	if int(current.Int64) > len(migs) {
		return fmt.Errorf("database schema version %d is newer than this server supports (%d)", current.Int64, len(migs))
	}
	for _, m := range migs {
		if m.version <= int(current.Int64) {
			continue
		}
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(m.sql); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %s: %w", m.name, err)
		}
		if _, err := tx.Exec("INSERT INTO schema_migrations(version, name, applied_at) VALUES (?,?,?)", m.version, m.name, s.nowMS()); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// AppliedMigrations returns the recorded migration versions in order.
func (s *Store) AppliedMigrations(ctx context.Context) ([]int, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT version FROM schema_migrations ORDER BY version")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
