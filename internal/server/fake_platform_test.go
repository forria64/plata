package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/forria64/plata/internal/platforms"
)

// fakePlatform is the scripted Platform the server tests run against:
// canned programs and ROE documents, a fetch counter, and a
// controllable failure mode.
type fakePlatform struct {
	name        string
	programs    []platforms.Program
	roeByHandle map[string]platforms.ROE
	health      platforms.Health
	healthErr   error
	programsErr error
	fetches     int
	roeFetches  map[string]int
	mu          sync.Mutex
}

func newFakePlatform(name string) *fakePlatform {
	return &fakePlatform{
		name:        name,
		health:      platforms.Health{Reachable: true, Authenticated: true, Detail: "ok"},
		roeByHandle: map[string]platforms.ROE{},
		roeFetches:  map[string]int{},
	}
}

func (f *fakePlatform) Name() string { return f.name }

func (f *fakePlatform) DisplayName() string {
	if f.name == "h1" {
		return "HACKER ONE"
	}
	return f.name
}

func (f *fakePlatform) Health(context.Context) (platforms.Health, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.healthErr != nil {
		return platforms.Health{}, f.healthErr
	}
	return f.health, nil
}

func (f *fakePlatform) Programs(context.Context) ([]platforms.Program, error) {
	f.mu.Lock()
	f.fetches++
	programs := f.programs
	programsErr := f.programsErr
	f.mu.Unlock()
	if programsErr != nil {
		return nil, programsErr
	}
	return programs, nil
}

func (f *fakePlatform) ROE(_ context.Context, handle string) (platforms.ROE, error) {
	f.mu.Lock()
	f.roeFetches[handle]++
	document, ok := f.roeByHandle[handle]
	f.mu.Unlock()
	if !ok {
		// Wrap the sentinel so errors.Is unwraps at the server
		// boundary, the same way the real client formats its errors.
		return platforms.ROE{}, fmt.Errorf("%s: %w", handle,
			platforms.ErrUnknownProgram)
	}
	document.Platform = f.name
	document.Handle = handle
	return document, nil
}

func (f *fakePlatform) fetchCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.fetches
}

func (f *fakePlatform) roeFetchCount(handle string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.roeFetches[handle]
}

func sampleProgram(platformName, handle string) platforms.Program {
	name := handle + " name"
	started := "2026-01-31T00:00:00Z"
	return platforms.Program{
		Platform:           platformName,
		Handle:             handle,
		Name:               &name,
		SubmissionState:    strPtr("open"),
		OffersBounties:     true,
		Currency:           strPtr("USD"),
		StartedAcceptingAt: &started,
		Extra:              json.RawMessage(`{"handle":"` + handle + `"}`),
	}
}

func sampleROE(platformName, handle string) platforms.ROE {
	return platforms.ROE{
		Platform: platformName,
		Handle:   handle,
		Meta:     sampleProgram(platformName, handle),
		Scope:    []platforms.ScopeAsset{{Identifier: handle + ".com", BountyEligible: true}},
	}
}

var errFakeTransport = errors.New("fake transport failure")
