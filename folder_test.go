package hnlive

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/tamnd/hn-live/hub"
)

func TestFolder(t *testing.T) {
	folder := Folder(filepath.Join(t.TempDir(), "dataset"))
	local := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(local, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if files, err := folder.List(t.Context(), "data"); err != nil || len(files) != 0 {
		t.Errorf("List() of a missing folder = %q, %v", files, err)
	}
	if _, err := folder.Commit(t.Context(), "Add", []hub.Op{hub.Put("data/a", local), hub.Put("data/b/c", local)}); err != nil {
		t.Fatal(err)
	}
	if _, err := folder.Commit(t.Context(), "Delete", []hub.Op{hub.Delete("data/a")}); err != nil {
		t.Fatal(err)
	}
	if files, err := folder.List(t.Context(), "data"); err != nil || !slices.Equal(files, []string{"data/b/c"}) {
		t.Errorf("List() = %q, %v", files, err)
	}
	file, err := folder.Open(t.Context(), "data/b/c")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if data, _ := io.ReadAll(file); string(data) != "hello" {
		t.Errorf("file has %q", data)
	}
	if _, err := folder.Open(t.Context(), "data/a"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("error for a deleted file = %v, want fs.ErrNotExist", err)
	}
}
