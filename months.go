package hnlive

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"time"

	"github.com/tamnd/hn-live/hub"
	"github.com/tamnd/hn-live/parquet"
	"github.com/tamnd/hn-live/stats"
)

// settleTime is how long items keep changing. New stories collect points and
// comments, and some items are flagged or deleted. So each update fetches the
// items again that were newer than this at the previous one, and a month gets
// one more update two days after its end.
const settleTime = 48 * time.Hour

// Due returns the months that need an update, oldest first. Those are the
// months that were never published, the current month if its file doesn't
// reach up to last midnight, and a finished month that has settled since it
// was published.
func (p *Publisher) Due() []stats.Month {
	now := p.now()
	published := map[stats.Month]time.Time{}
	for _, row := range p.months {
		published[row.Month] = row.CommittedAt
	}
	first := p.From
	if first == (stats.Month{}) {
		first = stats.FirstMonth
	}
	var due []stats.Month
	for m := first; coverage(m, now).After(m.Start()); m = m.Next() {
		at, ok := published[m]
		settled := m.End().Add(settleTime)
		if !ok || at.Before(coverage(m, now)) || at.Before(settled) && !now.Before(settled) {
			due = append(due, m)
		}
	}
	return due
}

// coverage returns the time up to which a month's file published at now has
// items. That is the month's end, or last midnight in the current month.
func coverage(m stats.Month, now time.Time) time.Time { return earlier(m.End(), midnight(now)) }

// CatchUp updates every month that is due, one commit each. If a month fails
// it goes on with the next one and returns all errors at the end.
func (p *Publisher) CatchUp(ctx context.Context) error {
	var failed []error
	for _, m := range p.Due() {
		err := p.publishMonth(ctx, m)
		if err == nil {
			continue
		}
		failed = append(failed, fmt.Errorf("%s: %w", m, err))
		if ctx.Err() != nil || isRateLimit(err) {
			break
		}
		p.log().Error("month failed", "month", m, "err", err)
	}
	return errors.Join(failed...)
}

func isRateLimit(err error) bool {
	var limit *hub.RateLimitError
	return errors.As(err, &limit)
}

func (p *Publisher) publishMonth(ctx context.Context, m stats.Month) error {
	now := p.now()
	until := coverage(m, now)
	index := slices.IndexFunc(p.months, func(r stats.MonthRow) bool { return r.Month == m })
	var old stats.MonthRow
	if index >= 0 {
		old = p.months[index]
	}

	started := time.Now()
	local := p.scratch(m.String() + ".parquet")
	defer func() { _ = os.Remove(local) }()
	if err := p.fetchMonth(ctx, m, old, until, local); err != nil {
		return err
	}
	info, err := parquet.Inspect(ctx, local)
	if err != nil {
		return err
	}
	row := stats.MonthRow{Month: m, File: describe(info, time.Since(started), now)}

	// An update adds items and never loses any.
	if info.Rows < old.Count {
		return fmt.Errorf("only %d items, but %d are published already", info.Rows, old.Count)
	}
	months := slices.Clone(p.months)
	if index < 0 {
		index = len(months)
		months = append(months, row)
	} else {
		months[index] = row
	}

	ops := []hub.Op{hub.Put(m.Path(), local)}
	var blocks []stats.BlockRow
	for _, block := range p.blocks {
		if block.Start.Before(m.Start()) || !block.Start.Before(until) {
			blocks = append(blocks, block)
		} else if block.Count > 0 {
			ops = append(ops, hub.Delete(stats.BlockPath(block.Start)))
		}
	}

	message := fmt.Sprintf("Update %s (%d items)", m, info.Rows)
	took, err := p.commit(ctx, message, ops, months, blocks)
	if err != nil {
		return err
	}
	// The upload time is only known now. It is published with the next commit.
	p.months[index].Commit = took
	return nil
}

// fetchMonth writes the items of a month up to a point in time to a file. If
// the month has been published before, only items that are new or hadn't
// settled then are fetched and merged into the published file.
func (p *Publisher) fetchMonth(ctx context.Context, m stats.Month, old stats.MonthRow, until time.Time, path string) error {
	since := m.Start()
	if old.Count > 0 {
		since = later(since, coverage(m, old.CommittedAt).Add(-settleTime))
	}
	from, err := p.Source.FirstSince(ctx, since)
	if err != nil {
		return err
	}
	to, err := p.Source.FirstSince(ctx, until)
	if err != nil {
		return err
	}
	if old.Count > 0 {
		from = min(from, uint32(old.HighestID)+1)
	}
	p.log().Info("fetching items", "month", m, "items", to-from, "published", old.Count)
	if err := parquet.Write(ctx, path, p.Source.Items(ctx, from, to)); err != nil {
		return err
	}
	if old.Count == 0 {
		return nil
	}
	published := path + ".published"
	defer func() { _ = os.Remove(published) }()
	if err := p.download(ctx, m.Path(), published); err != nil {
		return err
	}
	return parquet.Merge(ctx, path, published, path)
}

func (p *Publisher) download(ctx context.Context, path, local string) error {
	file, err := p.Repo.Open(ctx, path)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	return writeFile(local, func(w io.Writer) error {
		_, err := io.Copy(w, file)
		return err
	})
}

func describe(info parquet.Info, fetch time.Duration, at time.Time) stats.File {
	return stats.File{
		LowestID:    info.LowestID,
		HighestID:   info.HighestID,
		Count:       info.Rows,
		Fetch:       fetch,
		Bytes:       info.Bytes,
		CommittedAt: at,
	}
}
