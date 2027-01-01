// Package card writes the dataset's README, the page people see on Hugging
// Face.
package card

import (
	_ "embed"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"text/template"
	"time"

	"github.com/tamnd/hn-live/clickhouse"
	"github.com/tamnd/hn-live/stats"
)

//go:embed README.md.tmpl
var source string

var page = template.Must(template.New("card").Funcs(template.FuncMap{
	"number": number,
	"day":    func(t time.Time) string { return t.UTC().Format("2 January 2006") },
	"minute": func(t time.Time) string { return t.UTC().Format("2006-01-02 15:04 UTC") },
}).Parse(source))

// Data is everything the card is made from.
type Data struct {
	Repo      string // such as "open-index/hacker-news"
	Months    []stats.MonthRow
	Blocks    []stats.BlockRow
	Analytics *clickhouse.Analytics // optional, its sections are left out when nil
	Now       time.Time
}

// Render writes the card.
func Render(w io.Writer, d Data) error { return page.Execute(w, view{d}) }

// view adds the numbers and charts that the template asks for.
type view struct{ Data }

// Items is the number of items in the whole dataset.
func (v view) Items() int64 { return v.monthItems() + v.LiveItems() }

// LiveItems is the number of items in the live blocks.
func (v view) LiveItems() (n int64) {
	for _, row := range v.Blocks {
		n += row.Count
	}
	return n
}

func (v view) monthItems() (n int64) {
	for _, row := range v.Months {
		n += row.Count
	}
	return n
}

// Size is the download size of the monthly files.
func (v view) Size() string {
	var bytes int64
	for _, row := range v.Months {
		bytes += row.Bytes
	}
	return size(bytes)
}

// First and Last are the oldest and newest month with a file.
func (v view) First() stats.Month { return slices.MinFunc(v.Months, byMonth).Month }
func (v view) Last() stats.Month  { return slices.MaxFunc(v.Months, byMonth).Month }

func byMonth(a, b stats.MonthRow) int { return a.Month.Compare(b.Month) }

// LiveFiles returns the blocks that have a file, oldest first. Five minutes in
// which nobody posted leave a row in the CSV but no file.
func (v view) LiveFiles() []string {
	var paths []string
	for _, row := range v.Blocks {
		if row.Count > 0 {
			paths = append(paths, stats.BlockPath(row.Start))
		}
	}
	slices.Sort(paths)
	return paths
}

// LiveSince is the start of the oldest live block.
func (v view) LiveSince() time.Time {
	return slices.MinFunc(v.Blocks, func(a, b stats.BlockRow) int { return a.Start.Compare(b.Start) }).Start
}

// Years is a bar chart of the items per year.
func (v view) Years() string {
	counts := map[string]int64{}
	for _, row := range v.Months {
		counts[fmt.Sprint(row.Month.Year)] += row.Count
	}
	for _, row := range v.Blocks {
		counts[row.Start.Format("2006")] += row.Count
	}
	return chart(counts)
}

// Hours is a bar chart of the live items per hour.
func (v view) Hours() string {
	counts := map[string]int64{}
	for _, row := range v.Blocks {
		counts[row.Start.Format("01-02 15:00")] += row.Count
	}
	return chart(counts)
}

// Types is a table of the item types with their share of all items.
func (v view) Types() string {
	a := v.Analytics
	total := a.Comments + a.Stories + a.Jobs + a.PollOptions + a.Polls
	var b strings.Builder
	b.WriteString("| Type | `type` | Items | Share |\n|------|-------:|------:|------:|\n")
	for _, row := range []struct {
		name  string
		value int
		count int64
	}{
		{"Comment", 2, a.Comments},
		{"Story", 1, a.Stories},
		{"Job", 5, a.Jobs},
		{"Poll option", 4, a.PollOptions},
		{"Poll", 3, a.Polls},
	} {
		fmt.Fprintf(&b, "| %s | %d | %s | %s |\n", row.name, row.value, number(row.count), percent(row.count, total))
	}
	return strings.TrimSpace(b.String())
}

// Share is a story count as a percentage of all stories.
func (v view) Share(count int64) string { return percent(count, v.Analytics.Stories) }

// Top is a table of a top list.
func (view) Top(name string, rows []clickhouse.Ranked) string {
	var b strings.Builder
	fmt.Fprintf(&b, "| # | %s | Stories |\n|--:|---|---:|\n", name)
	for i, row := range rows {
		fmt.Fprintf(&b, "| %d | %s | %s |\n", i+1, row.Name, number(row.Count))
	}
	return strings.TrimSpace(b.String())
}

// chart draws one bar per key in key order. The longest bar is 40 blocks.
func chart(counts map[string]int64) string {
	const width = 40
	var most int64
	for _, n := range counts {
		most = max(most, n)
	}
	var b strings.Builder
	for _, key := range slices.Sorted(maps.Keys(counts)) {
		n := counts[key]
		bar := 0
		if n > 0 {
			bar = int(max(1, n*width/most))
		}
		fmt.Fprintf(&b, "%s  %-*s  %s\n", key, width, strings.Repeat("█", bar), number(n))
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func percent(part, total int64) string {
	if total == 0 {
		return "0%"
	}
	share := 100 * float64(part) / float64(total)
	if share < 1 {
		return fmt.Sprintf("%.2g%%", share)
	}
	return fmt.Sprintf("%.1f%%", share)
}

func size(bytes int64) string {
	if bytes < 1e9 {
		return fmt.Sprintf("%.0f MB", float64(bytes)/1e6)
	}
	return fmt.Sprintf("%.1f GB", float64(bytes)/1e9)
}

// number writes n with thousands separators.
func number(n int64) string {
	digits := strconv.FormatInt(n, 10)
	for i := len(digits) - 3; i > 0 && digits[i-1] != '-'; i -= 3 {
		digits = digits[:i] + "," + digits[i:]
	}
	return digits
}
