package query

import (
	"encoding/json"
	"fmt"

	"github.com/forria/plata/internal/store"
)

// ROEView is the fetch_roe payload shape: one cached ROE document with
// its cache provenance. Scope is typed any for the same reason as
// Program.Extra: raw JSON must not be inferred as a byte array.
type ROEView struct {
	Platform  string  `json:"platform"`
	Handle    string  `json:"handle"`
	FetchedAt string  `json:"fetched_at"`
	Cached    bool    `json:"cached"`
	Meta      Program `json:"meta"`
	Policy    *string `json:"policy"`
	Scope     any     `json:"scope"`
}

// ROEFromRow decodes one cached ROE row into the wire view. Scope
// falls back to its raw JSON string when decoding fails so a malformed
// section stays inspectable instead of vanishing.
func ROEFromRow(row store.ROERow, cached bool) (ROEView, error) {
	meta := Program{}
	if err := json.Unmarshal([]byte(row.MetaJSON), &meta); err != nil {
		return ROEView{}, fmt.Errorf("decoding cached meta: %w", err)
	}
	var scope any
	if row.ScopeJSON != "" {
		if err := json.Unmarshal([]byte(row.ScopeJSON), &scope); err != nil {
			scope = row.ScopeJSON
		}
	}
	return ROEView{
		Platform:  row.Platform,
		Handle:    row.Handle,
		FetchedAt: row.FetchedAt,
		Cached:    cached,
		Meta:      meta,
		Policy:    row.PolicyJSON,
		Scope:     scope,
	}, nil
}
