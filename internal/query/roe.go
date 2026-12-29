package query

import (
	"encoding/json"
	"fmt"

	"github.com/forria/plata/internal/store"
)

// ROEView is the fetch_roe payload shape: one cached ROE document with
// its cache provenance. Scope and Hacktivity are typed any for the
// same reason as Program.Extra: raw JSON must not be inferred as a
// byte array.
type ROEView struct {
	Platform   string  `json:"platform"`
	Handle     string  `json:"handle"`
	FetchedAt  string  `json:"fetched_at"`
	Cached     bool    `json:"cached"`
	Meta       Program `json:"meta"`
	Policy     *string `json:"policy"`
	Scope      any     `json:"scope"`
	Hacktivity any     `json:"hacktivity"`
}

// ROEFromRow decodes one cached ROE row into the wire view. Scope and
// Hacktivity fall back to their raw JSON strings when decoding fails so
// a malformed section stays inspectable instead of vanishing.
func ROEFromRow(row store.ROERow, cached bool) (ROEView, error) {
	meta := Program{}
	if err := json.Unmarshal([]byte(row.MetaJSON), &meta); err != nil {
		return ROEView{}, fmt.Errorf("decoding cached meta: %w", err)
	}
	var scope, hacktivity any
	for _, part := range []struct {
		raw  string
		dest *any
	}{
		{row.ScopeJSON, &scope},
		{row.HacktivityJSON, &hacktivity},
	} {
		if part.raw == "" {
			continue
		}
		if err := json.Unmarshal([]byte(part.raw), part.dest); err != nil {
			*part.dest = part.raw
		}
	}
	return ROEView{
		Platform:   row.Platform,
		Handle:     row.Handle,
		FetchedAt:  row.FetchedAt,
		Cached:     cached,
		Meta:       meta,
		Policy:     row.PolicyJSON,
		Scope:      scope,
		Hacktivity: hacktivity,
	}, nil
}
