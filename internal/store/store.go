// Package store owns the shared SQLite database at <data>/plata.db for
// platforms, programs, and the ROE cache. WAL mode, incremental
// writes, schema-versioned migrations. The store imports nothing
// internal: callers convert between these plain rows and their own
// domain types.
package store

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// Store opens and manages the shared database.
type Store struct {
	dataDir string
}

// New creates the store rooted at dataDir, creating the directory when
// missing. The mode is owner-only, the same sensitivity class as the
// 0600 secrets file.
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
	return "file:" + (&url.URL{Path: path}).EscapedPath() +
		"?_txlock=immediate&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)" +
		"&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"
}

// OpenShared opens the shared database (platforms, programs, ROE
// cache), running its migrations first. Callers own Close.
func (s *Store) OpenShared(ctx context.Context) (*SharedDB, error) {
	path := filepath.Join(s.dataDir, "plata.db")
	db, err := openMigrated(ctx, path, sharedSchemaSQL, sharedSchemaVersion,
		schemaUpgrade{version: 2, apply: dropLegacyROEColumns},
		schemaUpgrade{version: 3, apply: backfillProgramBatches},
		schemaUpgrade{version: 4, apply: rebuildTablesWithForeignKeys})
	if err != nil {
		return nil, err
	}
	return &SharedDB{db: db}, nil
}

func openMigrated(
	ctx context.Context, path, schemaSQL string, version int, upgrades ...schemaUpgrade,
) (*sql.DB, error) {
	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		return nil, fmt.Errorf("opening %s: %w", path, err)
	}
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("pinging %s: %w", path, err)
	}
	if err := migrate(ctx, db, schemaSQL, version, upgrades...); err != nil {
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
