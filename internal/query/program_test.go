package query

import (
	"slices"
	"testing"

	"github.com/forria/plata/internal/store"
)

func programRows() []store.ProgramRow {
	return []store.ProgramRow{
		{
			Platform: "h1", Handle: "alpha", Name: strPtr("Alpha Labs"),
			SubmissionState: strPtr("open"), OffersBounties: true,
			StartedAcceptingAt: strPtr("2026-01-10T00:00:00Z"),
			ExtraJSON:          `{"tag":"alpha"}`,
		},
		{
			Platform: "h1", Handle: "beta", Name: strPtr("Beta Corp"),
			SubmissionState: strPtr("invite_only"), OffersBounties: false,
			StartedAcceptingAt: strPtr("2026-03-01T00:00:00Z"),
			ExtraJSON:          `not-json`,
		},
		{
			Platform: "h1", Handle: "gamma", Name: nil,
			SubmissionState: strPtr("open"), OffersBounties: true,
			StartedAcceptingAt: nil, ExtraJSON: `{}`,
		},
	}
}

func TestFilterProgramsQueryAndFlags(t *testing.T) {
	rows := programRows()
	bounties := true
	shown, total, err := FilterPrograms(rows, ProgramFilters{
		Query:          "alp",
		OffersBounties: &bounties,
		Sort:           SortHandle,
	})
	if err != nil {
		t.Fatalf("FilterPrograms: %v", err)
	}
	if total != 1 || len(shown) != 1 || shown[0].Handle != "alpha" {
		t.Fatalf("query filter wrong: total=%d shown=%+v", total, shown)
	}

	shown, total, err = FilterPrograms(rows, ProgramFilters{
		SubmissionState: "open",
		Sort:            SortHandle,
	})
	if err != nil {
		t.Fatalf("FilterPrograms state: %v", err)
	}
	if total != 2 || shown[0].Handle != "alpha" || shown[1].Handle != "gamma" {
		t.Fatalf("state filter wrong: total=%d shown=%+v", total, shown)
	}
}

func TestFilterProgramsDateBoundsExcludeUndated(t *testing.T) {
	shown, total, err := FilterPrograms(programRows(), ProgramFilters{
		StartedAfter: "2026-02-01",
		Sort:         SortAge,
	})
	if err != nil {
		t.Fatalf("FilterPrograms bounds: %v", err)
	}
	if total != 1 || shown[0].Handle != "beta" {
		t.Fatalf("date bounds wrong: total=%d shown=%+v", total, shown)
	}

	if _, _, err := FilterPrograms(programRows(), ProgramFilters{
		StartedAfter: "not-a-date",
	}); err == nil {
		t.Fatal("bad started_after must fail")
	}
}

func TestFilterProgramsSortAndLimit(t *testing.T) {
	shown, total, err := FilterPrograms(programRows(), ProgramFilters{
		Sort: SortAge,
	})
	if err != nil {
		t.Fatalf("FilterPrograms age: %v", err)
	}
	if total != 3 {
		t.Fatalf("total = %d, want 3", total)
	}
	handles := []string{shown[0].Handle, shown[1].Handle, shown[2].Handle}
	if !slices.Equal(handles, []string{"beta", "alpha", "gamma"}) {
		t.Fatalf("age order wrong: %v", handles)
	}

	shown, total, err = FilterPrograms(programRows(), ProgramFilters{
		Sort: SortName, Limit: 2,
	})
	if err != nil {
		t.Fatalf("FilterPrograms name: %v", err)
	}
	if total != 3 || len(shown) != 2 {
		t.Fatalf("limit/count wrong: total=%d shown=%d", total, len(shown))
	}
	if shown[0].Handle != "alpha" || shown[1].Handle != "beta" {
		t.Fatalf("name order wrong: %+v", shown)
	}
}

func TestValidSortVocabulary(t *testing.T) {
	for _, value := range []string{SortAge, SortHandle, SortName} {
		if !ValidSort(value) {
			t.Fatalf("%q must validate", value)
		}
	}
	if ValidSort("sideways") || ValidSort("") {
		t.Fatal("unknown sort must not validate")
	}
}

func TestProgramFromRowDecodesExtra(t *testing.T) {
	rows := programRows()
	first := ProgramFromRow(rows[0])
	extra, ok := first.Extra.(map[string]any)
	if !ok || extra["tag"] != "alpha" {
		t.Fatalf("extra not decoded: %+v", first.Extra)
	}
	second := ProgramFromRow(rows[1])
	if second.Extra != "not-json" {
		t.Fatalf("malformed extra must keep the raw string: %+v", second.Extra)
	}
}

func TestROEFromRowDecodesSections(t *testing.T) {
	row := store.ROERow{
		Platform:       "h1",
		Handle:         "alpha",
		MetaJSON:       `{"handle":"alpha","platform":"h1"}`,
		ScopeJSON:      `[{"asset_identifier":"example.com"}]`,
		HacktivityJSON: `not-json`,
		PolicyJSON:     strPtr("rules"),
		FetchedAt:      "2026-12-10T00:00:00Z",
	}
	view, err := ROEFromRow(row, true)
	if err != nil {
		t.Fatalf("ROEFromRow: %v", err)
	}
	if view.Platform != "h1" || view.Handle != "alpha" || !view.Cached {
		t.Fatalf("meta wrong: %+v", view)
	}
	if view.Meta.Handle != "alpha" || view.Meta.Platform != "h1" {
		t.Fatalf("meta decode wrong: %+v", view.Meta)
	}
	scope, ok := view.Scope.([]any)
	if !ok || len(scope) != 1 {
		t.Fatalf("scope not decoded: %+v", view.Scope)
	}
	if view.Hacktivity != "not-json" {
		t.Fatalf("malformed hacktivity must fall back to raw: %+v", view.Hacktivity)
	}
	if view.Policy == nil || *view.Policy != "rules" {
		t.Fatalf("policy lost: %+v", view.Policy)
	}
}

func TestROEFromRowRejectsMalformedMeta(t *testing.T) {
	_, err := ROEFromRow(store.ROERow{MetaJSON: "not-json"}, false)
	if err == nil {
		t.Fatal("malformed meta must fail")
	}
}

func TestOptionsLimitOrDefault(t *testing.T) {
	options := Options{DefaultLimit: 50}
	if got := options.LimitOrDefault(0); got != 50 {
		t.Fatalf("zero limit = %d, want default", got)
	}
	if got := options.LimitOrDefault(7); got != 7 {
		t.Fatalf("explicit limit = %d, want 7", got)
	}
}

func strPtr(value string) *string { return &value }
