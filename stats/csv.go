package stats

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"time"
)

var (
	monthColumns = []string{"year", "month"}
	blockColumns = []string{"date", "block"}
	fileColumns  = []string{
		"lowest_id", "highest_id", "count", "dur_fetch_s", "dur_commit_s", "size_bytes", "committed_at",
	}
)

// ReadMonths reads stats.csv. An empty file has no rows.
func ReadMonths(r io.Reader) ([]MonthRow, error) {
	return read(r, monthColumns, func(year, month string, f File) (MonthRow, error) {
		y, err1 := strconv.Atoi(year)
		m, err2 := strconv.Atoi(month)
		if err := errors.Join(err1, err2); err != nil {
			return MonthRow{}, err
		}
		if m < 1 || m > 12 {
			return MonthRow{}, fmt.Errorf("month %d out of range", m)
		}
		return MonthRow{Month{y, time.Month(m)}, f}, nil
	})
}

// WriteMonths writes stats.csv, oldest month first.
func WriteMonths(w io.Writer, rows []MonthRow) error {
	rows = slices.SortedFunc(slices.Values(rows), func(a, b MonthRow) int { return a.Month.Compare(b.Month) })
	return write(w, monthColumns, rows, func(r MonthRow) (string, string, File) {
		return strconv.Itoa(r.Month.Year), strconv.Itoa(int(r.Month.Month)), r.File
	})
}

// ReadBlocks reads stats_today.csv. An empty file has no rows.
func ReadBlocks(r io.Reader) ([]BlockRow, error) {
	return read(r, blockColumns, func(date, block string, f File) (BlockRow, error) {
		start, err := time.Parse("2006-01-02 15:04", date+" "+block)
		return BlockRow{start, f}, err
	})
}

// WriteBlocks writes stats_today.csv, oldest block first.
func WriteBlocks(w io.Writer, rows []BlockRow) error {
	rows = slices.SortedFunc(slices.Values(rows), func(a, b BlockRow) int { return a.Start.Compare(b.Start) })
	return write(w, blockColumns, rows, func(r BlockRow) (string, string, File) {
		return r.Start.Format("2006-01-02"), r.Start.Format("15:04"), r.File
	})
}

func read[Row any](r io.Reader, key []string, parse func(a, b string, f File) (Row, error)) ([]Row, error) {
	records := csv.NewReader(r)
	columns := slices.Concat(key, fileColumns)
	records.FieldsPerRecord = len(columns)
	header, err := records.Read()
	if errors.Is(err, io.EOF) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !slices.Equal(header, columns) {
		return nil, fmt.Errorf("unexpected header %q", header)
	}
	var rows []Row
	for {
		record, err := records.Read()
		if errors.Is(err, io.EOF) {
			return rows, nil
		}
		if err != nil {
			return nil, err
		}
		file, err := parseFile(record[2:])
		if err == nil {
			var row Row
			if row, err = parse(record[0], record[1], file); err == nil {
				rows = append(rows, row)
				continue
			}
		}
		line, _ := records.FieldPos(0)
		return nil, fmt.Errorf("line %d: %w", line, err)
	}
}

func write[Row any](w io.Writer, key []string, rows []Row, format func(Row) (a, b string, f File)) error {
	out := csv.NewWriter(w)
	if err := out.Write(slices.Concat(key, fileColumns)); err != nil {
		return err
	}
	for _, row := range rows {
		a, b, f := format(row)
		if err := out.Write(append([]string{a, b}, formatFile(f)...)); err != nil {
			return err
		}
	}
	out.Flush()
	return out.Error()
}

func parseFile(fields []string) (File, error) {
	var numbers [6]int64
	for i := range numbers {
		n, err := strconv.ParseInt(fields[i], 10, 64)
		if err != nil {
			return File{}, fmt.Errorf("%s: %w", fileColumns[i], err)
		}
		numbers[i] = n
	}
	committedAt, err := time.Parse(time.RFC3339, fields[6])
	if err != nil {
		return File{}, fmt.Errorf("committed_at: %w", err)
	}
	return File{
		LowestID:    numbers[0],
		HighestID:   numbers[1],
		Count:       numbers[2],
		Fetch:       time.Duration(numbers[3]) * time.Second,
		Commit:      time.Duration(numbers[4]) * time.Second,
		Bytes:       numbers[5],
		CommittedAt: committedAt,
	}, nil
}

func formatFile(f File) []string {
	integer := func(n int64) string { return strconv.FormatInt(n, 10) }
	return []string{
		integer(f.LowestID),
		integer(f.HighestID),
		integer(f.Count),
		integer(int64(f.Fetch.Seconds())),
		integer(int64(f.Commit.Seconds())),
		integer(f.Bytes),
		f.CommittedAt.UTC().Format(time.RFC3339),
	}
}
