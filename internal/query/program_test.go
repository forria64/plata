package query

import (
	"slices"
	"testing"

	"github.com/forria64/plata/internal/store"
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
	shown, total, err := FilterPrograms(rows, ProgramFilters{
		Query: "labs",
		Sort:  SortHandle,
	})
	if err != nil {
		t.Fatalf("FilterPrograms name query: %v", err)
	}
	if total != 1 || len(shown) != 1 || shown[0].Handle != "alpha" {
		t.Fatalf("name query wrong: total=%d shown=%+v", total, shown)
	}
	shown, total, err = FilterPrograms(rows, ProgramFilters{
		Query: "gamm",
		Sort:  SortHandle,
	})
	if err != nil {
		t.Fatalf("FilterPrograms handle query: %v", err)
	}
	if total != 1 || shown[0].Handle != "gamma" {
		t.Fatalf("handle query wrong: total=%d shown=%+v", total, shown)
	}

	withBounties := true
	shown, total, err = FilterPrograms(rows, ProgramFilters{
		OffersBounties: &withBounties,
		Sort:           SortHandle,
	})
	if err != nil {
		t.Fatalf("FilterPrograms bounty: %v", err)
	}
	if total != 2 || shown[0].Handle != "alpha" || shown[1].Handle != "gamma" {
		t.Fatalf("bounty filter wrong: total=%d shown=%+v", total, shown)
	}
	withoutBounties := false
	shown, total, err = FilterPrograms(rows, ProgramFilters{
		OffersBounties: &withoutBounties,
		Sort:           SortHandle,
	})
	if err != nil {
		t.Fatalf("FilterPrograms no bounty: %v", err)
	}
	if total != 1 || shown[0].Handle != "beta" {
		t.Fatalf("non-bounty filter wrong: total=%d shown=%+v", total, shown)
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

	rows := programRows()
	endOfDay := "2026-01-31T15:00:00Z"
	rows = append(rows, store.ProgramRow{
		Platform: "h1", Handle: "same-day", StartedAcceptingAt: &endOfDay,
	})
	shown, total, err = FilterPrograms(rows, ProgramFilters{
		StartedBefore: "2026-01-31",
		Sort:          SortAge,
	})
	if err != nil {
		t.Fatalf("FilterPrograms before: %v", err)
	}
	found := false
	for _, row := range shown {
		if row.Handle == "same-day" {
			found = true
		}
	}
	if !found || total != 2 {
		t.Fatalf("date-only upper bound must include the whole day: total=%d shown=%+v", total, shown)
	}

	if _, _, err := FilterPrograms(programRows(), ProgramFilters{
		StartedAfter: "not-a-date",
	}); err == nil {
		t.Fatal("bad started_after must fail")
	}
	if _, _, err := FilterPrograms(programRows(), ProgramFilters{
		StartedBefore: "not-a-date",
	}); err == nil {
		t.Fatal("bad started_before must fail")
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
	for _, value := range []string{"age", "handle", "name"} {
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
		Platform:   "h1",
		Handle:     "alpha",
		MetaJSON:   `{"handle":"alpha","platform":"h1"}`,
		ScopeJSON:  `[{"asset_identifier":"example.com"}]`,
		PolicyJSON: nil,
		FetchedAt:  "2026-12-10T00:00:00Z",
	}
	view, err := ROEFromRow(row, true)
	if err != nil {
		t.Fatalf("ROEFromRow: %v", err)
	}
	if view.Platform != "h1" || view.Handle != "alpha" || !view.Cached {
		t.Fatalf("meta wrong: %+v", view)
	}
	if view.Meta.Handle != "alpha" || view.Meta.Platform != "h1" {
		t.Fatalf("meta decode wrong: %+v", view)
	}
	scope, ok := view.Scope.([]any)
	if !ok || len(scope) != 1 {
		t.Fatalf("scope not decoded: %+v", view.Scope)
	}
	if view.Policy != nil {
		t.Fatalf("nil policy must stay nil: %+v", view.Policy)
	}
	row.PolicyJSON = strPtr("rules")
	view, err = ROEFromRow(row, true)
	if err != nil {
		t.Fatalf("ROEFromRow policy: %v", err)
	}
	if view.Policy == nil || *view.Policy != "rules" {
		t.Fatalf("policy lost: %+v", view.Policy)
	}
}

func TestROEFromRowRejectsMalformedMetaAndScope(t *testing.T) {
	if _, err := ROEFromRow(store.ROERow{MetaJSON: "not-json", ScopeJSON: "[]"}, false); err == nil {
		t.Fatal("malformed meta must fail")
	}
	if _, err := ROEFromRow(store.ROERow{MetaJSON: `{}`, ScopeJSON: "not-json"}, false); err == nil {
		t.Fatal("malformed scope must fail")
	}
}

func TestFilterProgramsSortsParsedTimestampsAndTies(t *testing.T) {
	rows := []store.ProgramRow{
		{Platform: "h1", Handle: "offset", StartedAcceptingAt: strPtr("2026-01-10T00:00:00+05:00")},
		{Platform: "h1", Handle: "utc", StartedAcceptingAt: strPtr("2026-01-09T23:00:00Z")},
		{Platform: "h1", Handle: "bad", StartedAcceptingAt: strPtr("not-a-date")},
		{Platform: "h1", Handle: "glued", StartedAcceptingAt: nil},
	}
	shown, _, err := FilterPrograms(rows, ProgramFilters{Sort: SortAge})
	if err != nil {
		t.Fatalf("FilterPrograms age: %v", err)
	}
	handles := []string{shown[0].Handle, shown[1].Handle, shown[2].Handle, shown[3].Handle}
	if !slices.Equal(handles, []string{"utc", "offset", "bad", "glued"}) {
		t.Fatalf("parsed age order wrong: %v", handles)
	}

	tied := []store.ProgramRow{
		{Platform: "h1", Handle: "Beta", StartedAcceptingAt: nil},
		{Platform: "h1", Handle: "alpha", StartedAcceptingAt: nil},
		{Platform: "h1", Handle: "beta", StartedAcceptingAt: nil},
	}
	shown, _, err = FilterPrograms(tied, ProgramFilters{Sort: SortHandle})
	if err != nil {
		t.Fatalf("FilterPrograms handle tie: %v", err)
	}
	handles = []string{shown[0].Handle, shown[1].Handle, shown[2].Handle}
	if !slices.Equal(handles, []string{"alpha", "Beta", "beta"}) {
		t.Fatalf("handle tie order not deterministic: %v", handles)
	}
}

func TestOptionsLimitOrDefault(t *testing.T) {
	options := Options{DefaultLimit: 7}
	if got := options.LimitOrDefault(0); got != 7 {
		t.Fatalf("zero limit = %d, want default", got)
	}
	if got := options.LimitOrDefault(-3); got != 7 {
		t.Fatalf("negative limit = %d, want default", got)
	}
	if got := options.LimitOrDefault(3); got != 3 {
		t.Fatalf("explicit limit = %d, want 3", got)
	}
}

func strPtr(value string) *string { return &value }
