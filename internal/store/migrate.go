package store

import (
	"context"
	"database/sql"
	"fmt"
)

// migrate applies the schema idempotently and stamps the version. A
// database written by a newer schema fails loudly instead of
// half-working. Columns added after the first release go through a new
// idempotent ALTER step introduced with that release: CREATE TABLE IF
// NOT EXISTS cannot add them to pre-existing databases.
func migrate(ctx context.Context, db *sql.DB, schemaSQL string, version int) error {
	if _, err := db.ExecContext(ctx, schemaSQL); err != nil {
		return fmt.Errorf("applying schema: %w", err)
	}

	var current int
	err := db.QueryRowContext(ctx,
		`SELECT version FROM schema_version`).Scan(&current)
	switch {
	case err == sql.ErrNoRows:
		if _, err := db.ExecContext(ctx,
			`INSERT INTO schema_version (version) VALUES (?)`, version); err != nil {
			return fmt.Errorf("stamping schema version: %w", err)
		}
	case err != nil:
		return fmt.Errorf("reading schema version: %w", err)
	case current > version:
		return fmt.Errorf("database schema version %d is newer than this build's %d",
			current, version)
	case current < version:
		if _, err := db.ExecContext(ctx,
			`UPDATE schema_version SET version = ?`, version); err != nil {
			return fmt.Errorf("stamping schema version: %w", err)
		}
	}
	return nil
}
