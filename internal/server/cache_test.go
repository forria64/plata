package server

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/forria64/plata/internal/platforms"
	"github.com/forria64/plata/internal/query"
)

// cacheHarness builds the cache against a temp store and a fake
// platform with a controllable clock.
type cacheHarness struct {
	cache *query.Cache
	fake  *fakePlatform
}

func newCacheHarness(t *testing.T) *cacheHarness {
	h := newHarness(t)
	return &cacheHarness{cache: h.cache, fake: h.fake}
}

// TestCacheFirstFetchThenServe pins the TTL contract end to end: the
// first call fetches and reports cached=false, an immediate second call
// serves cached=true with zero extra fetches, and a clock jump past the
// TTL refetches.
func TestCacheFirstFetchThenServe(t *testing.T) {
	h := newCacheHarness(t)
	ctx := context.Background()

	first, err := h.cache.Programs(ctx, h.fake)
	if err != nil {
		t.Fatalf("first Programs: %v", err)
	}
	if first.Cached || len(first.Rows) != 3 {
		t.Fatalf("first call wrong: cached=%v rows=%d", first.Cached, len(first.Rows))
	}

	second, err := h.cache.Programs(ctx, h.fake)
	if err != nil {
		t.Fatalf("second Programs: %v", err)
	}
	if !second.Cached {
		t.Fatal("second call must serve the cache")
	}
	if h.fake.fetchCount() != 1 {
		t.Fatalf("fetches = %d, want 1", h.fake.fetchCount())
	}

	h.cache.Now = func() time.Time {
		return time.Date(2026, 12, 11, 13, 0, 0, 0, time.UTC)
	}
	third, err := h.cache.Programs(ctx, h.fake)
	if err != nil {
		t.Fatalf("third Programs: %v", err)
	}
	if third.Cached {
		t.Fatal("aged cache must refetch")
	}
	if h.fake.fetchCount() != 2 {
		t.Fatalf("fetches = %d, want 2 after the TTL jump", h.fake.fetchCount())
	}
}

// TestCacheFailedRefreshKeepsOldBatch pins the no-purge rule at the
// cache layer: the failed fetch surfaces, then a recovered platform
// refetches cleanly.
func TestCacheFailedRefreshKeepsOldBatch(t *testing.T) {
	h := newCacheHarness(t)
	ctx := context.Background()

	if _, err := h.cache.Programs(ctx, h.fake); err != nil {
		t.Fatal(err)
	}

	// Age the batch past the TTL: a fresh cache never fetches, so the
	// broken platform below would otherwise never be called.
	h.cache.Now = func() time.Time {
		return time.Date(2026, 12, 11, 13, 0, 0, 0, time.UTC)
	}
	h.fake.programsErr = errFakeTransport
	if _, err := h.cache.Programs(ctx, h.fake); !errors.Is(err, errFakeTransport) {
		t.Fatalf("failed refresh must surface: %v", err)
	}

	h.cache.Now = func() time.Time {
		return time.Date(2026, 12, 10, 12, 30, 0, 0, time.UTC)
	}
	kept, err := h.cache.Programs(ctx, h.fake)
	if err != nil {
		t.Fatalf("serving old batch after failure: %v", err)
	}
	if !kept.Cached || len(kept.Rows) != 3 {
		t.Fatalf("failed refresh must keep the old batch: cached=%v rows=%d",
			kept.Cached, len(kept.Rows))
	}
	h.cache.Now = func() time.Time {
		return time.Date(2026, 12, 11, 13, 0, 0, 0, time.UTC)
	}

	h.fake.programsErr = nil
	result, err := h.cache.Programs(ctx, h.fake)
	if err != nil {
		t.Fatalf("recovered refresh: %v", err)
	}
	if len(result.Rows) != 3 || result.Cached {
		t.Fatalf("recovered refresh wrong: cached=%v rows=%d",
			result.Cached, len(result.Rows))
	}
}

// TestCacheStampedeSingleFetch pins the keyed-mutex rule: concurrent
// calls against a stale cache produce exactly one fetch.
func TestCacheStampedeSingleFetch(t *testing.T) {
	h := newCacheHarness(t)
	h.cache.Now = func() time.Time {
		return time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	}

	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := h.cache.Programs(context.Background(), h.fake); err != nil {
				t.Errorf("concurrent Programs: %v", err)
			}
		}()
	}
	wg.Wait()
	if fetches := h.fake.fetchCount(); fetches != 1 {
		t.Fatalf("concurrent calls fetched %d times, want 1", fetches)
	}
}

// TestCacheROETTL pins the per-program ROE freshness: fresh serves, a
// TTL jump refetches, and a different handle has its own entry.
func TestCacheROETTL(t *testing.T) {
	h := newCacheHarness(t)
	ctx := context.Background()

	first, err := h.cache.ROE(ctx, h.fake, "alpha")
	if err != nil {
		t.Fatalf("first ROE: %v", err)
	}
	if first.Cached || first.Row.Handle != "alpha" {
		t.Fatalf("first ROE wrong: cached=%v", first.Cached)
	}
	second, err := h.cache.ROE(ctx, h.fake, "alpha")
	if err != nil {
		t.Fatal(err)
	}
	if !second.Cached || h.fake.roeFetchCount("alpha") != 1 {
		t.Fatalf("second ROE must serve the cache: cached=%v fetches=%d",
			second.Cached, h.fake.roeFetchCount("alpha"))
	}

	h.cache.Now = func() time.Time {
		return time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	}
	if _, err = h.cache.ROE(ctx, h.fake, "alpha"); err != nil {
		t.Fatal(err)
	}
	if h.fake.roeFetchCount("alpha") != 2 {
		t.Fatalf("aged ROE must refetch: %d", h.fake.roeFetchCount("alpha"))
	}
	h.fake.roeByHandle["beta"] = sampleROE("h1", "beta")
	other, err := h.cache.ROE(ctx, h.fake, "beta")
	if err != nil {
		t.Fatalf("beta ROE: %v", err)
	}
	if other.Cached || h.fake.roeFetchCount("beta") != 1 {
		t.Fatalf("different handle must have its own entry: cached=%v fetches=%d",
			other.Cached, h.fake.roeFetchCount("beta"))
	}
	if h.fake.roeFetchCount("alpha") != 2 {
		t.Fatalf("beta fetch must not touch alpha: %d", h.fake.roeFetchCount("alpha"))
	}
}

// TestCacheROEUnknownProgramPassesThrough pins that the unknown-program
// sentinel crosses the cache untouched: the refusal mapping is the
// server layer's job.
func TestCacheROEUnknownProgramPassesThrough(t *testing.T) {
	h := newCacheHarness(t)
	_, err := h.cache.ROE(context.Background(), h.fake, "ghost")
	if !errors.Is(err, platforms.ErrUnknownProgram) {
		t.Fatalf("unknown program must pass through: %v", err)
	}
}

func TestCacheEmptyBatchIsCached(t *testing.T) {
	h := newCacheHarness(t)
	h.fake.programs = nil
	ctx := context.Background()
	first, err := h.cache.Programs(ctx, h.fake)
	if err != nil {
		t.Fatalf("first Programs: %v", err)
	}
	if first.Cached || len(first.Rows) != 0 {
		t.Fatalf("first empty call wrong: cached=%v rows=%d", first.Cached, len(first.Rows))
	}
	second, err := h.cache.Programs(ctx, h.fake)
	if err != nil {
		t.Fatalf("second Programs: %v", err)
	}
	if !second.Cached || len(second.Rows) != 0 {
		t.Fatalf("empty batch must be cached: cached=%v rows=%d", second.Cached, len(second.Rows))
	}
	if h.fake.fetchCount() != 1 {
		t.Fatalf("fetches = %d, want 1", h.fake.fetchCount())
	}
}

func TestCacheFutureTimestampIsStale(t *testing.T) {
	h := newCacheHarness(t)
	ctx := context.Background()
	if _, err := h.cache.Programs(ctx, h.fake); err != nil {
		t.Fatal(err)
	}
	h.cache.Now = func() time.Time {
		return time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	}
	result, err := h.cache.Programs(ctx, h.fake)
	if err != nil {
		t.Fatal(err)
	}
	if result.Cached || h.fake.fetchCount() != 2 {
		t.Fatalf("future timestamp must be stale: cached=%v fetches=%d",
			result.Cached, h.fake.fetchCount())
	}
}
