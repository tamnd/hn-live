package hnlive_test

import (
	"context"
	"errors"
	"log"
	"os"
	"os/signal"

	hnlive "github.com/tamnd/hn-live"
	"github.com/tamnd/hn-live/clickhouse"
	"github.com/tamnd/hn-live/hn"
	"github.com/tamnd/hn-live/hub"
	"github.com/tamnd/hn-live/stats"
)

// Publish everything since January 2027 to a dataset and keep it up to date
// until the program is interrupted.
func ExamplePublisher_Run() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	p := &hnlive.Publisher{
		Name:      "you/hacker-news",
		Repo:      &hub.Dataset{ID: "you/hacker-news", Token: os.Getenv("HF_TOKEN")},
		Source:    &hn.Client{},
		Dir:       "/var/tmp/hn-live",
		From:      stats.Month{Year: 2027, Month: 1},
		Analytics: new(clickhouse.Client).Analytics,
	}
	if err := p.Run(ctx); !errors.Is(err, context.Canceled) {
		log.Fatal(err)
	}
}

// Publish to a folder first, to see what a dataset will look like.
func ExampleFolder() {
	ctx := context.Background()
	p := &hnlive.Publisher{
		Name:   "you/hacker-news",
		Repo:   hnlive.Folder("dataset"),
		Source: &hn.Client{},
		Dir:    os.TempDir(),
		From:   stats.Month{Year: 2027, Month: 1},
	}
	if err := p.Sync(ctx); err != nil {
		log.Fatal(err)
	}
	if err := errors.Join(p.CatchUp(ctx), p.PublishBlocks(ctx)); err != nil {
		log.Fatal(err)
	}
}
