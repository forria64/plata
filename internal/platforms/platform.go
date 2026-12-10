// Package platforms owns the vendor-neutral platform seam: the
// Platform interface, the shared record types, and the registry. One
// file per platform implements the interface with everything
// vendor-specific inside - auth, endpoints, pacing, projection. The
// server consumes the interface only; the composition root is the only
// place concrete platforms are named.
//
// The platform types are pure API results. Caching, staleness, and
// persistence live in the core (internal/server), so a platform file
// never touches the store.
package platforms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
)

// handlePattern is the accepted program handle shape. Handles end up in
// URL paths and database file names, so anything with separators or dot
// components is rejected outright.
var handlePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// ErrUnknownProgram marks a handle the platform does not know: a clean
// refusal, distinct from a transport failure.
var ErrUnknownProgram = errors.New("unknown program")

// ErrPaginationExhausted marks a paginated endpoint that never offered
// a short page within MaxPages: the listing is incomplete, so the fetch
// fails loudly instead of truncating.
var ErrPaginationExhausted = errors.New("pagination exhausted")

// AuthError marks a credentials failure (401/403): the secrets file
// needs attention, distinct from a platform outage.
type AuthError struct {
	StatusCode int
	Detail     string
}

// Error implements the error interface without echoing credentials.
func (e *AuthError) Error() string {
	return fmt.Sprintf("authentication failed (HTTP %d): %s",
		e.StatusCode, e.Detail)
}

// ValidateHandle reports whether the handle is safe as a URL path
// segment and a database path component.
func ValidateHandle(handle string) bool {
	return handlePattern.MatchString(handle)
}

// Program is one public bug bounty program in the common projection.
// Fields the platform does not carry stay nil; Extra holds the raw
// platform attribute payload for anything platform-specific.
type Program struct {
	Handle             string          `json:"handle"`
	Name               *string         `json:"name"`
	Platform           string          `json:"platform"`
	SubmissionState    *string         `json:"submission_state"`
	OffersBounties     bool            `json:"offers_bounties"`
	Currency           *string         `json:"currency"`
	StartedAcceptingAt *string         `json:"started_accepting_at"`
	Extra              json.RawMessage `json:"extra,omitempty"`
}

// ScopeAsset is one rule-of-engagement scope entry.
type ScopeAsset struct {
	Identifier         string  `json:"asset_identifier"`
	Type               *string `json:"asset_type"`
	BountyEligible     bool    `json:"bounty_eligible"`
	SubmissionEligible bool    `json:"submission_eligible"`
	MaxSeverity        *string `json:"max_severity"`
	Instruction        *string `json:"instruction"`
}

// Report is one disclosed-report digest entry in an ROE document.
type Report struct {
	Title       *string  `json:"title"`
	Severity    *string  `json:"severity"`
	Awarded     *float64 `json:"awarded"`
	DisclosedAt *string  `json:"disclosed_at"`
	URL         string   `json:"url"`
}

// ROE is one program's Rules of Engagement (ROE) document: program meta, the
// scope table, the disclosed-report digest, and the policy text where
// the platform exposes one. Cached as a unit under one TTL.
type ROE struct {
	Platform   string       `json:"platform"`
	Handle     string       `json:"handle"`
	Meta       Program      `json:"meta"`
	Scope      []ScopeAsset `json:"scope"`
	Hacktivity []Report     `json:"hacktivity"`
	Policy     *string      `json:"policy"`
}

// Health is one live platform probe outcome. A probe that ran always
// fills the fields; the error return is reserved for the platform being
// unregistered or misconfigured, never for the probe's own verdict.
type Health struct {
	Reachable     bool   `json:"reachable"`
	Authenticated bool   `json:"authenticated"`
	Detail        string `json:"detail"`
}

// Platform is the vendor-neutral API seam. Implementations are
// pure API callers: no caching, no store access.
type Platform interface {
	// Name is the platform identifier used in tool names and the
	// database.
	Name() string
	// Health verifies credentials and reachability live.
	Health(ctx context.Context) (Health, error)
	// Programs returns every public program on the platform.
	Programs(ctx context.Context) ([]Program, error)
	// ROE composes one program's Rules of Engagement (ROE) document.
	ROE(ctx context.Context, handle string) (ROE, error)
}

// Registry maps platform names to implementations. Construction fails
// on duplicate names: a collision is a wiring bug, not a runtime
// surprise.
type Registry struct {
	byName map[string]Platform
	all    []Platform
}

// NewRegistry builds the registry from the platform set.
func NewRegistry(platforms []Platform) (*Registry, error) {
	registry := &Registry{byName: make(map[string]Platform, len(platforms))}
	for _, platform := range platforms {
		name := platform.Name()
		if _, exists := registry.byName[name]; exists {
			return nil, fmt.Errorf("duplicate platform name %q", name)
		}
		registry.byName[name] = platform
		registry.all = append(registry.all, platform)
	}
	return registry, nil
}

// Get returns the named platform, or false.
func (r *Registry) Get(name string) (Platform, bool) {
	platform, ok := r.byName[name]
	return platform, ok
}

// Platforms returns every registered platform in registration order.
func (r *Registry) Platforms() []Platform {
	return r.all
}
