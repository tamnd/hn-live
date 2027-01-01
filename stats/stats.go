// Package stats defines how the dataset is laid out, one file per month plus
// one file per five minutes of the current day, and reads and writes the two
// CSV files that record what has been published.
package stats

import (
	"cmp"
	"fmt"
	"time"
)

// BlockLength is the time span covered by one live block.
const BlockLength = 5 * time.Minute

// Names of the CSV files at the root of the dataset.
const (
	MonthsFile = "stats.csv"
	BlocksFile = "stats_today.csv"
)

// FirstMonth is the month Hacker News started, October 2006.
var FirstMonth = Month{2006, time.October}

// Month is a calendar month in UTC.
type Month struct {
	Year  int
	Month time.Month
}

// MonthOf returns the month that contains t.
func MonthOf(t time.Time) Month {
	t = t.UTC()
	return Month{t.Year(), t.Month()}
}

// ParseMonth parses a month written as 2006-01.
func ParseMonth(s string) (Month, error) {
	t, err := time.Parse("2006-01", s)
	if err != nil {
		return Month{}, fmt.Errorf("month %q is not in the form YYYY-MM", s)
	}
	return MonthOf(t), nil
}

// Start is the first instant of the month.
func (m Month) Start() time.Time { return time.Date(m.Year, m.Month, 1, 0, 0, 0, 0, time.UTC) }

// End is the first instant of the next month.
func (m Month) End() time.Time { return m.Start().AddDate(0, 1, 0) }

// Next returns the month after m.
func (m Month) Next() Month { return MonthOf(m.End()) }

// Compare orders months by time.
func (m Month) Compare(other Month) int {
	return cmp.Or(cmp.Compare(m.Year, other.Year), cmp.Compare(m.Month, other.Month))
}

func (m Month) String() string { return fmt.Sprintf("%04d-%02d", m.Year, m.Month) }

// Path is where the month's file lives in the dataset.
func (m Month) Path() string { return fmt.Sprintf("data/%04d/%s.parquet", m.Year, m) }

const blockPathLayout = "today/2006/01/02/15/04.parquet"

// BlockPath is where the live block starting at t lives in the dataset.
func BlockPath(t time.Time) string { return t.UTC().Format(blockPathLayout) }

// ParseBlockPath returns the start time of the live block stored at path.
func ParseBlockPath(path string) (time.Time, error) { return time.Parse(blockPathLayout, path) }

// File describes one published Parquet file.
type File struct {
	LowestID    int64
	HighestID   int64
	Count       int64
	Fetch       time.Duration // time spent fetching the rows
	Commit      time.Duration // time spent uploading the file
	Bytes       int64
	CommittedAt time.Time
}

// MonthRow is a row of stats.csv.
type MonthRow struct {
	Month Month
	File
}

// BlockRow is a row of stats_today.csv.
type BlockRow struct {
	Start time.Time
	File
}
