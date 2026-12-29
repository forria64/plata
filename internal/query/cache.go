package query

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/forria/plata/internal/platforms"
	"github.com/forria/plata/internal/store"
)

// Cache is the lazy TTL layer over the store and the Platform
// interface: a call serves the cached batch when its timestamp is
// fresh, otherwise it fetches, replaces the batch in one transaction
// under one new timestamp, and reports the miss. Keyed mutexes
// serialize concurrent fetches per platform (program lists) and per
// platform+handle (ROE documents). A failed refresh never purges or
// degrades the cache; the error surfaces and the old rows stay.
type Cache struct {
	db  *store.SharedDB
	ttl time.Duration
	// Now is the clock seam (tests inject a fixed clock).
	Now func() time.Time

	mu           sync.Mutex
	programLocks map[string]*sync.Mutex
	roeLocks     map[string]*sync.Mutex
}

// NewCache builds the cache over an already-open shared database with
// the configured TTL.
func NewCache(db *store.SharedDB, ttlHours int) *Cache {
	return &Cache{
		db:           db,
		ttl:          time.Duration(ttlHours) * time.Hour,
		Now:          time.Now,
		programLocks: map[string]*sync.Mutex{},
		roeLocks:     map[string]*sync.Mutex{},
	}
}

// ProgramsResult is one list_programs payload's cache provenance.
type ProgramsResult struct {
	Rows      []store.ProgramRow
	FetchedAt string
	Cached    bool
}

// ROEResult is one fetch_roe payload's cache provenance.
type ROEResult struct {
	Row    store.ROERow
	Cached bool
}

// jsonMarshal marshals v; the helper keeps the cache file readable.
func jsonMarshal(v any) (string, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// lockFor returns the keyed mutex for one map, creating it under the
// registry lock.
func (c *Cache) lockFor(locks map[string]*sync.Mutex, key string) *sync.Mutex {
	c.mu.Lock()
	defer c.mu.Unlock()
	lock, ok := locks[key]
	if !ok {
		lock = &sync.Mutex{}
		locks[key] = lock
	}
	return lock
}

// Programs returns the platform's cached program batch, fetching and
// replacing it when the batch timestamp is absent or past the TTL.
// Staleness is evaluated once per platform, never per row: a batch
// always shares one timestamp, and a partially-applied upsert (a rolled
// back transaction) leaves the old timestamp and is simply refetched.
func (c *Cache) Programs(ctx context.Context, platform platforms.Platform) (
	ProgramsResult, error,
) {
	lock := c.lockFor(c.programLocks, platform.Name())
	lock.Lock()
	defer lock.Unlock()

	fetchedAt, err := c.db.OldestProgramFetch(ctx, platform.Name())
	if err != nil {
		return ProgramsResult{}, fmt.Errorf("%w: reading freshness: %w", ErrStorage, err)
	}
	if c.fresh(fetchedAt) {
		rows, listErr := c.db.ListPrograms(ctx, platform.Name())
		if listErr != nil {
			return ProgramsResult{}, fmt.Errorf("%w: listing programs: %w", ErrStorage, listErr)
		}
		return ProgramsResult{Rows: rows, FetchedAt: fetchedAt, Cached: true}, nil
	}

	programs, err := platform.Programs(ctx)
	if err != nil {
		return ProgramsResult{}, err
	}
	fetchedAt = c.Now().UTC().Format(time.RFC3339)
	rows := make([]store.ProgramRow, 0, len(programs))
	for _, program := range programs {
		extra := ""
		if len(program.Extra) > 0 {
			extra = string(program.Extra)
		}
		rows = append(rows, store.ProgramRow{
			Platform:           program.Platform,
			Handle:             program.Handle,
			Name:               program.Name,
			SubmissionState:    program.SubmissionState,
			OffersBounties:     program.OffersBounties,
			Currency:           program.Currency,
			StartedAcceptingAt: program.StartedAcceptingAt,
			ExtraJSON:          extra,
			FetchedAt:          fetchedAt,
		})
	}
	if err := c.db.ReplacePrograms(ctx, platform.Name(), rows, fetchedAt); err != nil {
		return ProgramsResult{}, fmt.Errorf("%w: replacing programs: %w", ErrStorage, err)
	}
	return ProgramsResult{Rows: rows, FetchedAt: fetchedAt, Cached: false}, nil
}

// ROE returns the program's cached ROE document, fetching and replacing
// it when the document timestamp is absent or past the TTL.
func (c *Cache) ROE(ctx context.Context, platform platforms.Platform, handle string) (
	ROEResult, error,
) {
	key := platform.Name() + "/" + handle
	lock := c.lockFor(c.roeLocks, key)
	lock.Lock()
	defer lock.Unlock()

	row, err := c.db.GetROE(ctx, platform.Name(), handle)
	switch {
	case err == nil && c.fresh(row.FetchedAt):
		return ROEResult{Row: row, Cached: true}, nil
	case err == nil || errors.Is(err, sql.ErrNoRows):
		// A miss and a stale row both read as refetch.
	default:
		return ROEResult{}, fmt.Errorf("%w: reading cached roe: %w", ErrStorage, err)
	}

	document, err := platform.ROE(ctx, handle)
	if err != nil {
		return ROEResult{}, err
	}
	fetchedAt := c.Now().UTC().Format(time.RFC3339)
	stored, err := storeROE(document, fetchedAt)
	if err != nil {
		return ROEResult{}, fmt.Errorf("%w: %w", ErrStorage, err)
	}
	if err := c.db.UpsertROE(ctx, stored); err != nil {
		return ROEResult{}, fmt.Errorf("%w: caching roe: %w", ErrStorage, err)
	}
	return ROEResult{Row: stored, Cached: false}, nil
}

// fresh reports whether the timestamp exists and sits inside the TTL.
// An unparseable timestamp reads as stale: the document is refetched
// rather than trusted.
func (c *Cache) fresh(fetchedAt string) bool {
	if fetchedAt == "" {
		return false
	}
	parsed, err := time.Parse(time.RFC3339, fetchedAt)
	if err != nil {
		return false
	}
	return c.Now().Sub(parsed) < c.ttl
}

// storeROE serializes the document into the store's row shape.
func storeROE(document platforms.ROE, fetchedAt string) (store.ROERow, error) {
	metaJSON, err := jsonMarshal(document.Meta)
	if err != nil {
		return store.ROERow{}, fmt.Errorf("serializing meta: %w", err)
	}
	scopeJSON, err := jsonMarshal(document.Scope)
	if err != nil {
		return store.ROERow{}, fmt.Errorf("serializing scope: %w", err)
	}
	row := store.ROERow{
		Platform:  document.Platform,
		Handle:    document.Handle,
		MetaJSON:  metaJSON,
		ScopeJSON: scopeJSON,
		FetchedAt: fetchedAt,
	}
	if document.Policy != nil {
		policy := *document.Policy
		row.PolicyJSON = &policy
	}
	return row, nil
}
