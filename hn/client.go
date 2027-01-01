package hn

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"iter"
	"net/http"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"
)

// URL is the address of the official API.
const URL = "https://hacker-news.firebaseio.com/v0"

// Client reads items from the official Hacker News API. Items show up there
// the moment they are posted. The API has no rate limit, but it only returns
// one item per request, so Items sends many requests at the same time.
//
// The zero value is ready to use.
type Client struct {
	URL        string        // defaults to URL
	HTTPClient *http.Client  // defaults to a client with a 30 second timeout
	Parallel   int           // requests at the same time, defaults to 100
	RetryDelay time.Duration // wait before the first retry, defaults to 1 second
}

// Latest returns the ID of the newest item.
func (c *Client) Latest(ctx context.Context) (uint32, error) {
	var id uint32
	if err := c.get(ctx, "maxitem", &id); err != nil {
		return 0, fmt.Errorf("hn: newest item: %w", err)
	}
	return id, nil
}

// Item returns one item, or nil if the API has nothing for this ID.
func (c *Client) Item(ctx context.Context, id uint32) (*Item, error) {
	var raw *rawItem
	if err := c.get(ctx, fmt.Sprintf("item/%d", id), &raw); err != nil {
		return nil, fmt.Errorf("hn: item %d: %w", id, err)
	}
	if raw == nil {
		return nil, nil
	}
	item := raw.item()
	return &item, nil
}

// batch is how many items are fetched before they are handed out in order.
const batch = 1000

// Items returns the items with an ID in [from, to), ordered by ID. IDs the API
// has nothing for are skipped. After an error the sequence ends.
func (c *Client) Items(ctx context.Context, from, to uint32) iter.Seq2[Item, error] {
	return func(yield func(Item, error) bool) {
		for ; from < to; from += min(batch, to-from) {
			found := make([]*Item, min(batch, to-from))
			group, ctx := errgroup.WithContext(ctx)
			group.SetLimit(cmp.Or(c.Parallel, defaultParallel))
			for i := range found {
				group.Go(func() (err error) {
					found[i], err = c.Item(ctx, from+uint32(i))
					return err
				})
			}
			if err := group.Wait(); err != nil {
				yield(Item{}, err)
				return
			}
			for _, item := range found {
				if item != nil && !yield(*item, nil) {
					return
				}
			}
		}
	}
}

// FirstSince returns the ID of the first item created at t or later, or the
// next ID to be given out if there is none yet. It relies on newer items
// having higher IDs, which holds for all but a few very old items.
func (c *Client) FirstSince(ctx context.Context, t time.Time) (uint32, error) {
	latest, err := c.Latest(ctx)
	if err != nil {
		return 0, err
	}
	// The wanted ID is in [low, high]. Mostly it is a recent one, so look near
	// the end first and go back in growing steps.
	low, high := uint32(1), latest+1
	for step := uint32(128); step < high; step *= 2 {
		probe := latest + 1 - step
		before, err := c.before(ctx, probe, high, t)
		if err != nil {
			return 0, err
		}
		if before {
			low = probe + 1
			break
		}
		high = probe
	}
	for low < high {
		middle := low + (high-low)/2
		before, err := c.before(ctx, middle, high, t)
		if err != nil {
			return 0, err
		}
		if before {
			low = middle + 1
		} else {
			high = middle
		}
	}
	return low, nil
}

// before reports whether the item was created before t. The next item that
// exists stands in for a missing one. There may be none up to end, and then
// the answer is no.
func (c *Client) before(ctx context.Context, id, end uint32, t time.Time) (bool, error) {
	for ; id < end; id++ {
		item, err := c.Item(ctx, id)
		if err != nil {
			return false, err
		}
		if item != nil {
			return item.Time.Before(t), nil
		}
	}
	return false, nil
}

// rawItem is an item as the API writes it.
type rawItem struct {
	ID          uint32   `json:"id"`
	Type        string   `json:"type"`
	By          string   `json:"by"`
	Time        int64    `json:"time"`
	Title       string   `json:"title"`
	URL         string   `json:"url"`
	Text        string   `json:"text"`
	Score       int32    `json:"score"`
	Parent      uint32   `json:"parent"`
	Poll        uint32   `json:"poll"`
	Kids        []uint32 `json:"kids"`
	Parts       []uint32 `json:"parts"`
	Descendants int32    `json:"descendants"`
	Dead        bool     `json:"dead"`
	Deleted     bool     `json:"deleted"`
}

func (r *rawItem) item() Item {
	return Item{
		ID:          r.ID,
		Type:        ParseType(r.Type),
		By:          r.By,
		Time:        time.Unix(r.Time, 0).UTC(),
		Title:       r.Title,
		URL:         r.URL,
		Text:        r.Text,
		Score:       r.Score,
		Parent:      r.Parent,
		Poll:        r.Poll,
		Kids:        r.Kids,
		Parts:       r.Parts,
		Descendants: r.Descendants,
		Dead:        r.Dead,
		Deleted:     r.Deleted,
	}
}

const defaultParallel = 100

var defaultHTTPClient = func() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = defaultParallel // the default of 2 would reconnect all the time
	return &http.Client{Transport: transport, Timeout: 30 * time.Second}
}()

// get fetches a JSON document. It tries again after network errors, rate
// limits and server errors.
func (c *Client) get(ctx context.Context, name string, into any) error {
	address := cmp.Or(c.URL, URL) + "/" + name + ".json"
	delay := cmp.Or(c.RetryDelay, time.Second)
	for try := 1; ; try++ {
		again, err := c.getOnce(ctx, address, into)
		if err == nil || !again || try == 6 {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
			delay *= 2
		}
	}
}

func (c *Client) getOnce(ctx context.Context, address string, into any) (again bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return false, err
	}
	resp, err := cmp.Or(c.HTTPClient, defaultHTTPClient).Do(req)
	if err != nil {
		return true, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return true, err
	}
	if resp.StatusCode != http.StatusOK {
		again := resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests
		return again, fmt.Errorf("%s: %.200s", resp.Status, strings.TrimSpace(string(body)))
	}
	return false, json.Unmarshal(body, into)
}
