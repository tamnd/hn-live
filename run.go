package hnlive

import (
	"context"
	"errors"
	"time"

	"github.com/tamnd/hn-live/hub"
	"github.com/tamnd/hn-live/stats"
)

// monthRetry is how long to leave months alone after one failed, so that live
// blocks don't have to wait for the same failing download every five minutes.
const monthRetry = 15 * time.Minute

// Run publishes what is missing and then a new block every five minutes, until
// the context is cancelled. Errors are logged and tried again in the next
// round. It always returns the context's error.
func (p *Publisher) Run(ctx context.Context) error {
	var (
		synced      bool
		monthsAfter time.Time
	)
	for {
		err := p.round(ctx, &synced, &monthsAfter)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		wait := untilNextBlock(p.now())
		if err != nil {
			// The failed commit may have gone through after all. Look at the
			// repository before building on top of it.
			synced = false
			var limit *hub.RateLimitError
			if errors.As(err, &limit) {
				wait = max(wait, limit.RetryAfter)
			}
			p.log().Error("round failed", "err", err, "retry_in", wait.Round(time.Second))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}

func (p *Publisher) round(ctx context.Context, synced *bool, monthsAfter *time.Time) error {
	if !*synced {
		if err := p.Sync(ctx); err != nil {
			return err
		}
		*synced = true
	}
	var monthErr error
	if !p.now().Before(*monthsAfter) {
		if monthErr = p.CatchUp(ctx); monthErr != nil {
			*monthsAfter = p.now().Add(monthRetry)
		}
		if ctx.Err() != nil || isRateLimit(monthErr) {
			return monthErr
		}
	}
	// A month that can't be updated is no reason to hold back new items.
	return errors.Join(monthErr, p.PublishBlocks(ctx))
}

// untilNextBlock returns how long it takes until the next block can be
// published.
func untilNextBlock(now time.Time) time.Duration {
	next := now.Add(-blockDelay).Truncate(stats.BlockLength).Add(stats.BlockLength + blockDelay)
	return next.Sub(now)
}
