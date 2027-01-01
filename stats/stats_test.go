package stats

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestMonth(t *testing.T) {
	m, err := ParseMonth("2026-12")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := m.Path(), "data/2026/2026-12.parquet"; got != want {
		t.Errorf("Path() = %q, want %q", got, want)
	}
	if got, want := m.End(), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("End() = %s, want %s", got, want)
	}
	if got, want := m.Next(), (Month{2027, time.January}); got != want {
		t.Errorf("Next() = %s, want %s", got, want)
	}
	if m.Compare(m.Next()) >= 0 || m.Compare(m) != 0 || m.Next().Compare(m) <= 0 {
		t.Error("Compare() doesn't order months")
	}
	if _, err := ParseMonth("2026-13"); err == nil {
		t.Error("ParseMonth accepted month 13")
	}
}

func TestMonthOfUsesUTC(t *testing.T) {
	hanoi := time.FixedZone("ICT", 7*60*60)
	got := MonthOf(time.Date(2027, 1, 1, 6, 0, 0, 0, hanoi))
	if want := (Month{2026, time.December}); got != want {
		t.Errorf("MonthOf() = %s, want %s", got, want)
	}
}

func TestBlockPath(t *testing.T) {
	start := time.Date(2027, 1, 2, 3, 5, 0, 0, time.UTC)
	path := BlockPath(start)
	if want := "today/2027/01/02/03/05.parquet"; path != want {
		t.Errorf("BlockPath() = %q, want %q", path, want)
	}
	if got, err := ParseBlockPath(path); err != nil || !got.Equal(start) {
		t.Errorf("ParseBlockPath() = %s, %v", got, err)
	}
	if _, err := ParseBlockPath("today/README.md"); err == nil {
		t.Error("ParseBlockPath accepted another file")
	}
}

func TestMonthsCSV(t *testing.T) {
	const file = `year,month,lowest_id,highest_id,count,dur_fetch_s,dur_commit_s,size_bytes,committed_at
2006,10,1,61,62,2,5,16384,2026-03-14T04:41:45Z
2026,12,46100000,46500000,431839,12,0,52428800,2027-01-02T00:01:10Z
`
	rows, err := ReadMonths(strings.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	want := MonthRow{Month{2006, time.October}, File{
		LowestID: 1, HighestID: 61, Count: 62, Fetch: 2 * time.Second, Commit: 5 * time.Second, Bytes: 16384,
		CommittedAt: time.Date(2026, 3, 14, 4, 41, 45, 0, time.UTC),
	}}
	if len(rows) != 2 || !reflect.DeepEqual(rows[0], want) {
		t.Errorf("ReadMonths() = %+v", rows)
	}
	var out bytes.Buffer
	if err := WriteMonths(&out, []MonthRow{rows[1], rows[0]}); err != nil {
		t.Fatal(err)
	}
	if out.String() != file {
		t.Errorf("WriteMonths() =\n%s", &out)
	}
}

func TestBlocksCSV(t *testing.T) {
	const file = `date,block,lowest_id,highest_id,count,dur_fetch_s,dur_commit_s,size_bytes,committed_at
2027-01-01,00:05,1,9,9,0,4,8192,2027-01-01T00:11:00Z
2027-01-01,13:10,0,0,0,0,0,0,2027-01-01T13:16:00Z
`
	rows, err := ReadBlocks(strings.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2027, 1, 1, 13, 10, 0, 0, time.UTC); len(rows) != 2 || !rows[1].Start.Equal(want) {
		t.Errorf("ReadBlocks() = %+v", rows)
	}
	var out bytes.Buffer
	if err := WriteBlocks(&out, rows); err != nil {
		t.Fatal(err)
	}
	if out.String() != file {
		t.Errorf("WriteBlocks() =\n%s", &out)
	}
}

func TestReadRejectsDamagedFiles(t *testing.T) {
	const header = "year,month,lowest_id,highest_id,count,dur_fetch_s,dur_commit_s,size_bytes,committed_at\n"
	tests := map[string]struct{ file, want string }{
		"header":  {"a,b,c,d,e,f,g,h,i\n", "unexpected header"},
		"number":  {header + "2006,10,1,61,many,2,5,1,2026-03-14T04:41:45Z\n", "line 2: count"},
		"month":   {header + "2006,13,1,61,62,2,5,1,2026-03-14T04:41:45Z\n", "line 2: month 13"},
		"time":    {header + "2006,10,1,61,62,2,5,1,yesterday\n", "line 2: committed_at"},
		"columns": {header + "2006,10\n", "wrong number of fields"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := ReadMonths(strings.NewReader(tt.file))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one with %q", err, tt.want)
			}
		})
	}
	if rows, err := ReadMonths(strings.NewReader("")); err != nil || rows != nil {
		t.Errorf("empty file gave %v, %v", rows, err)
	}
}
