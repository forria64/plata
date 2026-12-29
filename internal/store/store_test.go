package store

import (
	"context"
	"database/sql"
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
	rows, err := db.ListPlatforms(ctx)
	if err != nil {
		t.Fatalf("ListPlatforms: %v", err)
	}
	if len(rows) != 1 || rows[0].Name != "h1" || rows[0].Enabled {
		t.Fatalf("platform row wrong: %+v", rows)
	}
}

func TestReplaceProgramsSwapsBatchUnderOneTimestamp(t *testing.T) {
	db := openSharedTestDB(t)
	ctx := context.Background()
	if err := db.UpsertPlatform(ctx, "h1", true); err != nil {
		t.Fatal(err)
	}

	first := []ProgramRow{
		{Platform: "h1", Handle: "alpha", OffersBounties: true,
			ExtraJSON: "{}", FetchedAt: "2026-12-10T00:00:00Z"},
		{Platform: "h1", Handle: "beta", ExtraJSON: "{}",
			FetchedAt: "2026-12-10T00:00:00Z"},
	}
	if err := db.ReplacePrograms(ctx, "h1", first, "2026-12-10T00:00:00Z"); err != nil {
		t.Fatalf("ReplacePrograms: %v", err)
	}

	// The refresh contract: a re-seen handle updates in place, a
	// vanished handle disappears, and the batch shares one timestamp.
	second := []ProgramRow{
		{Platform: "h1", Handle: "alpha", OffersBounties: false,
			ExtraJSON: "{}", FetchedAt: "2026-12-11T00:00:00Z"},
		{Platform: "h1", Handle: "gamma", ExtraJSON: "{}",
			FetchedAt: "2026-12-11T00:00:00Z"},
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
		if row.FetchedAt != "2026-12-11T00:00:00Z" {
			t.Fatalf("stale timestamp survived: %+v", row)
		}
	}

	fetched, err := db.OldestProgramFetch(ctx, "h1")
	if err != nil {
		t.Fatalf("OldestProgramFetch: %v", err)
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
	good := []ProgramRow{{Platform: "h1", Handle: "alpha", ExtraJSON: "{}",
		FetchedAt: "2026-12-10T00:00:00Z"}}
	if err := db.ReplacePrograms(ctx, "h1", good, "2026-12-10T00:00:00Z"); err != nil {
		t.Fatal(err)
	}

	// A batch containing a handle that violates the foreign key must
	// roll back wholesale: the old timestamp and rows survive. The
	// batch carries TWO rows: the FK-violating one and a good one, so
	// a partial application has a visible witness either way.
	broken := []ProgramRow{
		{Platform: "nosuch", Handle: "x", ExtraJSON: "{}",
			FetchedAt: "2026-12-11T00:00:00Z"},
		{Platform: "h1", Handle: "beta", ExtraJSON: "{}",
			FetchedAt: "2026-12-11T00:00:00Z"},
	}
	if err := db.ReplacePrograms(ctx, "h1", broken, "2026-12-11T00:00:00Z"); err == nil {
		t.Fatal("foreign key violation must fail the batch")
	}
	fetched, err := db.OldestProgramFetch(ctx, "h1")
	if err != nil {
		t.Fatal(err)
	}
	if fetched != "2026-12-10T00:00:00Z" {
		t.Fatalf("partial refresh leaked: %q", fetched)
	}
}

func TestROECacheRoundTrip(t *testing.T) {
	db := openSharedTestDB(t)
	ctx := context.Background()

	if _, err := db.GetROE(ctx, "h1", "example"); err == nil {
		t.Fatal("absent ROE must miss")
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
	if got.MetaJSON != row.MetaJSON || got.FetchedAt != row.FetchedAt {
		t.Fatalf("roe round trip wrong: %+v", got)
	}
	if got.PolicyJSON == nil || *got.PolicyJSON != "out of scope: none" {
		t.Fatalf("policy lost: %+v", got.PolicyJSON)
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
	if version != sharedSchemaVersion {
		t.Fatalf("schema version = %d, want %d", version, sharedSchemaVersion)
	}
}

func strPtr(value string) *string { return &value }
