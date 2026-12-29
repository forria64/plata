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
	apply   func(context.Context, *sql.DB) error
}

// migrate applies the schema idempotently, runs any pending versioned
// upgrades, and stamps the version. A database written by a newer
// schema fails loudly instead of half-working. Columns added or dropped
// after the first release go through a new idempotent upgrade step
// introduced with that release: CREATE TABLE IF NOT EXISTS cannot
// change pre-existing tables.
func migrate(
	ctx context.Context, db *sql.DB, schemaSQL string, version int, upgrades ...schemaUpgrade,
) error {
	if _, err := db.ExecContext(ctx, schemaSQL); err != nil {
		return fmt.Errorf("applying schema: %w", err)
	}

	var current int
	err := db.QueryRowContext(ctx,
		`SELECT version FROM schema_version`).Scan(&current)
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
		return nil
	}
	for _, upgrade := range upgrades {
		if upgrade.version <= current || upgrade.version > version {
			continue
		}
		if err := upgrade.apply(ctx, db); err != nil {
			return fmt.Errorf("upgrading schema to version %d: %w", upgrade.version, err)
		}
	}
	if current == 0 {
		if _, err := db.ExecContext(ctx,
			`INSERT INTO schema_version (version) VALUES (?)`, version); err != nil {
			return fmt.Errorf("stamping schema version: %w", err)
		}
		return nil
	}
	if _, err := db.ExecContext(ctx,
		`UPDATE schema_version SET version = ?`, version); err != nil {
		return fmt.Errorf("stamping schema version: %w", err)
	}
	return nil
}
