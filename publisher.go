package hnlive

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/tamnd/hn-live/card"
	"github.com/tamnd/hn-live/clickhouse"
	"github.com/tamnd/hn-live/hub"
	"github.com/tamnd/hn-live/stats"
)

// Publisher brings a dataset up to date and keeps it there. Only one should
// work on a dataset at a time. Its methods must not be called concurrently.
type Publisher struct {
	Name   string // the dataset's ID, for the card
	Repo   Repository
	Source Source
	Dir    string       // for temporary files and cached analytics
	From   stats.Month  // first month to publish, defaults to stats.FirstMonth
	Log    *slog.Logger // defaults to slog.Default()

	// Analytics adds statistics to the card if it is set, usually to the
	// method of a clickhouse.Client. It is called once a day.
	Analytics func(context.Context) (*clickhouse.Analytics, error)

	months []stats.MonthRow
	blocks []stats.BlockRow

	analytics      *clickhouse.Analytics
	analyticsAfter time.Time // when to fetch them again

	clock func() time.Time // replaced in tests
}

// Months returns the published months as of the last Sync or commit.
func (p *Publisher) Months() []stats.MonthRow { return slices.Clone(p.months) }

// Blocks returns the published live blocks as of the last Sync or commit.
func (p *Publisher) Blocks() []stats.BlockRow { return slices.Clone(p.blocks) }

// Sync loads what has been published from the repository. Call it before any
// of the other methods, except Run which does it by itself. A row in the CSV
// files whose Parquet file is missing is dropped, so the file gets published
// again.
func (p *Publisher) Sync(ctx context.Context) error {
	months, err := readCSV(ctx, p.Repo, stats.MonthsFile, stats.ReadMonths)
	if err != nil {
		return err
	}
	blocks, err := readCSV(ctx, p.Repo, stats.BlocksFile, stats.ReadBlocks)
	if err != nil {
		return err
	}
	exists := map[string]bool{}
	for _, dir := range []string{"data", "today"} {
		files, err := p.Repo.List(ctx, dir)
		if err != nil {
			return err
		}
		for _, file := range files {
			exists[file] = true
		}
	}
	recorded := len(months) + len(blocks)
	p.months = slices.DeleteFunc(months, func(r stats.MonthRow) bool { return !exists[r.Month.Path()] })
	p.blocks = slices.DeleteFunc(blocks, func(r stats.BlockRow) bool {
		return r.Count > 0 && !exists[stats.BlockPath(r.Start)]
	})
	if missing := recorded - len(p.months) - len(p.blocks); missing > 0 {
		p.log().Warn("some recorded files don't exist", "files", missing)
	}
	return nil
}

func readCSV[Row any](ctx context.Context, repo Repository, path string, read func(io.Reader) ([]Row, error)) ([]Row, error) {
	file, err := repo.Open(ctx, path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	rows, err := read(file)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return rows, nil
}

// PublishCard commits a fresh dataset card and nothing else.
func (p *Publisher) PublishCard(ctx context.Context) error {
	_, err := p.commit(ctx, "Update dataset card", nil, p.months, p.blocks)
	return err
}

// WriteCard writes the dataset card to w without publishing it.
func (p *Publisher) WriteCard(ctx context.Context, w io.Writer) error {
	return p.render(ctx, w, p.months, p.blocks)
}

func (p *Publisher) render(ctx context.Context, w io.Writer, months []stats.MonthRow, blocks []stats.BlockRow) error {
	return card.Render(w, card.Data{
		Repo:      p.Name,
		Months:    months,
		Blocks:    blocks,
		Analytics: p.currentAnalytics(ctx),
		Now:       p.now(),
	})
}

// commit publishes files together with the CSV files and card that describe
// them. The publisher's own rows only change if that works. It returns how
// long the upload took.
func (p *Publisher) commit(ctx context.Context, message string, ops []hub.Op, months []stats.MonthRow, blocks []stats.BlockRow) (time.Duration, error) {
	for _, file := range []struct {
		path  string
		write func(io.Writer) error
	}{
		{stats.MonthsFile, func(w io.Writer) error { return stats.WriteMonths(w, months) }},
		{stats.BlocksFile, func(w io.Writer) error { return stats.WriteBlocks(w, blocks) }},
		{"README.md", func(w io.Writer) error { return p.render(ctx, w, months, blocks) }},
	} {
		local := p.scratch(file.path)
		if err := writeFile(local, file.write); err != nil {
			return 0, err
		}
		ops = append(ops, hub.Put(file.path, local))
	}

	started := time.Now()
	url, err := p.Repo.Commit(ctx, message, ops)
	if err != nil {
		return 0, err
	}
	took := time.Since(started)
	p.months, p.blocks = months, blocks
	p.log().Info("committed", "message", message, "took", took.Round(time.Millisecond), "url", url)
	return took, nil
}

const (
	analyticsLifetime = 24 * time.Hour
	analyticsRetry    = time.Hour
)

// currentAnalytics returns the card's numbers, which are fetched once a day
// and kept in Dir between runs. The card does without them if they can't be
// fetched.
func (p *Publisher) currentAnalytics(ctx context.Context) *clickhouse.Analytics {
	cache := p.scratch("analytics.json")
	now := p.now()
	if p.analytics == nil {
		p.analytics, p.analyticsAfter = loadAnalytics(cache, p.analyticsAfter)
	}
	if p.Analytics == nil || now.Before(p.analyticsAfter) {
		return p.analytics
	}
	fresh, err := p.Analytics(ctx)
	if err != nil {
		p.log().Warn("card keeps its old numbers", "err", err)
		p.analyticsAfter = now.Add(analyticsRetry)
		return p.analytics
	}
	p.analytics, p.analyticsAfter = fresh, now.Add(analyticsLifetime)
	err = writeFile(cache, func(w io.Writer) error {
		return json.NewEncoder(w).Encode(cachedAnalytics{fresh, p.analyticsAfter})
	})
	if err != nil {
		p.log().Warn("can't cache the card's numbers", "err", err)
	}
	return fresh
}

type cachedAnalytics struct {
	Analytics *clickhouse.Analytics `json:"analytics"`
	Expires   time.Time             `json:"expires"`
}

func loadAnalytics(path string, otherwise time.Time) (*clickhouse.Analytics, time.Time) {
	var cached cachedAnalytics
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &cached) != nil || cached.Analytics == nil {
		return nil, otherwise
	}
	return cached.Analytics, cached.Expires
}

func writeFile(path string, write func(io.Writer) error) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	return errors.Join(write(f), f.Close())
}

func (p *Publisher) scratch(name string) string { return filepath.Join(p.Dir, name) }

func (p *Publisher) log() *slog.Logger { return cmp.Or(p.Log, slog.Default()) }

func (p *Publisher) now() time.Time {
	if p.clock != nil {
		return p.clock()
	}
	return time.Now().UTC()
}

func midnight(t time.Time) time.Time { return t.UTC().Truncate(24 * time.Hour) }

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
