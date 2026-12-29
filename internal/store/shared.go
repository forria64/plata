package store

import (
	"context"
	"database/sql"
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

// ListPlatforms returns the registered platforms in name order.
func (d *SharedDB) ListPlatforms(ctx context.Context) ([]PlatformRow, error) {
	rows, err := d.db.QueryContext(ctx,
		`SELECT name, enabled FROM platforms ORDER BY name`)
	if err != nil {
		return nil, wrap("list platforms", err)
	}
	defer rows.Close()

	var out []PlatformRow
	for rows.Next() {
		var row PlatformRow
		var enabled int
		if err := rows.Scan(&row.Name, &enabled); err != nil {
			return nil, wrap("scan platform", err)
		}
		row.Enabled = enabled == 1
		out = append(out, row)
	}
	return out, wrap("iterate platforms", rows.Err())
}

// ReplacePrograms swaps the platform's cached program batch in one
// transaction under one shared timestamp: a partially-applied refresh
// is structurally impossible, so the staleness check reads a single
// value.
func (d *SharedDB) ReplacePrograms(
	ctx context.Context, platform string, rows []ProgramRow, fetchedAt string,
) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return wrap("replace programs", err)
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM programs WHERE platform = ?`, platform); err != nil {
		return wrap("replace programs", err)
	}
	for _, row := range rows {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO programs (platform, handle, name, submission_state,
			                       offers_bounties, currency, started_accepting_at,
			                       extra_json, fetched_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
			 ON CONFLICT (platform, handle) DO UPDATE SET
			   name = excluded.name,
			   submission_state = excluded.submission_state,
			   offers_bounties = excluded.offers_bounties,
			   currency = excluded.currency,
			   started_accepting_at = excluded.started_accepting_at,
			   extra_json = excluded.extra_json,
			   fetched_at = excluded.fetched_at`,
			row.Platform, row.Handle, row.Name, row.SubmissionState,
			boolToInt(row.OffersBounties), row.Currency,
			row.StartedAcceptingAt, row.ExtraJSON, fetchedAt); err != nil {
			return wrap("replace programs", err)
		}
	}
	return wrap("replace programs", tx.Commit())
}

// ListPrograms returns the platform's cached rows in handle order.
func (d *SharedDB) ListPrograms(ctx context.Context, platform string) ([]ProgramRow, error) {
	rows, err := d.db.QueryContext(ctx,
		`SELECT platform, handle, name, submission_state, offers_bounties,
		        currency, started_accepting_at, extra_json, fetched_at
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

// OldestProgramFetch returns the oldest fetched_at across the
// platform's cached rows, empty when nothing is cached. The batch
// always shares one timestamp, so the oldest is the batch's.
func (d *SharedDB) OldestProgramFetch(ctx context.Context, platform string) (string, error) {
	var fetchedAt sql.NullString
	err := d.db.QueryRowContext(ctx,
		`SELECT MIN(fetched_at) FROM programs WHERE platform = ?`, platform).
		Scan(&fetchedAt)
	if err != nil {
		return "", wrap("read program freshness", err)
	}
	return fetchedAt.String, nil
}

// dropLegacyROEColumns is the version 1 to version 2 schema upgrade:
// it removes the retired hacktivity_json column from pre-existing
// caches so new inserts match the current schema.
func dropLegacyROEColumns(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `PRAGMA table_info(roe_cache)`)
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
	if _, err := db.ExecContext(ctx, `ALTER TABLE roe_cache DROP COLUMN hacktivity_json`); err != nil {
		return fmt.Errorf("dropping legacy hacktivity column: %w", err)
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
		&row.StartedAcceptingAt, &row.ExtraJSON, &row.FetchedAt)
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
