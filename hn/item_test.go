package hn

import (
	"slices"
	"testing"
)

func TestWords(t *testing.T) {
	// The expected values come from the words column in ClickHouse's table.
	tests := []struct {
		text string
		want []string
	}{
		{"", nil},
		{"Guys do visit &amp; ingest a public repository :)", []string{"a", "do", "guys", "ingest", "public", "repository", "visit"}},
		{"Rubik&#x27;s", []string{"rubik", "s"}},
		{"don’t", []string{"don", "t"}},
		{"one<p>two two", []string{"one", "two"}},
		{`<a href="https:&#x2F;&#x2F;example.com">link</a>`, []string{"link"}},
	}
	for _, tt := range tests {
		if got := (Item{Title: "ignored", Text: tt.text}).Words(); !slices.Equal(got, tt.want) {
			t.Errorf("Words(%q) = %q, want %q", tt.text, got, tt.want)
		}
	}
}

func TestParseType(t *testing.T) {
	for name, want := range map[string]Type{"story": Story, "pollopt": PollOption, "job": Job, "author_pg": 0} {
		if got := ParseType(name); got != want {
			t.Errorf("ParseType(%q) = %d, want %d", name, got, want)
		}
	}
}
