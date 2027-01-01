package hn

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func serve(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return &Client{URL: server.URL, RetryDelay: time.Millisecond}
}

// site serves n items, one every ten seconds. Every seventh ID is missing.
func site(t *testing.T, n uint32) *Client {
	return serve(t, func(w http.ResponseWriter, r *http.Request) {
		var id uint32
		if r.URL.Path == "/maxitem.json" {
			fmt.Fprint(w, n)
		} else if _, err := fmt.Sscanf(r.URL.Path, "/item/%d.json", &id); err != nil || id < 1 || id > n {
			t.Errorf("unexpected request for %s", r.URL.Path)
		} else if id%7 == 0 {
			fmt.Fprint(w, "null")
		} else {
			fmt.Fprintf(w, `{"id": %d, "type": "story", "time": %d}`, id, id*10)
		}
	})
}

func TestItem(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"by": "ann", "dead": true, "descendants": 2, "id": 11, "kids": [13, 12], "score": 3,
			"text": "because", "time": 1100, "title": "Ask HN: Why?", "type": "story"}`)
	})
	got, err := c.Item(t.Context(), 11)
	if err != nil {
		t.Fatal(err)
	}
	want := &Item{ID: 11, Type: Story, By: "ann", Time: time.Unix(1100, 0).UTC(), Title: "Ask HN: Why?",
		Text: "because", Score: 3, Kids: []uint32{13, 12}, Descendants: 2, Dead: true}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Item() =\n%+v, want\n%+v", got, want)
	}
}

func TestItems(t *testing.T) {
	c := site(t, 3000)
	next := uint32(5)
	for item, err := range c.Items(t.Context(), 5, 2501) {
		if err != nil {
			t.Fatal(err)
		}
		if next%7 == 0 {
			next++
		}
		if item.ID != next {
			t.Fatalf("got item %d, want %d", item.ID, next)
		}
		next++
	}
	if next != 2501 {
		t.Errorf("stopped before %d, want 2501", next)
	}
	for item, err := range c.Items(t.Context(), 5, 5) {
		t.Errorf("an empty range has %v, %v", item, err)
	}
}

func TestItemsStopsAtError(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) })
	rounds := 0
	for _, err := range c.Items(t.Context(), 1, 5000) {
		rounds++
		if err == nil || !strings.Contains(err.Error(), "403") {
			t.Errorf("error = %v, want one with 403", err)
		}
	}
	if rounds != 1 {
		t.Errorf("%d rounds, want 1", rounds)
	}
}

func TestFirstSince(t *testing.T) {
	c := site(t, 1000)
	for seconds, want := range map[int64]uint32{
		0:     1,
		10:    1,
		11:    2,
		60:    6,
		5000:  500,
		5001:  501,
		9999:  1000,
		10000: 1000,
		10001: 1001, // nothing yet
	} {
		if got, err := c.FirstSince(t.Context(), time.Unix(seconds, 0)); err != nil || got != want {
			t.Errorf("FirstSince(%d) = %d, %v, want %d", seconds, got, err, want)
		}
	}
	// Item 7 is missing, so either 7 or 8 marks the same place.
	if got, err := c.FirstSince(t.Context(), time.Unix(61, 0)); err != nil || got != 7 && got != 8 {
		t.Errorf("FirstSince(61) = %d, %v, want 7 or 8", got, err)
	}
}

func TestRetries(t *testing.T) {
	tests := []struct {
		name     string
		statuses []int // answers before the good one
		requests int32
		wantErr  string
	}{
		{"server errors", []int{500, 503, 429}, 4, ""},
		{"gives up", []int{500, 500, 500, 500, 500, 502}, 6, "502"},
		{"no permission", []int{401}, 1, "401"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			c := serve(t, func(w http.ResponseWriter, _ *http.Request) {
				if n := int(requests.Add(1)); n <= len(tt.statuses) {
					w.WriteHeader(tt.statuses[n-1])
					return
				}
				fmt.Fprint(w, "42")
			})
			_, err := c.Latest(t.Context())
			if tt.wantErr == "" && err != nil {
				t.Fatal(err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("error = %v, want one with %q", err, tt.wantErr)
			}
			if got := requests.Load(); got != tt.requests {
				t.Errorf("%d requests, want %d", got, tt.requests)
			}
		})
	}
}
