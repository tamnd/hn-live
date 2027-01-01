package hnlive

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/tamnd/hn-live/hub"
)

// Folder is a Repository in a local directory. Use it to see what a Publisher
// would do without touching a real dataset.
type Folder string

// Open implements Repository.
func (f Folder) Open(_ context.Context, path string) (io.ReadCloser, error) {
	return os.Open(f.local(path))
}

// List implements Repository.
func (f Folder) List(_ context.Context, dir string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(f.local(dir), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		relative, err := filepath.Rel(string(f), path)
		files = append(files, filepath.ToSlash(relative))
		return err
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return files, err
}

// Commit implements Repository. Unlike a commit on the Hub, one that fails
// halfway leaves the operations before it in place.
func (f Folder) Commit(_ context.Context, message string, ops []hub.Op) (string, error) {
	for _, op := range ops {
		if err := f.apply(op); err != nil {
			return "", fmt.Errorf("commit %q: %w", message, err)
		}
	}
	return string(f), nil
}

func (f Folder) apply(op hub.Op) error {
	target := f.local(op.Path)
	if op.Local == "" {
		return os.Remove(target)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	source, err := os.Open(op.Local)
	if err != nil {
		return err
	}
	defer func() { _ = source.Close() }()
	out, err := os.Create(target)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, source)
	return errors.Join(err, out.Close())
}

func (f Folder) local(path string) string {
	return filepath.Join(string(f), filepath.FromSlash(path))
}
