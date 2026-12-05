// Package store is SubFusion's SQLite persistence layer.
//
// One database file holds all persistent state. Writes are short transactions;
// network I/O, subprocess validation and generation never run inside a
// transaction. Content that must be replaced atomically (current configuration
// plus provider documents) is written through ReplaceCurrentConfig in one
// transaction, so readers only ever observe complete generations. This process
// serializes every write under one lock (see DB.lockWriter), so a read-then-write
// transaction never races another writer's SQLite lock upgrade; reads keep using
// the connection pool concurrently.
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

var (
	// ErrNotFound reports a missing row.
	ErrNotFound = errors.New("store: not found")
	// ErrInvalid reports a value that violates storage or domain invariants.
	ErrInvalid = errors.New("store: invalid value")
	// ErrContentTooLarge reports content above the documented storage limit.
	ErrContentTooLarge = errors.New("store: content too large")
	// ErrReferenced reports that a row is still referenced by a profile.
	ErrReferenced = errors.New("store: referenced by profile")
	// ErrSchemaTooNew reports a database migrated by a newer binary.
	ErrSchemaTooNew = errors.New("store: database schema is newer than supported")
)

// Documented content limits from docs/design/storage.md. Fetch-cache and
// source bodies are bounded by the dynamic fetch_max_body_bytes setting and are
// enforced by the fetching layer; these are the fixed persisted limits.
const (
	MaxConfigBytes     = 20 << 20
	MaxProviderBytes   = 10 << 20
	MaxRulesetBytes    = 20 << 20
	MaxDefinitionBytes = 10 << 20
)

// DB owns the process-wide SQLite handle.
type DB struct {
	db   *sql.DB
	path string
	now  func() time.Time

	// writeMu serializes this process's database writes; see lockWriter.
	writeMu sync.Mutex
}

// Open opens (creating if necessary) the SQLite database at path and applies
// the documented connection pragmas. Call Migrate before using the database.
func Open(path string) (*DB, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("%w: database path must not be empty", ErrInvalid)
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("store: resolve database path %q: %w", path, err)
	}
	if err := os.MkdirAll(filepath.Dir(absPath), 0o700); err != nil {
		return nil, fmt.Errorf("store: create data directory for %q: %w", absPath, err)
	}

	pragmas := url.Values{}
	for _, p := range []string{
		"journal_mode(WAL)",
		"foreign_keys(1)",
		"busy_timeout(5000)",
		"synchronous(NORMAL)",
	} {
		pragmas.Add("_pragma", p)
	}
	dsn := (&url.URL{Scheme: "file", Path: absPath, RawQuery: pragmas.Encode()}).String()

	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: open %q: %w", absPath, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(ctx); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("store: connect %q: %w", absPath, err)
	}
	// The database holds tokens, source headers and subscription credentials;
	// keep it readable by the service account only.
	if err := os.Chmod(absPath, 0o600); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("store: restrict permissions of %q: %w", absPath, err)
	}
	return &DB{db: sqlDB, path: absPath, now: time.Now}, nil
}

// Close releases the SQLite handle.
func (db *DB) Close() error {
	if err := db.db.Close(); err != nil {
		return fmt.Errorf("store: close database: %w", err)
	}
	return nil
}

// Path returns the absolute database path (useful for diagnostics).
func (db *DB) Path() string { return db.path }

// lockWriter takes the process-wide write lock and returns its release.
//
// SQLite admits one writer at a time. A deferred transaction that reads and then
// writes cannot be promoted while another write is in flight or has committed
// since its read snapshot: the promotion fails immediately with
// SQLITE_BUSY/SQLITE_BUSY_SNAPSHOT, and the busy handler cannot wait that case
// out without deadlocking two snapshots. Holding one process-wide lock across
// every write makes that overlap impossible: write transactions take it before
// BEGIN and release it after COMMIT/ROLLBACK, single-statement writes take it
// for their one statement. Every write path must use this lock; reads must not,
// so readers keep using the connection pool concurrently. The lock does not
// replace SQLite's locking: an external process sharing the file can still
// report SQLITE_BUSY, which busy_timeout bounds.
func (db *DB) lockWriter() func() {
	db.writeMu.Lock()
	return db.writeMu.Unlock
}

// migration is one embedded, forward-only schema migration.
type migration struct {
	version int
	name    string
	sql     string
}

// Migrate creates the migration bookkeeping table and applies every embedded
// migration that is not applied yet, each in its own transaction. A database
// migrated by a newer binary is rejected instead of being modified.
func (db *DB) Migrate(ctx context.Context) error {
	unlock := db.lockWriter()
	defer unlock()
	if _, err := db.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY,
		applied_at TEXT NOT NULL
	)`); err != nil {
		return fmt.Errorf("store: create schema_migrations: %w", err)
	}
	migrations, err := loadMigrations()
	if err != nil {
		return err
	}
	applied, err := db.appliedVersions(ctx)
	if err != nil {
		return err
	}
	if len(migrations) == 0 {
		return fmt.Errorf("%w: no embedded migrations", ErrInvalid)
	}
	if len(applied) > 0 {
		maxApplied := 0
		for v := range applied {
			if v > maxApplied {
				maxApplied = v
			}
		}
		if maxApplied > migrations[len(migrations)-1].version {
			return fmt.Errorf("%w: database version %d, latest supported %d", ErrSchemaTooNew, maxApplied, migrations[len(migrations)-1].version)
		}
	}
	for _, m := range migrations {
		if applied[m.version] {
			continue
		}
		tx, err := db.db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("store: begin migration %04d: %w", m.version, err)
		}
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			tx.Rollback()
			return fmt.Errorf("store: apply migration %04d (%s): %w", m.version, m.name, err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO schema_migrations(version, applied_at) VALUES(?, ?)`,
			m.version, formatTime(db.nowUTC()),
		); err != nil {
			tx.Rollback()
			return fmt.Errorf("store: record migration %04d: %w", m.version, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("store: commit migration %04d: %w", m.version, err)
		}
	}
	return nil
}

func (db *DB) appliedVersions(ctx context.Context) (map[int]bool, error) {
	rows, err := db.db.QueryContext(ctx, `SELECT version FROM schema_migrations`)
	if err != nil {
		return nil, fmt.Errorf("store: read schema_migrations: %w", err)
	}
	defer rows.Close()
	applied := make(map[int]bool)
	for rows.Next() {
		var version int
		if err := rows.Scan(&version); err != nil {
			return nil, fmt.Errorf("store: scan schema_migrations: %w", err)
		}
		applied[version] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: read schema_migrations: %w", err)
	}
	return applied, nil
}

// loadMigrations reads and validates the embedded migration sequence.
func loadMigrations() ([]migration, error) {
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		return nil, fmt.Errorf("store: read embedded migrations: %w", err)
	}
	var migrations []migration
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		prefix, _, ok := strings.Cut(entry.Name(), "_")
		if !ok {
			return nil, fmt.Errorf("store: migration file %q must start with a version", entry.Name())
		}
		version, err := strconv.Atoi(prefix)
		if err != nil || version < 1 {
			return nil, fmt.Errorf("store: migration file %q has invalid version prefix", entry.Name())
		}
		data, err := migrationsFS.ReadFile("migrations/" + entry.Name())
		if err != nil {
			return nil, fmt.Errorf("store: read migration %q: %w", entry.Name(), err)
		}
		migrations = append(migrations, migration{version: version, name: entry.Name(), sql: string(data)})
	}
	sort.Slice(migrations, func(i, j int) bool { return migrations[i].version < migrations[j].version })
	for i, m := range migrations {
		if m.version != i+1 {
			return nil, fmt.Errorf("store: migration versions must be contiguous starting at 1 (got %d at position %d)", m.version, i)
		}
	}
	return migrations, nil
}

func (db *DB) nowUTC() time.Time { return db.now().UTC() }

// formatTime renders the storage timestamp form: UTC RFC 3339.
func formatTime(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func parseTime(s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("store: parse timestamp %q: %w", s, err)
	}
	return t, nil
}

// boolInt maps a Go bool to the documented 0/1 storage form.
func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// notFound builds a contextual ErrNotFound.
func notFound(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrNotFound, fmt.Sprintf(format, args...))
}

// maxBytes validates a persisted content limit without truncating content.
func maxBytes(what string, content []byte, limit int) error {
	if len(content) > limit {
		return fmt.Errorf("%w: %s is %d bytes, limit %d", ErrContentTooLarge, what, len(content), limit)
	}
	return nil
}
