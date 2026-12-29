package tui

import (
	"strings"
	"time"
)

const displayTimeLayout = "2006-01-02 15:04:05"

// formatDisplayTime renders one timestamp in the shared local display format.
func formatDisplayTime(value time.Time) string {
	if value.IsZero() {
		return "--"
	}
	return value.Local().Format(displayTimeLayout)
}

// parseStoredTimestamp accepts the UTC RFC3339 variants written by the store.
func parseStoredTimestamp(text string) (time.Time, bool) {
	if parsed, err := time.Parse(time.RFC3339Nano, text); err == nil {
		return parsed, true
	}
	if parsed, err := time.Parse(time.RFC3339, text); err == nil {
		return parsed, true
	}
	return time.Time{}, false
}

// formatTimestampString normalizes a stored timestamp for display and
// falls back to the sanitized raw value when parsing fails.
func formatTimestampString(raw string) string {
	cleaned := sanitizeText(strings.TrimSpace(raw))
	if cleaned == "" {
		return "--"
	}
	parsed, ok := parseStoredTimestamp(cleaned)
	if !ok {
		return cleaned
	}
	return formatDisplayTime(parsed)
}
