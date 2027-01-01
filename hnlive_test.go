package hnlive

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"iter"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/tamnd/hn-live/clickhouse"
	"github.com/tamnd/hn-live/hn"
	"github.com/tamnd/hn-live/hub"
	"github.com/tamnd/hn-live/parquet"
	"github.com/tamnd/hn-live/stats"
)

// site is a pretend Hacker News where somebody posts every minute, starting
// with item 1 at the opening.
type site struct {
	now      func() time.Time
	down     error // returned for items older than a day
	hidden   func(hn.Item) bool
	score    int32 // of every item
	requests int   // calls to Items
	fetched  int   // items returned by it
}

var opening = date(2026, 11, 1, 0, 0)

func date(year int, month time.Month, day, hour, minute int) time.Time {
	return time.Date(year, month, day, hour, minute, 0, 0, time.UTC)
}

func (s *site) FirstSince(_ context.Context, t time.Time) (uint32, error) {
	t = later(opening, earlier(t, s.now()))
	return uint32((t.Sub(opening)+time.Minute-1)/time.Minute) + 1, nil
}

func (s *site) Items(_ context.Context, from, to uint32) iter.Seq2[hn.Item, error] {
	s.requests++
	return func(yield func(hn.Item, error) bool) {
		for id := from; id < to; id++ {
			at := opening.Add(time.Duration(id-1) * time.Minute)
			if s.down != nil && at.Before(s.now().Add(-24*time.Hour)) {
				yield(hn.Item{}, s.down)
				return
			}
			item := hn.Item{ID: id, Type: hn.Story, Time: at, Title: "Story", Score: s.score}
			if s.hidden != nil && s.hidden(item) {
				continue
			}
			s.fetched++
			if !yield(item, nil) {
				return
			}
		}
	}
}

// repo is a Folder that remembers commit messages and can refuse commits.
type repo struct {
	Folder
	messages []string
	refuse   error
}

func (r *repo) Commit(ctx context.Context, message string, ops []hub.Op) (string, error) {
	if r.refuse != nil {
		return "", r.refuse
	}
	r.messages = append(r.messages, message)
	return r.Folder.Commit(ctx, message, ops)
}

type world struct {
	*testing.T
	site *site
	repo *repo
	now  time.Time
	p    *Publisher
}

func newWorld(t *testing.T, now time.Time) *world {
	w := &world{T: t, repo: &repo{Folder: Folder(t.TempDir())}, now: now}
	w.site = &site{now: func() time.Time { return w.now }}
	w.restart()
	return w
}

// restart makes a new publisher with an empty folder, as on another machine.
func (w *world) restart() {
	w.Helper()
	w.p = &Publisher{
		Name: "me/news", Repo: w.repo, Source: w.site, Dir: w.TempDir(),
		From: stats.MonthOf(opening), Log: slog.New(slog.DiscardHandler),
		clock: func() time.Time { return w.now },
	}
	w.must(w.p.Sync(w.Context()))
}

func (w *world) must(err error) {
	w.Helper()
	if err != nil {
		w.Fatal(err)
	}
}

func (w *world) files(dir string) []string {
	w.Helper()
	files, err := w.repo.List(w.Context(), dir)
	w.must(err)
	return files
}

func (w *world) rows(path string) int64 {
	w.Helper()
	info, err := parquet.Inspect(w.Context(), filepath.Join(string(w.repo.Folder), path))
	w.must(err)
	return info.Rows
}

// scores returns the lowest and highest score in a file.
func (w *world) scores(path string) (lowest, highest int) {
	w.Helper()
	db, err := sql.Open("duckdb", "")
	w.must(err)
	defer func() { _ = db.Close() }()
	file := filepath.Join(string(w.repo.Folder), path)
	w.must(db.QueryRow("SELECT min(score), max(score) FROM read_parquet(?)", file).Scan(&lowest, &highest))
	return lowest, highest
}

// publishEvening publishes the blocks of a day on which nobody posts before
// 23:30. That is a lot quicker than a whole day of files.
func (w *world) publishEvening() {
	w.Helper()
	evening := midnight(w.now).Add(23*time.Hour + 30*time.Minute)
	w.site.hidden = func(item hn.Item) bool { return item.Time.Before(evening) }
	w.must(w.p.PublishBlocks(w.Context()))
	w.site.hidden = nil
}

func (w *world) expectDue(want ...string) {
	w.Helper()
	var got []string
	for _, month := range w.p.Due() {
		got = append(got, month.String())
	}
	if !slices.Equal(got, want) {
		w.Errorf("due months = %q, want %q", got, want)
	}
}

const (
	day      = 24 * 60 // items
	november = 30 * day
	december = 31 * day
)

func TestCatchUp(t *testing.T) {
	w := newWorld(t, date(2026, 12, 3, 10, 0))
	w.expectDue("2026-11", "2026-12")
	w.must(w.p.CatchUp(t.Context()))
	w.expectDue()

	if got := w.rows("data/2026/2026-11.parquet"); got != november {
		t.Errorf("November has %d items, want %d", got, november)
	}
	if got := w.rows("data/2026/2026-12.parquet"); got != 2*day {
		t.Errorf("December has %d items, want the %d of two full days", got, 2*day)
	}
	want := []string{"Update 2026-11 (43200 items)", "Update 2026-12 (2880 items)"}
	if !slices.Equal(w.repo.messages, want) {
		t.Errorf("commits = %q, want %q", w.repo.messages, want)
	}
	card, err := os.ReadFile(filepath.Join(string(w.repo.Folder), "README.md"))
	w.must(err)
	if !bytes.Contains(card, []byte("46,080")) {
		t.Error("the card doesn't have the total")
	}
}

func TestMonthIsUpdatedUntilItSettles(t *testing.T) {
	w := newWorld(t, date(2026, 12, 1, 0, 1))
	w.must(w.p.CatchUp(t.Context()))
	w.expectDue()
	for _, step := range []struct {
		day int
		due []string
	}{
		{2, []string{"2026-12"}},
		{3, []string{"2026-11", "2026-12"}}, // November once more
		{4, []string{"2026-12"}},
	} {
		w.now = date(2026, 12, step.day, 0, 1)
		w.expectDue(step.due...)
		w.must(w.p.CatchUp(t.Context()))
		w.expectDue()
	}
}

// Only the new day and the two days that hadn't settled before are fetched.
func TestUpdateFetchesOnlyRecentItems(t *testing.T) {
	w := newWorld(t, date(2026, 12, 20, 0, 1))
	w.must(w.p.CatchUp(t.Context()))
	w.restart()
	w.site.fetched, w.site.score = 0, 9
	w.now = date(2026, 12, 21, 0, 1)
	w.must(w.p.CatchUp(t.Context()))
	if w.site.fetched != 3*day {
		t.Errorf("fetched %d items, want the %d of three days", w.site.fetched, 3*day)
	}
	const path = "data/2026/2026-12.parquet"
	if got := w.rows(path); got != 20*day {
		t.Errorf("December has %d items, want %d", got, 20*day)
	}
	if lowest, highest := w.scores(path); lowest != 0 || highest != 9 {
		t.Errorf("scores are %d to %d, want 0 for old and 9 for recent items", lowest, highest)
	}
}

// A publisher that was off for a while fetches what it missed, and the last
// two days before that again.
func TestUpdateFillsGap(t *testing.T) {
	w := newWorld(t, date(2026, 11, 22, 9, 0))
	w.must(w.p.CatchUp(t.Context()))
	w.site.fetched = 0
	w.now = date(2026, 12, 31, 9, 0)
	w.must(w.p.CatchUp(t.Context()))
	if got, want := w.site.fetched, 11*day+30*day; got != want {
		t.Errorf("fetched %d items, want %d", got, want)
	}
	if got := w.rows("data/2026/2026-11.parquet"); got != november {
		t.Errorf("November has %d items, want %d", got, november)
	}
	if got := w.rows("data/2026/2026-12.parquet"); got != 30*day {
		t.Errorf("December has %d items, want %d", got, 30*day)
	}
}

func TestUpdateKeepsItemsThatVanish(t *testing.T) {
	w := newWorld(t, date(2026, 12, 1, 0, 1))
	w.must(w.p.CatchUp(t.Context()))
	w.now = date(2026, 12, 3, 0, 1)
	w.site.hidden = func(item hn.Item) bool { return item.ID > november-100 && item.ID <= november }
	w.must(w.p.CatchUp(t.Context()))
	if got := w.rows("data/2026/2026-11.parquet"); got != november {
		t.Errorf("November has %d items, want %d", got, november)
	}
}

func TestPublishBlocks(t *testing.T) {
	w := newWorld(t, date(2026, 12, 3, 0, 11))
	w.must(w.p.CatchUp(t.Context()))
	w.must(w.p.PublishBlocks(t.Context()))
	want := []string{"today/2026/12/03/00/00.parquet", "today/2026/12/03/00/05.parquet"}
	if got := w.files("today"); !slices.Equal(got, want) {
		t.Errorf("blocks = %q, want %q", got, want)
	}

	// 00:10 isn't over for long enough at 00:15:20.
	w.now = date(2026, 12, 3, 0, 15).Add(20 * time.Second)
	requests := w.site.requests
	w.must(w.p.PublishBlocks(t.Context()))
	if w.site.requests != requests || len(w.files("today")) != 2 {
		t.Error("published a block that isn't complete")
	}

	w.now = date(2026, 12, 3, 0, 16)
	w.must(w.p.PublishBlocks(t.Context()))
	if got, want := w.repo.messages[len(w.repo.messages)-1], "Add 2026-12-03 00:10 (5 items)"; got != want {
		t.Errorf("commit = %q, want %q", got, want)
	}
}

func TestPublishBlocksAddsLateItems(t *testing.T) {
	w := newWorld(t, date(2026, 12, 3, 0, 6))
	w.must(w.p.CatchUp(t.Context()))
	w.site.hidden = func(item hn.Item) bool { return item.Time.Equal(date(2026, 12, 3, 0, 4)) }
	w.must(w.p.PublishBlocks(t.Context()))
	if got := w.rows("today/2026/12/03/00/00.parquet"); got != 4 {
		t.Fatalf("block has %d items, want 4", got)
	}
	w.site.hidden = nil
	w.now = date(2026, 12, 3, 0, 11)
	w.must(w.p.PublishBlocks(t.Context()))
	if got := w.rows("today/2026/12/03/00/00.parquet"); got != 5 {
		t.Errorf("block has %d items, want the late one too", got)
	}
	if got := len(w.p.Blocks()); got != 2 {
		t.Errorf("%d rows for 2 blocks", got)
	}
}

func TestQuietBlockHasNoFile(t *testing.T) {
	w := newWorld(t, date(2026, 12, 3, 0, 11))
	w.must(w.p.CatchUp(t.Context()))
	w.site.hidden = func(item hn.Item) bool { return item.Time.Before(date(2026, 12, 3, 0, 5)) }
	w.must(w.p.PublishBlocks(t.Context()))
	if got := w.files("today"); len(got) != 1 {
		t.Errorf("blocks = %q, want only 00:05", got)
	}
	w.restart()
	if got := len(w.p.Blocks()); got != 2 {
		t.Errorf("%d rows after a restart, want 2", got)
	}
}

func TestMidnight(t *testing.T) {
	w := newWorld(t, date(2026, 12, 31, 23, 56))
	w.must(w.p.CatchUp(t.Context()))
	w.publishEvening()
	if got, want := len(w.files("today")), 5; got != want {
		t.Fatalf("%d blocks, want %d", got, want)
	}

	w.restart()
	w.now = date(2027, 1, 1, 0, 6)
	w.must(w.p.CatchUp(t.Context()))
	if got := w.files("today"); len(got) != 0 {
		t.Errorf("%d blocks are left", len(got))
	}
	if got := w.rows("data/2026/2026-12.parquet"); got != december {
		t.Errorf("December has %d items, want %d", got, december)
	}
	w.must(w.p.PublishBlocks(t.Context()))
	if got, want := w.files("today"), []string{"today/2027/01/01/00/00.parquet"}; !slices.Equal(got, want) {
		t.Errorf("blocks = %q, want %q", got, want)
	}
}

// Even if the month can't be updated, yesterday's last block must come out.
func TestBlocksGoOnWhenMonthFails(t *testing.T) {
	w := newWorld(t, date(2026, 12, 3, 23, 56))
	w.must(w.p.CatchUp(t.Context()))
	w.publishEvening()
	w.site.down = errors.New("old items are gone")
	w.now = date(2026, 12, 4, 0, 6)
	synced, monthsAfter := true, time.Time{}
	if err := w.p.round(t.Context(), &synced, &monthsAfter); !errors.Is(err, w.site.down) {
		t.Errorf("error = %v, want %v", err, w.site.down)
	}
	files := w.files("today")
	want := []string{"today/2026/12/03/23/55.parquet", "today/2026/12/04/00/00.parquet"}
	if got := files[len(files)-2:]; !slices.Equal(got, want) {
		t.Errorf("newest blocks = %q, want %q", got, want)
	}
	if want := w.now.Add(monthRetry); !monthsAfter.Equal(want) {
		t.Errorf("next try at %s, want %s", monthsAfter, want)
	}
}

func TestFailedCommitChangesNothing(t *testing.T) {
	w := newWorld(t, date(2026, 12, 3, 0, 6))
	w.must(w.p.CatchUp(t.Context()))
	w.repo.refuse = &hub.RateLimitError{RetryAfter: time.Hour}
	if err := w.p.PublishBlocks(t.Context()); !errors.Is(err, w.repo.refuse) {
		t.Errorf("error = %v, want %v", err, w.repo.refuse)
	}
	if got := len(w.p.Blocks()); got != 0 {
		t.Errorf("%d blocks are recorded as published", got)
	}
}

func TestSyncDropsRowsWithoutFile(t *testing.T) {
	w := newWorld(t, date(2026, 12, 3, 0, 6))
	w.must(w.p.CatchUp(t.Context()))
	w.must(w.p.PublishBlocks(t.Context()))
	for _, path := range []string{"data/2026/2026-11.parquet", "today/2026/12/03/00/00.parquet"} {
		w.must(os.Remove(filepath.Join(string(w.repo.Folder), path)))
	}
	w.restart()
	w.expectDue("2026-11")
	if got := len(w.p.Blocks()); got != 0 {
		t.Errorf("%d blocks are recorded, want 0", got)
	}
}

func TestPrune(t *testing.T) {
	w := newWorld(t, date(2026, 12, 3, 0, 6))
	w.must(w.p.CatchUp(t.Context()))
	w.must(w.p.PublishBlocks(t.Context()))
	old, fresh := "today/2026/04/29/10/05.parquet", "today/2026/12/02/23/55.parquet"
	for _, path := range []string{old, fresh, "today/notes.txt"} {
		target := filepath.Join(string(w.repo.Folder), path)
		w.must(os.MkdirAll(filepath.Dir(target), 0o755))
		w.must(os.WriteFile(target, nil, 0o644))
	}
	leftovers, err := w.p.Leftovers(t.Context())
	w.must(err)
	if want := []string{old}; !slices.Equal(leftovers, want) {
		t.Fatalf("Leftovers() = %q, want %q", leftovers, want)
	}
	w.must(w.p.Prune(t.Context(), leftovers))
	if got := len(w.files("today")); got != 3 {
		t.Errorf("%d files are left, want 3", got)
	}
}

func TestAnalyticsAreCached(t *testing.T) {
	w := newWorld(t, date(2026, 12, 3, 0, 6))
	calls := 0
	var failure error
	w.p.Analytics = func(context.Context) (*clickhouse.Analytics, error) {
		calls++
		return &clickhouse.Analytics{Stories: 1}, failure
	}
	for range 3 {
		w.must(w.p.PublishCard(t.Context()))
	}
	if calls != 1 {
		t.Errorf("%d calls for 3 cards, want 1", calls)
	}
	failure = errors.New("out of quota")
	w.now = w.now.Add(48 * time.Hour)
	var card bytes.Buffer
	w.must(w.p.WriteCard(t.Context(), &card))
	if calls != 2 || !strings.Contains(card.String(), "## What people post") {
		t.Error("the card didn't keep its old numbers")
	}
}

func TestUntilNextBlock(t *testing.T) {
	for now, want := range map[time.Time]time.Duration{
		date(2027, 1, 1, 0, 0):                         30 * time.Second,
		date(2027, 1, 1, 0, 0).Add(30 * time.Second):   5 * time.Minute,
		date(2027, 1, 1, 0, 3).Add(time.Second):        149 * time.Second,
		date(2027, 1, 1, 23, 59).Add(30 * time.Second): time.Minute,
	} {
		if got := untilNextBlock(now); got != want {
			t.Errorf("untilNextBlock(%s) = %s, want %s", now.Format(time.TimeOnly), got, want)
		}
	}
}

// failing is a repository that can't be reached.
type failing struct {
	Repository
	err   error
	tries []time.Time
}

func (f *failing) Open(context.Context, string) (io.ReadCloser, error) {
	f.tries = append(f.tries, time.Now())
	return nil, f.err
}

func TestRunWaitsForRateLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		repo := &failing{err: fmt.Errorf("open: %w", &hub.RateLimitError{RetryAfter: time.Hour})}
		p := &Publisher{Repo: repo, Dir: t.TempDir(), Log: slog.New(slog.DiscardHandler)}
		ctx, cancel := context.WithTimeout(t.Context(), 150*time.Minute)
		defer cancel()
		if err := p.Run(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Run() = %v", err)
		}
		if len(repo.tries) != 3 || repo.tries[1].Sub(repo.tries[0]) != time.Hour {
			t.Errorf("tried at %v, want once an hour", repo.tries)
		}
	})
}
