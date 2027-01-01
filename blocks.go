package hnlive

import (
	"cmp"
	"context"
	"fmt"
	"iter"
	"os"
	"slices"
	"time"

	"github.com/tamnd/hn-live/hn"
	"github.com/tamnd/hn-live/hub"
	"github.com/tamnd/hn-live/parquet"
	"github.com/tamnd/hn-live/stats"
)

const (
	// blockDelay is how long after its end a block is fetched. Hacker News now
	// and then takes a moment to show a new item.
	blockDelay = 30 * time.Second

	// recheck is how many older blocks are fetched again with each new one, to
	// add items that took longer than that.
	recheck = 2

	// maxGap is the longest gap that is filled with live blocks. Anything older
	// has to wait for the monthly file.
	maxGap = 24 * time.Hour
)

// PublishBlocks publishes all live blocks that are complete but missing, in
// one commit. Recent blocks that have gained items are replaced.
func (p *Publisher) PublishBlocks(ctx context.Context) error {
	now := p.now()
	published := map[time.Time]int{}
	for i, row := range p.blocks {
		published[row.Start] = i
	}

	end := now.Add(-blockDelay).Truncate(stats.BlockLength)
	oldest := p.liveSince(now)
	from := end.Add(-(recheck + 1) * stats.BlockLength)
	complete := true
	for start := oldest; start.Before(end); start = start.Add(stats.BlockLength) {
		if _, ok := published[start]; !ok {
			from = earlier(from, start)
			complete = false
			break
		}
	}
	if complete {
		return nil
	}
	from = later(from, oldest)

	started := time.Now()
	byBlock, err := p.fetchBlocks(ctx, from, end)
	if err != nil {
		return err
	}
	fetch := time.Since(started)

	dir, err := os.MkdirTemp(p.Dir, "blocks-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	blocks := slices.Clone(p.blocks)
	var (
		ops     []hub.Op
		changed []int // indexes in blocks
		count   int64
	)
	for start := from; start.Before(end); start = start.Add(stats.BlockLength) {
		items := byBlock[start]
		index, ok := published[start]
		if ok && int64(len(items)) <= blocks[index].Count {
			continue
		}
		row := stats.BlockRow{Start: start, File: stats.File{Fetch: fetch, CommittedAt: now}}
		if len(items) > 0 {
			local := fmt.Sprintf("%s/%d.parquet", dir, start.Unix())
			if row.File, err = writeBlock(ctx, local, items, fetch, now); err != nil {
				return err
			}
			ops = append(ops, hub.Put(stats.BlockPath(start), local))
		}
		if !ok {
			index = len(blocks)
			blocks = append(blocks, row)
		} else {
			blocks[index] = row
		}
		changed = append(changed, index)
		count += row.Count
	}

	newest := end.Add(-stats.BlockLength)
	message := fmt.Sprintf("Add %s (%d items)", newest.Format("2006-01-02 15:04"), count)
	if len(changed) > 1 {
		message = fmt.Sprintf("Add %d blocks up to %s (%d items)", len(changed), newest.Format("2006-01-02 15:04"), count)
	}
	took, err := p.commit(ctx, message, ops, p.months, blocks)
	if err != nil {
		return err
	}
	for _, index := range changed {
		p.blocks[index].Commit = took
	}
	return nil
}

// fetchBlocks returns the items created in [from, end) by the start of their
// block.
func (p *Publisher) fetchBlocks(ctx context.Context, from, end time.Time) (map[time.Time][]hn.Item, error) {
	first, err := p.Source.FirstSince(ctx, from)
	if err != nil {
		return nil, err
	}
	last, err := p.Source.FirstSince(ctx, end)
	if err != nil {
		return nil, err
	}
	blocks := map[time.Time][]hn.Item{}
	for item, err := range p.Source.Items(ctx, first, last) {
		if err != nil {
			return nil, err
		}
		start := item.Time.Truncate(stats.BlockLength)
		blocks[start] = append(blocks[start], item)
	}
	return blocks, nil
}

func writeBlock(ctx context.Context, path string, items []hn.Item, fetch time.Duration, now time.Time) (stats.File, error) {
	if err := parquet.Write(ctx, path, all(items)); err != nil {
		return stats.File{}, err
	}
	info, err := parquet.Inspect(ctx, path)
	return describe(info, fetch, now), err
}

func all(items []hn.Item) iter.Seq2[hn.Item, error] {
	return func(yield func(hn.Item, error) bool) {
		for _, item := range items {
			if !yield(item, nil) {
				return
			}
		}
	}
}

// liveSince returns where the monthly files end and the live blocks begin.
func (p *Publisher) liveSince(now time.Time) time.Time {
	limit := midnight(now).Add(-maxGap)
	if len(p.months) == 0 {
		return midnight(now)
	}
	newest := slices.MaxFunc(p.months, func(a, b stats.MonthRow) int { return a.Month.Compare(b.Month) })
	return later(limit, coverage(newest.Month, newest.CommittedAt))
}

// Leftovers returns live blocks that are in the repository but not in its CSV
// file. Nothing will ever replace or delete them, and they repeat items from
// the monthly files. Blocks from the last day are not reported because another
// Publisher may have just added them.
func (p *Publisher) Leftovers(ctx context.Context) ([]string, error) {
	files, err := p.Repo.List(ctx, "today")
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, row := range p.blocks {
		known[stats.BlockPath(row.Start)] = true
	}
	limit := p.now().Add(-maxGap)
	var leftovers []string
	for _, file := range files {
		start, err := stats.ParseBlockPath(file)
		if err == nil && start.Before(limit) && !known[file] {
			leftovers = append(leftovers, file)
		}
	}
	slices.Sort(leftovers)
	return leftovers, nil
}

// Prune deletes files found by Leftovers.
func (p *Publisher) Prune(ctx context.Context, files []string) error {
	if len(files) == 0 {
		return nil
	}
	var ops []hub.Op
	for _, file := range files {
		ops = append(ops, hub.Delete(file))
	}
	noun := "blocks"
	if len(files) == 1 {
		noun = "block"
	}
	url, err := p.Repo.Commit(ctx, fmt.Sprintf("Remove %d old live %s", len(files), noun), ops)
	if err != nil {
		return err
	}
	p.log().Info("pruned", "files", len(files), "url", cmp.Or(url, "none"))
	return nil
}
