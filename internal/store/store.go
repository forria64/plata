// Package store owns the two SQLite tiers: the shared database at
// <data>/plata.db for platforms, programs, and the ROE cache, and one
// per-program engagement log database under <data>/logs/<platform>/.
// WAL mode, incremental writes, schema-versioned migrations. The store
// imports nothing internal: callers convert between these plain rows
// and their own domain types.
package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"

	_ "modernc.org/sqlite"
)

// handlePattern is the accepted program handle shape. Handles end up in
// URL paths and database file names, so anything with separators or dot
// components is rejected outright. The store re-checks what callers
// already validated: the filesystem boundary defends itself.
var handlePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// ValidateHandle reports whether the handle is safe as a path segment.
func ValidateHandle(handle string) bool {
	return handlePattern.MatchString(handle)
}

// Store opens and manages the two database tiers.
type Store struct {
	dataDir string
}

// New creates the store rooted at dataDir, creating the directory when
// missing. The mode is owner-only: the data tier holds engagement logs
// naming the targets that were touched, the same sensitivity class as
// the 0600 secrets file.
func New(dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("creating data dir: %w", err)
	}
	return &Store{dataDir: dataDir}, nil
}

// dsn builds the SQLite connection string with the pragmas every tier
// needs: immediate transactions, WAL journaling, a busy timeout so a
// concurrent reader never fails on a writer, and normalized sync.
func dsn(path string) string {
	return "file:" + path +
		"?_txlock=immediate&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)" +
		"&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"
}

// Dir returns the store's root data directory.
func (s *Store) Dir() string { return s.dataDir }

// OpenShared opens the shared database (platforms, programs, ROE
// cache), running its migrations first. Callers own Close.
func (s *Store) OpenShared(ctx context.Context) (*SharedDB, error) {
	path := filepath.Join(s.dataDir, "plata.db")
	db, err := openMigrated(ctx, path, sharedSchemaSQL, sharedSchemaVersion)
	if err != nil {
		return nil, err
	}
	return &SharedDB{db: db}, nil
}

// OpenLog opens one program's engagement log database, creating the
// platform directory when missing. An unsafe handle is a caller bug and
// fails loudly rather than mangling the path.
func (s *Store) OpenLog(ctx context.Context, platform, handle string) (*LogDB, error) {
	if !ValidateHandle(platform) || !ValidateHandle(handle) {
		return nil, fmt.Errorf("unsafe database path component %q / %q", platform, handle)
	}
	dir := filepath.Join(s.dataDir, "logs", platform)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("creating %s: %w", dir, err)
	}
	path := filepath.Join(dir, handle+".db")
	db, err := openMigrated(ctx, path, logSchemaSQL, logSchemaVersion)
	if err != nil {
		return nil, err
	}
	return &LogDB{db: db, mu: &sync.Mutex{}}, nil
}

// HasLog reports whether the program's log database file already
// exists on disk. It never creates anything: absence is the normal
// state for a program that has not been logged to yet.
func (s *Store) HasLog(platform, handle string) bool {
	if !ValidateHandle(platform) || !ValidateHandle(handle) {
		return false
	}
	path := filepath.Join(s.dataDir, "logs", platform, handle+".db")
	_, err := os.Stat(path)
	return err == nil
}

// DeleteLog removes one program's log database file (WAL and SHM
// sidecars included).
func (s *Store) DeleteLog(platform, handle string) error {
	if !ValidateHandle(platform) || !ValidateHandle(handle) {
		return fmt.Errorf("unsafe database path component %q / %q", platform, handle)
	}
	base := filepath.Join(s.dataDir, "logs", platform, handle+".db")
	for _, path := range []string{base, base + "-wal", base + "-shm"} {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("removing %s: %w", path, err)
		}
	}
	return nil
}

func openMigrated(ctx context.Context, path, schemaSQL string, version int) (*sql.DB, error) {
	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		return nil, fmt.Errorf("opening %s: %w", path, err)
	}
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("pinging %s: %w", path, err)
	}
	if err := migrate(ctx, db, schemaSQL, version); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrating %s: %w", path, err)
	}
	return db, nil
}

// SharedDB is the shared program-data cache database.
type SharedDB struct {
	db *sql.DB
}

// Close releases the handle.
func (d *SharedDB) Close() error {
	return d.db.Close()
}

// LogDB is one program's engagement log database.
type LogDB struct {
	db *sql.DB
	mu *sync.Mutex
}

// Close releases the handle.
func (d *LogDB) Close() error {
	return d.db.Close()
}
