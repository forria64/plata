package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// UpsertPlatform writes the platform registration row. Wiring calls it
// at startup so the programs foreign key is satisfiable before any
// fetch and list_platforms can enumerate the configured set.
func (d *SharedDB) UpsertPlatform(ctx context.Context, name string, enabled bool) error {
	_, err := d.db.ExecContext(ctx,
		`INSERT INTO platforms (name, enabled) VALUES (?, ?)
		 ON CONFLICT (name) DO UPDATE SET enabled = excluded.enabled`,
		name, boolToInt(enabled))
	return wrap("upsert platform", err)
}

// ReplacePrograms swaps the platform's cached program batch and its
// batch timestamp in one transaction: a partially-applied refresh is
// structurally impossible, so the staleness check reads a single value.
func (d *SharedDB) ReplacePrograms(
	ctx context.Context, platform string, rows []ProgramRow, fetchedAt string,
) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return wrap("replace programs", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM programs WHERE platform = ?`, platform); err != nil {
		return wrap("replace programs", err)
	}
	for _, row := range rows {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO programs (platform, handle, name, submission_state,
			                       offers_bounties, currency, started_accepting_at,
			                       extra_json, fetched_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			platform, row.Handle, row.Name, row.SubmissionState,
			boolToInt(row.OffersBounties), row.Currency,
			row.StartedAcceptingAt, row.ExtraJSON, fetchedAt); err != nil {
			return wrap("replace programs", err)
		}
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO program_batches (platform, fetched_at) VALUES (?, ?)
		 ON CONFLICT (platform) DO UPDATE SET fetched_at = excluded.fetched_at`,
		platform, fetchedAt); err != nil {
		return wrap("replace programs", err)
	}
	return wrap("replace programs", tx.Commit())
}

// ListPrograms returns the platform's cached rows in handle order.
func (d *SharedDB) ListPrograms(ctx context.Context, platform string) ([]ProgramRow, error) {
	rows, err := d.db.QueryContext(ctx,
		`SELECT platform, handle, name, submission_state, offers_bounties,
		        currency, started_accepting_at, extra_json
		 FROM programs WHERE platform = ? ORDER BY handle`, platform)
	if err != nil {
		return nil, wrap("list programs", err)
	}
	defer rows.Close()

	var out []ProgramRow
	for rows.Next() {
		row, scanErr := scanProgramRow(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, row)
	}
	return out, wrap("iterate programs", rows.Err())
}

// ProgramBatchFetch returns the platform's last batch timestamp, empty
// when no batch has been stored.
func (d *SharedDB) ProgramBatchFetch(ctx context.Context, platform string) (string, error) {
	var fetchedAt sql.NullString
	err := d.db.QueryRowContext(ctx,
		`SELECT fetched_at FROM program_batches WHERE platform = ?`, platform).
		Scan(&fetchedAt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", nil
	case err != nil:
		return "", wrap("read program batch", err)
	}
	return fetchedAt.String, nil
}

// dropLegacyROEColumns is the version 1 to version 2 schema upgrade:
// it removes the retired hacktivity_json column from pre-existing
// caches so new inserts match the current schema.
func dropLegacyROEColumns(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `PRAGMA table_info(roe_cache)`)
	if err != nil {
		return fmt.Errorf("inspecting roe_cache: %w", err)
	}
	found := false
	for rows.Next() {
		var cid, notNull, pk int
		var name, columnType string
		var defaultValue sql.NullString
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &pk); err != nil {
			_ = rows.Close()
			return fmt.Errorf("inspecting roe_cache: %w", err)
		}
		if name == "hacktivity_json" {
			found = true
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("inspecting roe_cache: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("inspecting roe_cache: %w", err)
	}
	if !found {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `ALTER TABLE roe_cache DROP COLUMN hacktivity_json`); err != nil {
		return fmt.Errorf("dropping legacy hacktivity column: %w", err)
	}
	return nil
}

func backfillProgramBatches(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO program_batches (platform, fetched_at)
		 SELECT platform, MIN(fetched_at) FROM programs WHERE true
		 GROUP BY platform ON CONFLICT (platform) DO NOTHING`); err != nil {
		return fmt.Errorf("backfilling program batches: %w", err)
	}
	return nil
}

func rebuildTablesWithForeignKeys(ctx context.Context, tx *sql.Tx) error {
	statements := []string{
		`CREATE TABLE schema_version_new (
			id      INTEGER PRIMARY KEY CHECK (id = 1),
			version INTEGER NOT NULL
		)`,
		`INSERT INTO schema_version_new (id, version)
		 SELECT 1, version FROM schema_version ORDER BY rowid LIMIT 1`,
		`DROP TABLE schema_version`,
		`ALTER TABLE schema_version_new RENAME TO schema_version`,
		`DROP INDEX IF EXISTS idx_programs_fetched`,
		`CREATE TABLE programs_new (
			platform             TEXT NOT NULL REFERENCES platforms(name) ON DELETE CASCADE,
			handle               TEXT NOT NULL,
			name                 TEXT,
			submission_state     TEXT,
			offers_bounties      INTEGER NOT NULL DEFAULT 0,
			currency             TEXT,
			started_accepting_at TEXT,
			extra_json           TEXT NOT NULL DEFAULT '',
			fetched_at           TEXT NOT NULL,
			PRIMARY KEY (platform, handle)
		)`,
		`INSERT INTO programs_new (platform, handle, name, submission_state,
			offers_bounties, currency, started_accepting_at, extra_json, fetched_at)
		 SELECT platform, handle, name, submission_state,
			offers_bounties, currency, started_accepting_at, extra_json, fetched_at
		 FROM programs`,
		`DROP TABLE programs`,
		`ALTER TABLE programs_new RENAME TO programs`,
		`CREATE INDEX idx_programs_fetched ON programs (platform, fetched_at)`,
		`CREATE TABLE roe_cache_new (
			platform        TEXT NOT NULL REFERENCES platforms(name) ON DELETE CASCADE,
			handle          TEXT NOT NULL,
			meta_json       TEXT NOT NULL,
			scope_json      TEXT NOT NULL,
			policy_json     TEXT,
			fetched_at      TEXT NOT NULL,
			PRIMARY KEY (platform, handle)
		)`,
		`DELETE FROM roe_cache WHERE platform NOT IN (SELECT name FROM platforms)`,
		`INSERT INTO roe_cache_new (platform, handle, meta_json, scope_json, policy_json, fetched_at)
		 SELECT platform, handle, meta_json, scope_json, policy_json, fetched_at FROM roe_cache`,
		`DROP TABLE roe_cache`,
		`ALTER TABLE roe_cache_new RENAME TO roe_cache`,
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("rebuilding cache tables: %w", err)
		}
	}
	return nil
}

// GetROE returns one cached ROE document, or sql.ErrNoRows.
func (d *SharedDB) GetROE(ctx context.Context, platform, handle string) (ROERow, error) {
	row := ROERow{}
	var policy sql.NullString
	err := d.db.QueryRowContext(ctx,
		`SELECT platform, handle, meta_json, scope_json,
		        policy_json, fetched_at
		 FROM roe_cache WHERE platform = ? AND handle = ?`,
		platform, handle).Scan(
		&row.Platform, &row.Handle, &row.MetaJSON, &row.ScopeJSON,
		&policy, &row.FetchedAt)
	if err != nil {
		return ROERow{}, err
	}
	row.PolicyJSON = nil
	if policy.Valid {
		p := policy.String
		row.PolicyJSON = &p
	}
	return row, nil
}

// UpsertROE writes one cached ROE document.
func (d *SharedDB) UpsertROE(ctx context.Context, row ROERow) error {
	var policy any
	if row.PolicyJSON != nil {
		policy = *row.PolicyJSON
	}
	_, err := d.db.ExecContext(ctx,
		`INSERT INTO roe_cache (platform, handle, meta_json, scope_json,
		                        policy_json, fetched_at)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT (platform, handle) DO UPDATE SET
		   meta_json = excluded.meta_json,
		   scope_json = excluded.scope_json,
		   policy_json = excluded.policy_json,
		   fetched_at = excluded.fetched_at`,
		row.Platform, row.Handle, row.MetaJSON, row.ScopeJSON,
		policy, row.FetchedAt)
	return wrap("upsert roe", err)
}

func scanProgramRow(rows *sql.Rows) (ProgramRow, error) {
	var row ProgramRow
	var offers int
	err := rows.Scan(&row.Platform, &row.Handle, &row.Name,
		&row.SubmissionState, &offers, &row.Currency,
		&row.StartedAcceptingAt, &row.ExtraJSON)
	if err != nil {
		return ProgramRow{}, wrap("scan program", err)
	}
	row.OffersBounties = offers == 1
	return row, nil
}

func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func wrap(what string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", what, err)
}
