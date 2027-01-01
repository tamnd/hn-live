package clickhouse

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func serve(t *testing.T, answer func(w http.ResponseWriter, query string)) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.FormValue("user"); got != "demo" {
			t.Errorf("user = %q", got)
		}
		query, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		answer(w, string(query))
	}))
	t.Cleanup(server.Close)
	return &Client{URL: server.URL}
}

func TestAnalytics(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, query string) {
		if !strings.Contains(query, "FROM "+PlaygroundTable) {
			t.Errorf("no table in %q", query)
		}
		switch {
		case strings.Contains(query, "countIf"):
			fmt.Fprintln(w, `{"stories":6000000,"comments":44000000,"average_score":12.5,"median_score":1}`)
		case strings.Contains(query, "domain(url)"):
			fmt.Fprintln(w, `{"name":"github.com","count":200000}`+"\n"+`{"name":"medium.com","count":100000}`)
		default:
			fmt.Fprintln(w, `{"name":"someone","count":50000}`)
		}
	})
	a, err := c.Analytics(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if a.Stories != 6000000 || a.AverageScore != 12.5 || a.MedianScore != 1 {
		t.Errorf("totals = %+v", a)
	}
	if len(a.TopDomains) != 2 || a.TopDomains[1] != (Ranked{"medium.com", 100000}) || len(a.TopAuthors) != 1 {
		t.Errorf("top lists = %+v, %+v", a.TopDomains, a.TopAuthors)
	}
}

func TestAnalyticsErrors(t *testing.T) {
	for name, answer := range map[string]func(w http.ResponseWriter, query string){
		"QUOTA_EXCEEDED": func(w http.ResponseWriter, _ string) { http.Error(w, "QUOTA_EXCEEDED", 500) },
		"unexpected EOF": func(w http.ResponseWriter, _ string) { fmt.Fprint(w, `{"stories":6000`) },
		"0 rows":         func(http.ResponseWriter, string) {},
	} {
		if _, err := serve(t, answer).Analytics(t.Context()); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("error = %v, want one with %q", err, name)
		}
	}
}
