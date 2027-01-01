// Package hnlive keeps a Hugging Face dataset in step with Hacker News.
//
// The dataset has one Parquet file per month. Items that are newer than the
// current month's file are published in small blocks that cover five minutes
// each. Shortly after midnight UTC the month's file is brought up to date and
// its blocks are deleted.
//
// A [Publisher] does the work. It keeps no state of its own: what has been
// published is recorded in two CSV files inside the dataset, so it can be
// stopped at any time and continued on another machine.
//
//	p := &hnlive.Publisher{
//		Name:   "you/hacker-news",
//		Repo:   &hub.Dataset{ID: "you/hacker-news", Token: token},
//		Source: &hn.Client{},
//		Dir:    "/var/tmp/hn-live",
//	}
//	err := p.Run(ctx)
//
// The building blocks are useful on their own too. Package hn reads items from
// the official API, parquet stores them, and hub commits files to a dataset.
package hnlive

import (
	"context"
	"io"
	"iter"
	"time"

	"github.com/tamnd/hn-live/hn"
	"github.com/tamnd/hn-live/hub"
)

// Repository is where the dataset is published. It is a [hub.Dataset], or a
// [Folder] to try things out.
type Repository interface {
	// Open reads a file. The error is fs.ErrNotExist if there is none.
	Open(ctx context.Context, path string) (io.ReadCloser, error)
	// List returns the paths of all files below a directory.
	List(ctx context.Context, dir string) ([]string, error)
	// Commit applies all operations or none, and says where to see the result.
	Commit(ctx context.Context, message string, ops []hub.Op) (string, error)
}

// Source is where items come from. It is an [hn.Client].
type Source interface {
	// FirstSince returns the ID of the first item created at t or later, or
	// the next ID to be given out if there is none yet.
	FirstSince(ctx context.Context, t time.Time) (uint32, error)
	// Items returns the items with an ID in [from, to), ordered by ID.
	Items(ctx context.Context, from, to uint32) iter.Seq2[hn.Item, error]
}

var (
	_ Repository = (*hub.Dataset)(nil)
	_ Repository = Folder("")
	_ Source     = (*hn.Client)(nil)
)
