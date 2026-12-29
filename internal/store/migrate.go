package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// schemaUpgrade is one versioned schema change that runs when a
// database predates the target schema version.
type schemaUpgrade struct {
	version int
	apply   func(context.Context, *sql.Tx) error
}

// migrate applies the schema idempotently, runs any pending versioned
// upgrades, and stamps the version. Schema creation, upgrades, and the
// version stamp share one transaction. A database written by a newer
// schema fails loudly instead of half-working. Columns added or dropped
// after the first release go through a new idempotent upgrade step
// introduced with that release: CREATE TABLE IF NOT EXISTS cannot
// change pre-existing tables.
func migrate(
	ctx context.Context, db *sql.DB, schemaSQL string, version int, upgrades ...schemaUpgrade,
) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning schema migration: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, schemaSQL); err != nil {
		return fmt.Errorf("applying schema: %w", err)
	}

	var current int
	err = tx.QueryRowContext(ctx,
		`SELECT version FROM schema_version ORDER BY rowid LIMIT 1`).Scan(&current)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		current = 0
	case err != nil:
		return fmt.Errorf("reading schema version: %w", err)
	case current > version:
		return fmt.Errorf("database schema version %d is newer than this build's %d",
			current, version)
	}
	if current >= version {
		return tx.Commit()
	}
	if current > 0 {
		for _, upgrade := range upgrades {
			if upgrade.version <= current || upgrade.version > version {
				continue
			}
			if err := upgrade.apply(ctx, tx); err != nil {
				return fmt.Errorf("upgrading schema to version %d: %w", upgrade.version, err)
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM schema_version`); err != nil {
		return fmt.Errorf("resetting schema version: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO schema_version (version) VALUES (?)`, version); err != nil {
		return fmt.Errorf("stamping schema version: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing schema migration: %w", err)
	}
	return nil
}
