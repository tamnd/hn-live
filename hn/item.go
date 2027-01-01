// Package hn reads stories, comments and everything else from the official
// Hacker News API.
package hn

import (
	"html"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Type is the kind of an item. The values match the integers stored in the
// dataset's type column.
type Type int8

const (
	Story      Type = 1
	Comment    Type = 2
	Poll       Type = 3
	PollOption Type = 4
	Job        Type = 5
)

var typeNames = map[string]Type{
	"story":   Story,
	"comment": Comment,
	"poll":    Poll,
	"pollopt": PollOption,
	"job":     Job,
}

// ParseType converts an API type name such as "story" or "pollopt". It returns
// 0 for names it doesn't know.
func ParseType(name string) Type { return typeNames[name] }

// Item is one story, comment, job, poll or poll option.
type Item struct {
	ID          uint32
	Type        Type
	By          string
	Time        time.Time
	Title       string
	URL         string
	Text        string // HTML, as Hacker News stores it
	Score       int32
	Parent      uint32
	Poll        uint32
	Kids        []uint32
	Parts       []uint32
	Descendants int32 // comments anywhere below a story
	Dead        bool
	Deleted     bool
}

var (
	tagPattern  = regexp.MustCompile(`<[^>]*>`)
	wordPattern = regexp.MustCompile(`\w+`)
)

// Words returns the distinct lowercase words of the item's text in sorted
// order. Only the text counts, not the title, and "don't" becomes "don" and
// "t". The oldest files in the dataset were exported from ClickHouse, and this
// gives the same result as its words column.
func (i Item) Words() []string {
	text := html.UnescapeString(tagPattern.ReplaceAllString(i.Text, " "))
	words := wordPattern.FindAllString(strings.ToLower(text), -1)
	slices.Sort(words)
	return slices.Compact(words)
}
