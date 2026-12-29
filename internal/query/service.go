package query

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/forria64/plata/internal/platforms"
)

// Sentinel errors the tool boundary maps to its closed refusal and
// failure vocabulary.
var (
	ErrUnknownPlatform   = errors.New("unknown platform")
	ErrUnknownProgram    = errors.New("unknown program")
	ErrInvalidHandle     = errors.New("invalid handle")
	ErrInvalidInput      = errors.New("invalid input")
	ErrInvalidVocabulary = errors.New("invalid vocabulary")
	ErrPlatformDisabled  = errors.New("platform disabled")
	ErrStorage           = errors.New("storage")
)

// PlatformStatus is one platform's live probe row. A disabled platform
// lists unprobed with null status fields.
type PlatformStatus struct {
	Name          string `json:"name"`
	DisplayName   string `json:"display_name"`
	Enabled       bool   `json:"enabled"`
	Reachable     *bool  `json:"reachable"`
	Authenticated *bool  `json:"authenticated"`
	Detail        string `json:"detail"`
}

// PlatformList is the list_platforms read model.
type PlatformList struct {
	CheckedAt string           `json:"checked_at"`
	Platforms []PlatformStatus `json:"platforms"`
}

// ProgramList is the list_programs read model.
type ProgramList struct {
	Platform  string    `json:"platform"`
	FetchedAt string    `json:"fetched_at"`
	Cached    bool      `json:"cached"`
	Count     int       `json:"count"`
	Programs  []Program `json:"programs"`
}

// Service is the shared read path for both MCP tools and the TUI.
type Service struct {
	registry *platforms.Registry
	enabled  map[string]bool
	cache    *Cache
	options  Options
	// Now is the clock seam; tests may replace it.
	Now func() time.Time
}

// NewService builds the shared read service.
func NewService(
	registry *platforms.Registry,
	enabled map[string]bool,
	cache *Cache,
	options Options,
) *Service {
	return &Service{
		registry: registry,
		enabled:  enabled,
		cache:    cache,
		options:  options,
		Now:      time.Now,
	}
}

// Platforms probes every configured platform live; disabled platforms
// list unprobed.
func (s *Service) Platforms(ctx context.Context) (PlatformList, error) {
	out := PlatformList{
		CheckedAt: s.Now().UTC().Format(time.RFC3339),
		Platforms: make([]PlatformStatus, 0, len(s.registry.Platforms())),
	}
	for _, platform := range s.registry.Platforms() {
		status := PlatformStatus{
			Name:        platform.Name(),
			DisplayName: platform.DisplayName(),
			Enabled:     s.enabled[platform.Name()],
			Detail:      "disabled",
		}
		if status.Enabled {
			health, err := platform.Health(ctx)
			if err != nil {
				if ctx.Err() != nil {
					return PlatformList{}, fmt.Errorf("probing %s: %w", platform.Name(), err)
				}
				reachable := false
				authenticated := false
				status.Reachable = &reachable
				status.Authenticated = &authenticated
				status.Detail = err.Error()
			} else {
				reachable := health.Reachable
				authenticated := health.Authenticated
				status.Reachable = &reachable
				status.Authenticated = &authenticated
				status.Detail = health.Detail
			}
		}
		out.Platforms = append(out.Platforms, status)
	}
	return out, nil
}

// Programs resolves the platform and returns the filtered program
// board from the lazy cache.
func (s *Service) Programs(
	ctx context.Context, platformName string, filters ProgramFilters,
) (ProgramList, error) {
	platform, ok := s.registry.Get(platformName)
	if !ok {
		return ProgramList{}, fmt.Errorf("%w: %q", ErrUnknownPlatform, platformName)
	}
	if !s.enabled[platform.Name()] {
		return ProgramList{}, fmt.Errorf("%w: %q", ErrPlatformDisabled, platformName)
	}
	if filters.Sort != "" && !ValidSort(filters.Sort) {
		return ProgramList{}, fmt.Errorf("%w: unknown sort %q; valid values: %s",
			ErrInvalidVocabulary, filters.Sort, sortVocabularyText())
	}
	if filters.Limit < 0 {
		return ProgramList{}, fmt.Errorf("%w: limit must be zero or positive", ErrInvalidInput)
	}
	if err := ValidateProgramFilters(filters); err != nil {
		return ProgramList{}, fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	result, err := s.cache.Programs(ctx, platform)
	if err != nil {
		return ProgramList{}, err
	}
	if filters.Unlimited {
		filters.Limit = 0
	} else {
		filters.Limit = s.options.LimitOrDefault(filters.Limit)
	}
	shown, count, err := FilterPrograms(result.Rows, filters)
	if err != nil {
		return ProgramList{}, fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	programs := make([]Program, 0, len(shown))
	for _, row := range shown {
		programs = append(programs, ProgramFromRow(row))
	}
	return ProgramList{
		Platform:  platform.Name(),
		FetchedAt: result.FetchedAt,
		Cached:    result.Cached,
		Count:     count,
		Programs:  programs,
	}, nil
}

// ROE resolves the platform and handle and returns one cached ROE
// document.
func (s *Service) ROE(
	ctx context.Context, platformName, handle string,
) (ROEView, error) {
	platform, ok := s.registry.Get(platformName)
	if !ok {
		return ROEView{}, fmt.Errorf("%w: %q", ErrUnknownPlatform, platformName)
	}
	if !s.enabled[platform.Name()] {
		return ROEView{}, fmt.Errorf("%w: %q", ErrPlatformDisabled, platformName)
	}
	if !platforms.ValidateHandle(handle) {
		return ROEView{}, fmt.Errorf("%w: %q", ErrInvalidHandle, handle)
	}
	result, err := s.cache.ROE(ctx, platform, handle)
	if err != nil {
		if errors.Is(err, platforms.ErrUnknownProgram) {
			return ROEView{}, fmt.Errorf("%w: %s on %s", ErrUnknownProgram, handle, platformName)
		}
		return ROEView{}, err
	}
	view, err := ROEFromRow(result.Row, result.Cached)
	if err != nil {
		return ROEView{}, fmt.Errorf("%w: %w", ErrStorage, err)
	}
	return view, nil
}
