// Export saves the newest Hacker News items to a Parquet file.
//
//	go run ./examples/export -hours 2 -o recent.parquet
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"time"

	"github.com/tamnd/hn-live/hn"
	"github.com/tamnd/hn-live/parquet"
)

func main() {
	hours := flag.Float64("hours", 1, "how far to go back")
	out := flag.String("o", "recent.parquet", "file to write")
	flag.Parse()
	if err := export(context.Background(), *hours, *out); err != nil {
		log.Fatal(err)
	}
}

func export(ctx context.Context, hours float64, out string) error {
	var client hn.Client
	since := time.Now().Add(-time.Duration(hours * float64(time.Hour)))
	first, err := client.FirstSince(ctx, since)
	if err != nil {
		return err
	}
	latest, err := client.Latest(ctx)
	if err != nil {
		return err
	}
	if err := parquet.Write(ctx, out, client.Items(ctx, first, latest+1)); err != nil {
		return err
	}
	info, err := parquet.Inspect(ctx, out)
	if err != nil {
		return err
	}
	fmt.Printf("%d items in %s (%d KB)\n", info.Rows, out, info.Bytes/1000)
	return nil
}
