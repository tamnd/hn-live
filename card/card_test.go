package card

import (
	"bytes"
	"flag"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/tamnd/hn-live/clickhouse"
	"github.com/tamnd/hn-live/stats"
)

var update = flag.Bool("update", false, "rewrite testdata/README.md")

func example() Data {
	return Data{
		Repo: "me/hacker-news",
		Months: []stats.MonthRow{
			{Month: stats.Month{Year: 2026, Month: time.December}, File: stats.File{Count: 431839, Bytes: 104_000_000}},
			{Month: stats.Month{Year: 2006, Month: time.October}, File: stats.File{Count: 62, Bytes: 16_000}},
			{Month: stats.Month{Year: 2006, Month: time.November}},
		},
		Blocks: []stats.BlockRow{
			{Start: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), File: stats.File{Count: 40}},
			{Start: time.Date(2027, 1, 1, 0, 5, 0, 0, time.UTC)},
			{Start: time.Date(2027, 1, 1, 1, 0, 0, 0, time.UTC), File: stats.File{Count: 20}},
		},
		Analytics: &clickhouse.Analytics{
			Stories: 6_000_000, Comments: 44_000_000, Jobs: 18_000, Polls: 2_200, PollOptions: 15_000, Authors: 1_200_000,
			AverageScore: 12.5, MedianScore: 1, HighestScore: 6015, Over100: 220_000, Over1000: 3_100,
			AverageComments: 15.1, MostComments: 9_000, WithURL: 5_400_000,
			TopAuthors: []clickhouse.Ranked{{Name: "someone", Count: 50_000}},
			TopDomains: []clickhouse.Ranked{{Name: "github.com", Count: 200_000}, {Name: "example.com", Count: 900}},
		},
		Now: time.Date(2027, 1, 1, 1, 6, 0, 0, time.UTC),
	}
}

func render(t *testing.T, d Data) string {
	t.Helper()
	var out bytes.Buffer
	if err := Render(&out, d); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// Run go test ./card -update after changing the template, and read the diff.
func TestRender(t *testing.T) {
	got := render(t, example())
	const golden = "testdata/README.md"
	if *update {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("the card differs from %s. Run go test ./card -update and check the diff", golden)
	}
}

func TestRenderWithoutOptionalParts(t *testing.T) {
	d := example()
	d.Blocks, d.Analytics = nil, nil
	got := render(t, d)
	for _, unwanted := range []string{"config_name: today", "## Live items", "## What people post", "<no value>"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("card has %q", unwanted)
		}
	}
	render(t, Data{Repo: "me/empty"}) // must not panic
}

func TestContentsLinksWork(t *testing.T) {
	got := render(t, example())
	for line := range strings.Lines(got) {
		_, anchor, ok := strings.Cut(strings.TrimSpace(line), "](#")
		if !ok {
			continue
		}
		heading := "\n## " + strings.ReplaceAll(strings.TrimSuffix(anchor, ")"), "-", " ") + "\n"
		if !strings.Contains(strings.ToLower(got), heading) {
			t.Errorf("no heading for #%s", anchor)
		}
	}
}

func TestNumbers(t *testing.T) {
	for n, want := range map[int64]string{0: "0", 999: "999", 1000: "1,000", 51099226: "51,099,226"} {
		if got := number(n); got != want {
			t.Errorf("number(%d) = %q, want %q", n, got, want)
		}
	}
	for part, want := range map[int64]string{0: "0%", 5: "0.05%", 10000: "100.0%", 2500: "25.0%"} {
		if got := percent(part, 10000); got != want {
			t.Errorf("percent(%d) = %q, want %q", part, got, want)
		}
	}
}
