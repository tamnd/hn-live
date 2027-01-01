package parquet

import (
	"errors"
	"iter"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tamnd/hn-live/hn"
)

func items(ids ...uint32) []hn.Item {
	var items []hn.Item
	for _, id := range ids {
		items = append(items, hn.Item{ID: id, Type: hn.Comment, By: "it's me", Time: time.Unix(int64(id), 0), Text: "Hello &amp; \"bye\"\n"})
	}
	return items
}

func sequence(items []hn.Item) iter.Seq2[hn.Item, error] {
	return func(yield func(hn.Item, error) bool) {
		for _, item := range items {
			if !yield(item, nil) {
				return
			}
		}
	}
}

func mustWrite(t *testing.T, name string, items []hn.Item) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := Write(t.Context(), path, sequence(items)); err != nil {
		t.Fatal(err)
	}
	return path
}

func query(t *testing.T, sql string) string {
	t.Helper()
	db, err := engine()
	if err != nil {
		t.Fatal(err)
	}
	var value string
	if err := db.QueryRow(sql).Scan(&value); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return value
}

func TestWrite(t *testing.T) {
	path := mustWrite(t, "it's.parquet", items(30, 10, 20))
	info, err := Inspect(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Rows != 3 || info.LowestID != 10 || info.HighestID != 30 || info.Bytes == 0 {
		t.Errorf("Inspect() = %+v", info)
	}
	from := " FROM read_parquet(" + quote(path) + ")"
	for sql, want := range map[string]string{
		"SELECT string_agg(id, ',')" + from:                          "10,20,30",
		`SELECT "by"` + from + " WHERE id = 10":                      "it's me",
		"SELECT text" + from + " WHERE id = 10":                      "Hello &amp; \"bye\"\n",
		"SELECT epoch(time)::BIGINT" + from + " LIMIT 1":             "10",
		"SELECT words::VARCHAR" + from + " LIMIT 1":                  "[bye, hello]",
		"SELECT coalesce(kids::VARCHAR, 'NULL')" + from + " LIMIT 1": "[]",
	} {
		if got := query(t, sql); got != want {
			t.Errorf("%s = %q, want %q", sql, got, want)
		}
	}
	if files, _ := os.ReadDir(filepath.Dir(path)); len(files) != 1 {
		t.Errorf("temporary files were left behind: %v", files)
	}
}

// This is the schema of the files that are already published. Readers that load
// several files at once need it to be the same everywhere.
func TestSchema(t *testing.T) {
	path := mustWrite(t, "block.parquet", items(1))
	got := query(t, "SELECT string_agg(column_name || ' ' || column_type, ', ') FROM (DESCRIBE SELECT * FROM read_parquet("+quote(path)+"))")
	want := strings.Join([]string{
		"id UINTEGER", "deleted UTINYINT", "type TINYINT", "by VARCHAR", "time TIMESTAMP WITH TIME ZONE",
		"text VARCHAR", "dead UTINYINT", "parent UINTEGER", "poll UINTEGER", "kids UINTEGER[]", "url VARCHAR",
		"score INTEGER", "title VARCHAR", "parts UINTEGER[]", "descendants INTEGER", "words VARCHAR[]",
	}, ", ")
	if got != want {
		t.Errorf("schema is\n%s, want\n%s", got, want)
	}
}

func TestWriteNothing(t *testing.T) {
	info, err := Inspect(t.Context(), mustWrite(t, "empty.parquet", nil))
	if err != nil || info.Rows != 0 || info.Bytes == 0 {
		t.Errorf("Inspect() = %+v, %v, want a file without rows", info, err)
	}
}

func TestWriteStopsAtError(t *testing.T) {
	broken := errors.New("connection lost")
	dir := t.TempDir()
	err := Write(t.Context(), filepath.Join(dir, "block.parquet"), func(yield func(hn.Item, error) bool) {
		_ = yield(hn.Item{ID: 1}, nil) && yield(hn.Item{}, broken)
	})
	if !errors.Is(err, broken) {
		t.Errorf("error = %v, want %v", err, broken)
	}
	if files, _ := os.ReadDir(dir); len(files) != 0 {
		t.Errorf("files were left behind: %v", files)
	}
}

func TestMerge(t *testing.T) {
	older := mustWrite(t, "older.parquet", items(1, 2, 4))
	update := items(2, 3, 5)
	for i := range update {
		update[i].By = "new"
	}
	newer := mustWrite(t, "newer.parquet", update)
	if err := Merge(t.Context(), older, older, newer); err != nil {
		t.Fatal(err)
	}
	got := query(t, `SELECT string_agg(id || ' ' || "by", ', ') FROM read_parquet(`+quote(older)+")")
	if want := "1 it's me, 2 new, 3 new, 4 it's me, 5 new"; got != want {
		t.Errorf("merged rows are %q, want %q", got, want)
	}
}

func TestInspectDamagedFile(t *testing.T) {
	path := mustWrite(t, "block.parquet", items(1, 2, 3))
	if err := os.Truncate(path, 100); err != nil {
		t.Fatal(err)
	}
	if _, err := Inspect(t.Context(), path); err == nil {
		t.Error("Inspect() accepted half a file")
	}
}
