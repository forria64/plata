package query

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/forria/plata/internal/store"
)

// Sort vocabulary values.
const (
	SortAge    = "age"
	SortHandle = "handle"
	SortName   = "name"
)

// ValidSort reports whether the value is in the sort vocabulary.
func ValidSort(value string) bool {
	return slices.Contains([]string{SortAge, SortHandle, SortName}, value)
}

// Program is the wire shape of one cached program row: the common
// fields plus the platform-specific payload as raw JSON. Extra is
// typed any on purpose: the SDK's schema inference maps json.RawMessage
// to a byte array, which rejects the object and array payloads real
// platforms send.
type Program struct {
	Handle             string  `json:"handle"`
	Name               *string `json:"name"`
	Platform           string  `json:"platform"`
	SubmissionState    *string `json:"submission_state"`
	OffersBounties     bool    `json:"offers_bounties"`
	Currency           *string `json:"currency"`
	StartedAcceptingAt *string `json:"started_accepting_at"`
	Extra              any     `json:"extra,omitempty"`
}

// ProgramFromRow converts a store row to the wire shape.
func ProgramFromRow(row store.ProgramRow) Program {
	var extra any
	if row.ExtraJSON != "" {
		if err := json.Unmarshal([]byte(row.ExtraJSON), &extra); err != nil {
			extra = row.ExtraJSON
		}
	}
	return Program{
		Handle:             row.Handle,
		Name:               row.Name,
		Platform:           row.Platform,
		SubmissionState:    row.SubmissionState,
		OffersBounties:     row.OffersBounties,
		Currency:           row.Currency,
		StartedAcceptingAt: row.StartedAcceptingAt,
		Extra:              extra,
	}
}

// ProgramFilters carries the platform-agnostic list_programs filters.
type ProgramFilters struct {
	Query           string
	SubmissionState string
	OffersBounties  *bool
	StartedAfter    string
	StartedBefore   string
	Sort            string
	Limit           int
	// Unlimited returns every matching row and ignores Limit.
	Unlimited bool
}

// FilterPrograms applies the filters and sort, returning the filtered
// rows plus the untruncated match count. Undated programs are excluded
// when date bounds are set; the age sort places them last.
func FilterPrograms(rows []store.ProgramRow, filters ProgramFilters) (
	[]store.ProgramRow, int, error,
) {
	var after, before time.Time
	if filters.StartedAfter != "" {
		parsed, err := parseTimestamp(filters.StartedAfter)
		if err != nil {
			return nil, 0, fmt.Errorf("invalid started_after: %w", err)
		}
		after = parsed
	}
	if filters.StartedBefore != "" {
		parsed, err := parseTimestamp(filters.StartedBefore)
		if err != nil {
			return nil, 0, fmt.Errorf("invalid started_before: %w", err)
		}
		before = parsed
	}

	matched := make([]store.ProgramRow, 0, len(rows))
	for _, row := range rows {
		if filters.Query != "" && !queryMatches(row, filters.Query) {
			continue
		}
		if filters.SubmissionState != "" &&
			!strings.EqualFold(deref(row.SubmissionState), filters.SubmissionState) {
			continue
		}
		if filters.OffersBounties != nil && row.OffersBounties != *filters.OffersBounties {
			continue
		}
		if filters.StartedAfter != "" || filters.StartedBefore != "" {
			if !withinStartedBounds(row, after, before,
				filters.StartedAfter, filters.StartedBefore) {
				continue
			}
		}
		matched = append(matched, row)
	}

	sortPrograms(matched, filters.Sort)

	shown := matched
	if filters.Limit > 0 && len(matched) > filters.Limit {
		shown = matched[:filters.Limit]
	}
	return shown, len(matched), nil
}

// withinStartedBounds applies the date bounds; a program without a
// known start date is excluded when any bound is set.
func withinStartedBounds(
	row store.ProgramRow, after, before time.Time,
	startedAfter, startedBefore string,
) bool {
	if startedAfter == "" && startedBefore == "" {
		return true
	}
	if row.StartedAcceptingAt == nil || *row.StartedAcceptingAt == "" {
		return false
	}
	started, err := parseTimestamp(*row.StartedAcceptingAt)
	if err != nil {
		return false
	}
	if startedAfter != "" && started.Before(after) {
		return false
	}
	if startedBefore != "" && started.After(before) {
		return false
	}
	return true
}

func queryMatches(row store.ProgramRow, query string) bool {
	needle := strings.ToLower(query)
	if strings.Contains(strings.ToLower(row.Handle), needle) {
		return true
	}
	return strings.Contains(strings.ToLower(deref(row.Name)), needle)
}

func deref(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// sortPrograms orders the rows in place. age orders by
// started_accepting_at descending with undated programs last (the
// RFC3339 strings compare lexicographically); handle and name order
// ascending, null names last.
func sortPrograms(rows []store.ProgramRow, sort string) {
	switch sort {
	case SortHandle:
		slices.SortFunc(rows, func(a, b store.ProgramRow) int {
			return strings.Compare(strings.ToLower(a.Handle), strings.ToLower(b.Handle))
		})
	case SortName:
		slices.SortFunc(rows, func(a, b store.ProgramRow) int {
			aName, bName := deref(a.Name), deref(b.Name)
			switch {
			case aName == "" && bName != "":
				return 1
			case aName != "" && bName == "":
				return -1
			}
			return strings.Compare(strings.ToLower(aName), strings.ToLower(bName))
		})
	default:
		slices.SortStableFunc(rows, func(a, b store.ProgramRow) int {
			aStarted, bStarted := deref(a.StartedAcceptingAt), deref(b.StartedAcceptingAt)
			switch {
			case aStarted == "" && bStarted != "":
				return 1
			case aStarted != "" && bStarted == "":
				return -1
			}
			return strings.Compare(bStarted, aStarted)
		})
	}
}

// parseTimestamp accepts an ISO date (2026-01-31) or an RFC3339
// timestamp. Naive timestamps read as UTC.
func parseTimestamp(value string) (time.Time, error) {
	text := strings.TrimSpace(value)
	if parsed, err := time.Parse(time.RFC3339, text); err == nil {
		return parsed, nil
	}
	if parsed, err := time.Parse("2006-01-02", text); err == nil {
		return parsed, nil
	}
	if parsed, err := time.Parse("2006-01-02T15:04:05", text); err == nil {
		return parsed.UTC(), nil
	}
	return time.Time{}, fmt.Errorf("use an ISO date such as 2026-01-31, got %q", value)
}
