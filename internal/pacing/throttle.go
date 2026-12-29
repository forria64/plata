// Package pacing provides the shared token bucket used by platform
// clients so repeated requests respect the endpoint rate ceiling.
package pacing

import (
	"context"
	"errors"
	"time"

	"golang.org/x/time/rate"
)

// errReservationUnavailable reports a limiter configuration that
// cannot grant a single token.
var errReservationUnavailable = errors.New("pacing limiter reservation unavailable")

// Throttle is a token bucket that serializes callers pacing the same
// endpoint. Waiting for a turn honors context cancellation.
type Throttle struct {
	limiter *rate.Limiter
	sem     chan struct{}
}

// NewThrottle builds the bucket: requestsPerSecond with burst. A
// non-positive burst would make every Reserve fail, so it floors at
// one.
func NewThrottle(requestsPerSecond float64, burst int) *Throttle {
	if burst < 1 {
		burst = 1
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
	if !reserve.OK() {
		return errReservationUnavailable
	}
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
