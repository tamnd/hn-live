package hub

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

func serve(t *testing.T, handler http.HandlerFunc) *Dataset {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return &Dataset{ID: "me/news", Token: "secret", URL: server.URL}
}

func TestOpen(t *testing.T) {
	d := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer secret" {
			t.Errorf("Authorization = %q", got)
		}
		if r.URL.Path != "/datasets/me/news/resolve/main/stats.csv" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, "year,month")
	})
	file, err := d.Open(t.Context(), "stats.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if data, err := io.ReadAll(file); err != nil || string(data) != "year,month" {
		t.Errorf("read %q, %v", data, err)
	}
	if _, err := d.Open(t.Context(), "other.csv"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("error for a missing file = %v, want fs.ErrNotExist", err)
	}
}

func TestListFollowsPages(t *testing.T) {
	d := serve(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path != "/api/datasets/me/news/tree/main/data":
			http.NotFound(w, r)
		case r.FormValue("cursor") == "":
			w.Header().Set("Link", fmt.Sprintf(`<http://%s%s?recursive=true&cursor=2>; rel="next"`, r.Host, r.URL.Path))
			fmt.Fprint(w, `[{"type":"directory","path":"data/2006"},{"type":"file","path":"data/2006/2006-10.parquet"}]`)
		default:
			fmt.Fprint(w, `[{"type":"file","path":"data/2006/2006-11.parquet"}]`)
		}
	})
	files, err := d.List(t.Context(), "data")
	want := []string{"data/2006/2006-10.parquet", "data/2006/2006-11.parquet"}
	if err != nil || !slices.Equal(files, want) {
		t.Errorf("List() = %q, %v, want %q", files, err, want)
	}
	if files, err := d.List(t.Context(), "today"); err != nil || len(files) != 0 {
		t.Errorf("List() of a missing folder = %q, %v", files, err)
	}
}

func TestRateLimit(t *testing.T) {
	d := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "90")
		http.Error(w, "slow down", http.StatusTooManyRequests)
	})
	_, err := d.List(t.Context(), "data")
	var limit *RateLimitError
	if !errors.As(err, &limit) || limit.RetryAfter != 90*time.Second {
		t.Errorf("error = %v, want a RateLimitError for 90 seconds", err)
	}
}
