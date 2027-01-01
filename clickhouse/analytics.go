package clickhouse

import (
	"context"
	"fmt"
)

// Analytics summarizes the whole table. The dataset card shows these numbers.
type Analytics struct {
	Stories     int64 `json:"stories"`
	Comments    int64 `json:"comments"`
	Jobs        int64 `json:"jobs"`
	Polls       int64 `json:"polls"`
	PollOptions int64 `json:"poll_options"`
	Authors     int64 `json:"authors"`

	// The scores and comment counts below are for stories only.
	AverageScore    float64 `json:"average_score"`
	MedianScore     int64   `json:"median_score"`
	HighestScore    int64   `json:"highest_score"`
	Over100         int64   `json:"over_100"`
	Over1000        int64   `json:"over_1000"`
	AverageComments float64 `json:"average_comments"` // among stories with comments
	MostComments    int64   `json:"most_comments"`
	WithURL         int64   `json:"with_url"`

	TopAuthors []Ranked `json:"top_authors"` // by number of stories
	TopDomains []Ranked `json:"top_domains"`
}

// Ranked is one line of a top list.
type Ranked struct {
	Name  string `json:"name"`
	Count int64  `json:"count"`
}

const totalsQuery = `
SELECT
    countIf(type = 'story')   AS stories,
    countIf(type = 'comment') AS comments,
    countIf(type = 'job')     AS jobs,
    countIf(type = 'poll')    AS polls,
    countIf(type = 'pollopt') AS poll_options,
    uniqExactIf(by, by != '') AS authors,
    round(avgIf(score, type = 'story'), 1)                       AS average_score,
    toInt64(medianExactIf(score, type = 'story'))                AS median_score,
    maxIf(score, type = 'story')                                 AS highest_score,
    countIf(type = 'story' AND score >= 100)                     AS over_100,
    countIf(type = 'story' AND score >= 1000)                    AS over_1000,
    round(avgIf(descendants, type = 'story' AND descendants > 0), 1) AS average_comments,
    maxIf(descendants, type = 'story')                           AS most_comments,
    countIf(type = 'story' AND url != '')                        AS with_url
FROM {table}`

const topAuthorsQuery = `
SELECT by AS name, count() AS count
FROM {table}
WHERE type = 'story' AND by != ''
GROUP BY name ORDER BY count DESC LIMIT 15`

const topDomainsQuery = `
SELECT domain(url) AS name, count() AS count
FROM {table}
WHERE type = 'story' AND url != ''
GROUP BY name HAVING name != '' ORDER BY count DESC LIMIT 10`

// Analytics computes the summary. It scans the full table, so keep the result
// for a while instead of asking for it every few minutes.
func (c *Client) Analytics(ctx context.Context) (*Analytics, error) {
	totals, err := query[Analytics](ctx, c, totalsQuery)
	if err != nil {
		return nil, fmt.Errorf("clickhouse: totals: %w", err)
	}
	if len(totals) != 1 {
		return nil, fmt.Errorf("clickhouse: totals have %d rows", len(totals))
	}
	a := &totals[0]
	if a.TopAuthors, err = query[Ranked](ctx, c, topAuthorsQuery); err != nil {
		return nil, fmt.Errorf("clickhouse: top authors: %w", err)
	}
	if a.TopDomains, err = query[Ranked](ctx, c, topDomainsQuery); err != nil {
		return nil, fmt.Errorf("clickhouse: top domains: %w", err)
	}
	return a, nil
}
