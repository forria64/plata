package store

import (
	"context"
	"strings"
	"testing"
	"time"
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

func openLogTestDB(t *testing.T) *LogDB {
	t.Helper()
	st, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	db, err := st.OpenLog(context.Background(), "h1", "example")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// TestClearResetsAutoincrementCounter pins the clear contract: the
// entries table is dropped and recreated, so the next append starts
// at id 1 and the vocabulary CHECK constraints survive the recreation.
func TestClearResetsAutoincrementCounter(t *testing.T) {
	db := openLogTestDB(t)
	ctx := context.Background()

	for i := range 3 {
		id, _, err := db.Append(ctx, LogAppend{
			Phase:    PhaseRecon,
			Target:   "https://example.com/",
			Action:   "entry",
			Observed: "filler",
			Scope:    ScopeInScope,
		}, time.Date(2026, 12, 10, 12, 0, i, 0, time.UTC))
		if err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
		if id != int64(i+1) {
			t.Fatalf("seed id %d, want %d", id, i+1)
		}
	}

	cleared, err := db.Clear(ctx)
	if err != nil {
		t.Fatalf("clear: %v", err)
	}
	if cleared != 3 {
		t.Fatalf("cleared %d, want 3", cleared)
	}

	next, ts, err := db.Append(ctx, LogAppend{
		Phase:    PhaseRecon,
		Target:   "https://example.com/after",
		Action:   "after clear",
		Observed: "first entry of the new generation",
		Scope:    ScopeInScope,
	}, time.Date(2026, 12, 10, 13, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("append after clear: %v", err)
	}
	if next != 1 || ts == "" {
		t.Fatalf("first entry after clear got id %d, want 1", next)
	}
	if _, _, err := db.Append(ctx, LogAppend{
		Phase:    "not-a-phase",
		Target:   "https://example.com/",
		Action:   "bad",
		Observed: "bad",
		Scope:    ScopeInScope,
	}, time.Now()); err == nil {
		t.Fatal("recreated table must keep the phase CHECK constraint")
	}
}

// TestClearLogResetsCounterAcrossReopen pins the direct-file clear
// path: clearing through the Store (no open LogDB) also resets the
// counter, so both clear paths behave identically.
func TestClearLogResetsCounterAcrossReopen(t *testing.T) {
	st, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	logDB, err := st.OpenLog(ctx, "h1", "example")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := logDB.Append(ctx, LogAppend{
		Phase: PhaseRecon, Target: "https://example.com/",
		Action: "one", Observed: "o", Scope: ScopeInScope,
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := logDB.Append(ctx, LogAppend{
		Phase: PhaseRecon, Target: "https://example.com/",
		Action: "two", Observed: "o", Scope: ScopeInScope,
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := logDB.Close(); err != nil {
		t.Fatal(err)
	}

	cleared, err := st.ClearLog(ctx, "h1", "example")
	if err != nil {
		t.Fatalf("clear: %v", err)
	}
	if cleared != 2 {
		t.Fatalf("cleared %d, want 2", cleared)
	}

	logDB, err = st.OpenLog(ctx, "h1", "example")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = logDB.Close() })
	id, _, err := logDB.Append(ctx, LogAppend{
		Phase: PhaseRecon, Target: "https://example.com/",
		Action: "after", Observed: "o", Scope: ScopeInScope,
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if id != 1 {
		t.Fatalf("first id after clear %d, want 1", id)
	}
}

// TestHasLogReportsExistingFilesOnly pins the existence probe: true
// only after a log database has been materialized, false for handles
// never logged to and for unsafe path components.
func TestHasLogReportsExistingFilesOnly(t *testing.T) {
	st, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if st.HasLog("h1", "example") {
		t.Fatal("no log database exists yet")
	}
	logDB, err := st.OpenLog(context.Background(), "h1", "example")
	if err != nil {
		t.Fatal(err)
	}
	if err := logDB.Close(); err != nil {
		t.Fatal(err)
	}
	if !st.HasLog("h1", "example") {
		t.Fatal("materialized log database must be reported")
	}
	if st.HasLog("h1", "../escape") || st.HasLog("../x", "example") {
		t.Fatal("unsafe components must never probe the filesystem")
	}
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
		HacktivityJSON: "[]", PolicyJSON: nil,
		FetchedAt: "2026-12-10T00:00:00Z",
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

func TestLogAppendSequencesEntryIDs(t *testing.T) {
	db := openLogTestDB(t)
	ctx := context.Background()

	first := LogAppend{Phase: PhaseRecon,
		Target: "https://example.com/", Action: "opened the session",
		Observed: "nothing yet", Scope: ScopeInScope}
	id1, ts1, err := db.Append(ctx, first, testTime(0))
	if err != nil {
		t.Fatalf("Append: %v", err)
	}
	if id1 != 1 {
		t.Fatalf("first entry id %d, want 1", id1)
	}
	if ts1 != "2026-12-10T00:00:00Z" {
		t.Fatalf("timestamp not UTC RFC3339: %q", ts1)
	}

	second := LogAppend{Phase: PhaseCapture,
		Target: "https://example.com/login", Action: "proxied the flow",
		Observed: "307 redirect", Scope: ScopeInScope}
	id2, _, err := db.Append(ctx, second, testTime(1))
	if err != nil {
		t.Fatalf("Append second: %v", err)
	}
	if id2 != 2 {
		t.Fatalf("second entry id %d, want 2", id2)
	}
}

func TestLogDefaultsApplied(t *testing.T) {
	db := openLogTestDB(t)
	ctx := context.Background()

	bare := LogAppend{Phase: PhaseVerification,
		Target: "https://example.com/api", Action: "replayed",
		Observed: "200", Scope: ScopeInScope}
	if _, _, err := db.Append(ctx, bare, testTime(0)); err != nil {
		t.Fatal(err)
	}
	entries, _, _, err := db.List(ctx, LogFilter{Order: OrderRecent, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(entries))
	}
	if entries[0].Refs != "none" {
		t.Fatalf("default refs not applied: %+v", entries[0])
	}
}

func TestLogPaginationBothDirections(t *testing.T) {
	db := openLogTestDB(t)
	ctx := context.Background()
	for i := range 5 {
		entry := LogAppend{Phase: PhaseRecon,
			Target: "https://example.com/", Action: "walked",
			Observed: "ok", Scope: ScopeInScope}
		if _, _, err := db.Append(ctx, entry, testTime(i)); err != nil {
			t.Fatal(err)
		}
	}

	// Recent walk: newest first, cursor pages before the last seen id.
	page1, cursor, hasMore, err := db.List(ctx,
		LogFilter{Order: OrderRecent, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !hasMore || len(page1) != 2 || page1[0].ID != 5 || page1[1].ID != 4 {
		t.Fatalf("recent page 1 wrong: %+v cursor %d", page1, cursor)
	}
	if cursor != page1[1].ID {
		t.Fatalf("next cursor must be the page's last id: %d", cursor)
	}
	page2, cursor2, hasMore2, err := db.List(ctx,
		LogFilter{Order: OrderRecent, Limit: 2, Cursor: cursor})
	if err != nil {
		t.Fatal(err)
	}
	if !hasMore2 || len(page2) != 2 || page2[0].ID != 3 || page2[1].ID != 2 {
		t.Fatalf("recent page 2 wrong: %+v", page2)
	}
	page3, cursor3, hasMore3, err := db.List(ctx,
		LogFilter{Order: OrderRecent, Limit: 2, Cursor: cursor2})
	if err != nil {
		t.Fatal(err)
	}
	if hasMore3 || len(page3) != 1 || page3[0].ID != 1 || cursor3 != 0 {
		t.Fatalf("recent page 3 must be the last: %+v cursor %d", page3, cursor3)
	}

	// Chronological walk from the start.
	chrono, chronoCursor, chronoMore, err := db.List(ctx,
		LogFilter{Order: OrderChronological, Limit: 3})
	if err != nil {
		t.Fatal(err)
	}
	if !chronoMore || chrono[0].ID != 1 || chrono[2].ID != 3 {
		t.Fatalf("chrono page wrong: %+v", chrono)
	}
	if chronoCursor != 3 {
		t.Fatalf("chrono cursor must be the page's last id: %d", chronoCursor)
	}
	chrono2, _, chronoMore2, err := db.List(ctx,
		LogFilter{Order: OrderChronological, Limit: 3, Cursor: chronoCursor})
	if err != nil {
		t.Fatal(err)
	}
	if chronoMore2 || len(chrono2) != 2 || chrono2[0].ID != 4 {
		t.Fatalf("chrono page 2 wrong: %+v", chrono2)
	}
}

func TestLogFiltersAndQuery(t *testing.T) {
	db := openLogTestDB(t)
	ctx := context.Background()
	entries := []LogAppend{
		{Phase: PhaseRecon, Target: "example.com",
			Action: "resolved dns sweep", Observed: "A records", Scope: ScopeInScope},
		{Phase: PhaseCapture, Target: "https://example.com/",
			Action: "browsed proxy capture", Observed: "cookies", Scope: ScopePassive},
		{Phase: PhaseRecon, Target: "example.com",
			Action: "fetched wayback archive pull", Observed: "urls", Scope: ScopePassive},
	}
	for _, entry := range entries {
		if _, _, err := db.Append(ctx, entry, testTime(0)); err != nil {
			t.Fatal(err)
		}
	}

	phaseRows, _, _, err := db.List(ctx,
		LogFilter{Phase: PhaseRecon, Order: OrderRecent, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(phaseRows) != 2 {
		t.Fatalf("phase filter wrong: %+v", phaseRows)
	}

	scopeRows, _, _, err := db.List(ctx,
		LogFilter{Scope: ScopePassive, Order: OrderRecent, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(scopeRows) != 2 {
		t.Fatalf("scope filter wrong: %+v", scopeRows)
	}

	queryRows, _, _, err := db.List(ctx,
		LogFilter{Query: "wayback", Order: OrderRecent, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(queryRows) != 1 || queryRows[0].Action != "fetched wayback archive pull" {
		t.Fatalf("query filter wrong: %+v", queryRows)
	}

	// LIKE wildcards in the query match literally.
	literalRows, _, _, err := db.List(ctx,
		LogFilter{Query: "%", Order: OrderRecent, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(literalRows) != 0 {
		t.Fatalf("unescaped wildcard matched everything: %+v", literalRows)
	}
}

func TestLogEmptyPageOnMissingDatabase(t *testing.T) {
	st, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	db, err := st.OpenLog(context.Background(), "h1", "fresh")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	entries, cursor, hasMore, err := db.List(context.Background(),
		LogFilter{Order: OrderRecent, Limit: 25})
	if err != nil {
		t.Fatalf("List on empty log: %v", err)
	}
	if len(entries) != 0 || cursor != 0 || hasMore {
		t.Fatalf("empty log page wrong: %+v cursor %d hasMore %v",
			entries, cursor, hasMore)
	}
}

func TestOpenLogRejectsUnsafeComponents(t *testing.T) {
	st, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ platform, handle string }{
		{"../etc", "passwd"},
		{"h1", ".."},
		{"h1", "bad/slash"},
		{"", "x"},
	} {
		if _, err := st.OpenLog(context.Background(), tc.platform, tc.handle); err == nil {
			t.Fatalf("unsafe component %q/%q must fail", tc.platform, tc.handle)
		}
	}
}

func TestValidateHandle(t *testing.T) {
	valid := []string{"example", "a-B_9", strings.Repeat("x", 64)}
	for _, handle := range valid {
		if !ValidateHandle(handle) {
			t.Fatalf("%q must validate", handle)
		}
	}
	invalid := []string{"", "bad/slash", "..", "-leading-dash-is-fine-but-this-has:a-colon",
		strings.Repeat("x", 65)}
	for _, handle := range invalid {
		if ValidateHandle(handle) {
			t.Fatalf("%q must not validate", handle)
		}
	}
}

func strPtr(value string) *string { return &value }

// testTime returns a fixed clock reading seconds past a fixed UTC
// instant, keeping the expected RFC3339 strings constant.
func testTime(seconds int) time.Time {
	return time.Date(2026, 12, 10, 0, 0, seconds, 0, time.UTC)
}
