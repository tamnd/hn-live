package hn_test

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/tamnd/hn-live/hn"
)

// Print the title of every story from the last ten minutes.
func ExampleClient_Items() {
	ctx := context.Background()
	var client hn.Client
	first, err := client.FirstSince(ctx, time.Now().Add(-10*time.Minute))
	if err != nil {
		log.Fatal(err)
	}
	latest, err := client.Latest(ctx)
	if err != nil {
		log.Fatal(err)
	}
	for item, err := range client.Items(ctx, first, latest+1) {
		if err != nil {
			log.Fatal(err)
		}
		if item.Type == hn.Story {
			fmt.Println(item.Title)
		}
	}
}

func ExampleItem_Words() {
	item := hn.Item{Text: "<p>It&#x27;s a <i>big</i> world, a small world"}
	fmt.Println(item.Words())
	// Output: [a big it s small world]
}
