package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
)

func openSharedTestDB(t *testing.T) *SharedDB {
	t.Helper()
	st, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	db, err := st.OpenShared(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestPlatformUpsertRefreshesEnabledFlag(t *testing.T) {
	db := openSharedTestDB(t)
	ctx := context.Background()

	if err := db.UpsertPlatform(ctx, "h1", true); err != nil {
		t.Fatalf("UpsertPlatform: %v", err)
	}
	if err := db.UpsertPlatform(ctx, "h1", false); err != nil {
		t.Fatalf("UpsertPlatform second: %v", err)
	}
	var enabled int
	if err := db.db.QueryRowContext(ctx,
		`SELECT enabled FROM platforms WHERE name = ?`, "h1").Scan(&enabled); err != nil {
		t.Fatalf("reading platform row: %v", err)
	}
	if enabled != 0 {
		t.Fatalf("platform row should be disabled: enabled = %d", enabled)
	}
}

func TestReplaceProgramsSwapsBatchUnderOneTimestamp(t *testing.T) {
	db := openSharedTestDB(t)
	ctx := context.Background()
	if err := db.UpsertPlatform(ctx, "h1", true); err != nil {
		t.Fatal(err)
	}

	first := []ProgramRow{
		{Platform: "ignored", Handle: "alpha", OffersBounties: true,
			ExtraJSON: "{}"},
		{Platform: "ignored", Handle: "beta", ExtraJSON: "{}"},
	}
	if err := db.ReplacePrograms(ctx, "h1", first, "2026-12-10T00:00:00Z"); err != nil {
		t.Fatalf("ReplacePrograms: %v", err)
	}

	second := []ProgramRow{
		{Platform: "ignored", Handle: "alpha", OffersBounties: false,
			ExtraJSON: "{}"},
		{Platform: "ignored", Handle: "gamma", ExtraJSON: "{}"},
	}
	if err := db.ReplacePrograms(ctx, "h1", second, "2026-12-11T00:00:00Z"); err != nil {
		t.Fatalf("ReplacePrograms second: %v", err)
	}

	rows, err := db.ListPrograms(ctx, "h1")
	if err != nil {
		t.Fatalf("ListPrograms: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want the fresh batch only", len(rows))
	}
	for _, row := range rows {
		if row.Platform != "h1" {
			t.Fatalf("row must belong to the named platform: %+v", row)
		}
	}
	fetched, err := db.ProgramBatchFetch(ctx, "h1")
	if err != nil {
		t.Fatalf("ProgramBatchFetch: %v", err)
	}
	if fetched != "2026-12-11T00:00:00Z" {
		t.Fatalf("batch timestamp wrong: %q", fetched)
	}
}

func TestReplaceProgramsRollsBackWholeBatch(t *testing.T) {
	db := openSharedTestDB(t)
	ctx := context.Background()
	if err := db.UpsertPlatform(ctx, "h1", true); err != nil {
		t.Fatal(err)
	}
	good := []ProgramRow{{Platform: "h1", Handle: "alpha", ExtraJSON: "{}"}}
	if err := db.ReplacePrograms(ctx, "h1", good, "2026-12-10T00:00:00Z"); err != nil {
		t.Fatal(err)
	}

	broken := []ProgramRow{
		{Platform: "h1", Handle: "beta", ExtraJSON: "{}"},
		{Platform: "h1", Handle: "beta", ExtraJSON: "{}"},
	}
	if err := db.ReplacePrograms(ctx, "h1", broken, "2026-12-11T00:00:00Z"); err == nil {
		t.Fatal("duplicate handle must fail the batch")
	}
	fetched, err := db.ProgramBatchFetch(ctx, "h1")
	if err != nil {
		t.Fatal(err)
	}
	if fetched != "2026-12-10T00:00:00Z" {
		t.Fatalf("partial refresh leaked: %q", fetched)
	}
	rows, err := db.ListPrograms(ctx, "h1")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Handle != "alpha" {
		t.Fatalf("old rows must survive rollback: %+v", rows)
	}
}

func TestROECacheRoundTrip(t *testing.T) {
	db := openSharedTestDB(t)
	ctx := context.Background()
	if err := db.UpsertPlatform(ctx, "h1", true); err != nil {
		t.Fatal(err)
	}

	if _, err := db.GetROE(ctx, "h1", "example"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("absent ROE must return sql.ErrNoRows: %v", err)
	}

	row := ROERow{
		Platform: "h1", Handle: "example",
		MetaJSON: `{"handle":"example"}`, ScopeJSON: "[]",
		PolicyJSON: nil,
		FetchedAt:  "2026-12-10T00:00:00Z",
	}
	if err := db.UpsertROE(ctx, row); err != nil {
		t.Fatalf("UpsertROE: %v", err)
	}
	row.PolicyJSON = strPtr("out of scope: none")
	if err := db.UpsertROE(ctx, row); err != nil {
		t.Fatalf("UpsertROE second: %v", err)
	}

	got, err := db.GetROE(ctx, "h1", "example")
	if err != nil {
		t.Fatalf("GetROE: %v", err)
	}
	if got.MetaJSON != row.MetaJSON || got.ScopeJSON != row.ScopeJSON ||
		got.FetchedAt != row.FetchedAt {
		t.Fatalf("roe round trip wrong: %+v", got)
	}
	if got.PolicyJSON == nil || *got.PolicyJSON != "out of scope: none" {
		t.Fatalf("policy lost: %+v", got.PolicyJSON)
	}
	row.PolicyJSON = nil
	if err := db.UpsertROE(ctx, row); err != nil {
		t.Fatalf("UpsertROE clear policy: %v", err)
	}
	got, err = db.GetROE(ctx, "h1", "example")
	if err != nil {
		t.Fatalf("GetROE after clear: %v", err)
	}
	if got.PolicyJSON != nil {
		t.Fatalf("cleared policy must stay nil: %v", got.PolicyJSON)
	}
}

func TestOpenSharedMigratesLegacyROESchema(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "plata.db")
	legacy, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.ExecContext(context.Background(), `
		CREATE TABLE schema_version (version INTEGER NOT NULL);
		INSERT INTO schema_version (version) VALUES (1);
		CREATE TABLE roe_cache (
			platform        TEXT NOT NULL,
			handle          TEXT NOT NULL,
			meta_json       TEXT NOT NULL,
			scope_json      TEXT NOT NULL,
			hacktivity_json TEXT NOT NULL,
			policy_json     TEXT,
			fetched_at      TEXT NOT NULL,
			PRIMARY KEY (platform, handle)
		);
	`); err != nil {
		t.Fatalf("create legacy schema: %v", err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}

	st, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	db, err := st.OpenShared(context.Background())
	if err != nil {
		t.Fatalf("OpenShared on legacy schema: %v", err)
	}
	defer func() { _ = db.Close() }()

	rows, err := db.db.QueryContext(context.Background(), `PRAGMA table_info(roe_cache)`)
	if err != nil {
		t.Fatalf("inspect roe_cache: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var cid, notNull, pk int
		var name, columnType string
		var defaultValue sql.NullString
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &pk); err != nil {
			t.Fatal(err)
		}
		if name == "hacktivity_json" {
			t.Fatal("legacy hacktivity_json column survived migration")
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	var version int
	if err := db.db.QueryRowContext(context.Background(),
		`SELECT version FROM schema_version`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != 4 {
		t.Fatalf("schema version = %d, want 4", version)
	}
	var batchTable string
	if err := db.db.QueryRowContext(context.Background(),
		`SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'program_batches'`).
		Scan(&batchTable); err != nil {
		t.Fatalf("program_batches table missing: %v", err)
	}
	fkRows, err := db.db.QueryContext(context.Background(), `PRAGMA foreign_key_list(roe_cache)`)
	if err != nil {
		t.Fatalf("inspect roe_cache foreign keys: %v", err)
	}
	defer fkRows.Close()
	if !fkRows.Next() {
		t.Fatal("roe_cache must carry a platform foreign key after migration")
	}
	if err := fkRows.Err(); err != nil {
		t.Fatal(err)
	}
}

func TestOpenSharedRejectsNewerSchema(t *testing.T) {
	dir := t.TempDir()
	st, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	db, err := st.OpenShared(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.ExecContext(context.Background(),
		`UPDATE schema_version SET version = ?`, sharedSchemaVersion+1); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := st.OpenShared(context.Background()); err == nil {
		t.Fatal("a newer schema version must fail loudly")
	}
}

func strPtr(value string) *string { return &value }
