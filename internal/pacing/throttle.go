// Package pacing provides the shared token bucket used by platform
// clients so repeated requests respect the endpoint rate ceiling.
package pacing

import (
	"context"
	"math"
	"time"

	"golang.org/x/time/rate"
)

// Throttle is a token bucket that serializes callers pacing the same
// endpoint. Waiting for a turn honors context cancellation.
type Throttle struct {
	limiter *rate.Limiter
	sem     chan struct{}
}

// NewThrottle builds the bucket: requestsPerSecond with burst. A
// non-positive burst would make every Reserve fail, so it floors at
// one. An invalid rate is replaced with one request per second so the
// limiter never turns into an unbounded or infinite bucket.
func NewThrottle(requestsPerSecond float64, burst int) *Throttle {
	if burst < 1 {
		burst = 1
	}
	if requestsPerSecond <= 0 || math.IsNaN(requestsPerSecond) ||
		math.IsInf(requestsPerSecond, 0) {
		requestsPerSecond = 1
	}
	return &Throttle{
		limiter: rate.NewLimiter(rate.Limit(requestsPerSecond), burst),
		sem:     make(chan struct{}, 1),
	}
}

// Wait blocks until one token is available or the context is done.
func (t *Throttle) Wait(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case t.sem <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-t.sem }()
	if err := ctx.Err(); err != nil {
		return err
	}
	reserve := t.limiter.Reserve()
	delay := reserve.Delay()
	if delay <= 0 {
		return nil
	}
	if err := waitThrottle(ctx, delay); err != nil {
		reserve.Cancel()
		return err
	}
	return nil
}

func waitThrottle(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
