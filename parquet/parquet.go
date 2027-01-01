// Package parquet writes, merges and inspects the dataset's Parquet files with
// an in-memory DuckDB.
package parquet

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"os"
	"path/filepath"
	"strings"
	"sync"

	_ "github.com/duckdb/duckdb-go/v2" // the database/sql driver

	"github.com/tamnd/hn-live/hn"
)

// Info describes a Parquet file.
type Info struct {
	Rows      int64
	LowestID  int64
	HighestID int64
	Bytes     int64
}

// Inspect reads the row count and ID range of a file. It fails on a file that
// was cut short.
func Inspect(ctx context.Context, path string) (Info, error) {
	info, err := inspect(ctx, path)
	if err != nil {
		return Info{}, fmt.Errorf("parquet: inspect %s: %w", filepath.Base(path), err)
	}
	return info, nil
}

func inspect(ctx context.Context, path string) (Info, error) {
	file, err := os.Stat(path)
	if err != nil {
		return Info{}, err
	}
	db, err := engine()
	if err != nil {
		return Info{}, err
	}

	info := Info{Bytes: file.Size()}
	query := "SELECT count(*), coalesce(min(id), 0)::BIGINT, coalesce(max(id), 0)::BIGINT FROM read_parquet(" + quote(path) + ")"
	err = db.QueryRowContext(ctx, query).Scan(&info.Rows, &info.LowestID, &info.HighestID)
	return info, err
}

// row is an item the way it is handed to DuckDB.
type row struct {
	ID          uint32   `json:"id"`
	Deleted     uint8    `json:"deleted"`
	Type        hn.Type  `json:"type"`
	By          string   `json:"by"`
	Time        int64    `json:"time"`
	Text        string   `json:"text"`
	Dead        uint8    `json:"dead"`
	Parent      uint32   `json:"parent"`
	Poll        uint32   `json:"poll"`
	Kids        []uint32 `json:"kids"`
	URL         string   `json:"url"`
	Score       int32    `json:"score"`
	Title       string   `json:"title"`
	Parts       []uint32 `json:"parts"`
	Descendants int32    `json:"descendants"`
	Words       []string `json:"words"`
}

// columns spells out the types, so the schema never depends on which values
// happen to be in a block.
const columns = `{
	id: 'UINTEGER', deleted: 'UTINYINT', type: 'TINYINT', "by": 'VARCHAR', time: 'BIGINT',
	text: 'VARCHAR', dead: 'UTINYINT', parent: 'UINTEGER', poll: 'UINTEGER', kids: 'UINTEGER[]',
	url: 'VARCHAR', score: 'INTEGER', title: 'VARCHAR', parts: 'UINTEGER[]',
	descendants: 'INTEGER', words: 'VARCHAR[]'
}`

// Write stores items in a new file, ordered by ID. It stops at the first error
// in the sequence and then leaves no file behind. Without items the file has
// columns but no rows.
func Write(ctx context.Context, path string, items iter.Seq2[hn.Item, error]) error {
	if err := write(ctx, path, items); err != nil {
		return fmt.Errorf("parquet: write %s: %w", filepath.Base(path), err)
	}
	return nil
}

func write(ctx context.Context, path string, items iter.Seq2[hn.Item, error]) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	rows, err := writeJSON(dir, items)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(rows) }()

	return replace(ctx, path, `SELECT * REPLACE (to_timestamp(time) AS time)
		FROM read_json(`+quote(rows)+`, format = 'newline_delimited', columns = `+columns+`)
		ORDER BY id`)
}

// Merge combines two files into path, which may be one of them. Where both
// have an item, the one from newer is kept.
func Merge(ctx context.Context, path, older, newer string) error {
	o, n := quote(older), quote(newer)
	err := replace(ctx, path, `SELECT * FROM read_parquet(`+n+`)
		UNION ALL BY NAME
		SELECT * FROM read_parquet(`+o+`) WHERE id NOT IN (SELECT id FROM read_parquet(`+n+`))
		ORDER BY id`)
	if err != nil {
		return fmt.Errorf("parquet: merge into %s: %w", filepath.Base(path), err)
	}
	return nil
}

// replace writes the result of a query to a temporary file and moves it to
// path when it is complete.
func replace(ctx context.Context, path, query string) error {
	db, err := engine()
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	defer func() { _ = os.Remove(tmp) }()
	if _, err := db.ExecContext(ctx, "COPY ("+query+") TO "+quote(tmp)+" (FORMAT parquet, COMPRESSION zstd)"); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// engine returns the DuckDB that all functions share. Starting one takes much
// longer than writing a small file. It stays small enough for a modest server
// and spills to disk when a month doesn't fit in memory.
var engine = sync.OnceValues(func() (*sql.DB, error) {
	db, err := sql.Open("duckdb", "")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec("SET memory_limit = '2GB'; SET temp_directory = " + quote(filepath.Join(os.TempDir(), "hn-live-duckdb")))
	if err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return db, nil
})

func writeJSON(dir string, items iter.Seq2[hn.Item, error]) (path string, err error) {
	f, err := os.CreateTemp(dir, ".items-*.json")
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(f.Name())
		}
	}()
	buffer := bufio.NewWriter(f)
	encoder := json.NewEncoder(buffer)
	encoder.SetEscapeHTML(false)
	for item, err := range items {
		if err != nil {
			return "", err
		}
		if err := encoder.Encode(toRow(item)); err != nil {
			return "", err
		}
	}
	if err := buffer.Flush(); err != nil {
		return "", err
	}
	return f.Name(), f.Close()
}

func toRow(item hn.Item) row {
	return row{
		ID:          item.ID,
		Deleted:     flag(item.Deleted),
		Type:        item.Type,
		By:          item.By,
		Time:        item.Time.Unix(),
		Text:        item.Text,
		Dead:        flag(item.Dead),
		Parent:      item.Parent,
		Poll:        item.Poll,
		Kids:        list(item.Kids),
		URL:         item.URL,
		Score:       item.Score,
		Title:       item.Title,
		Parts:       list(item.Parts),
		Descendants: item.Descendants,
		Words:       list(item.Words()),
	}
}

func flag(b bool) uint8 {
	if b {
		return 1
	}
	return 0
}

// list makes sure an empty list is stored as one, not as NULL.
func list[T any](values []T) []T {
	if values == nil {
		return []T{}
	}
	return values
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
