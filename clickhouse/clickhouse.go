// Package clickhouse computes statistics over all of Hacker News. They come
// from the table that ClickHouse hosts on its public SQL playground, which is
// much faster than reading the whole dataset.
//
// The playground is a free service with limits on how much each address may
// read per hour. They leave plenty of room for summaries but not for copying
// the table.
package clickhouse

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Defaults for the public playground.
const (
	PlaygroundURL   = "https://sql-clickhouse.clickhouse.com"
	PlaygroundUser  = "demo"
	PlaygroundTable = "hackernews.hackernews"
)

// Client queries the table over ClickHouse's HTTP interface. The zero value
// talks to the public playground.
type Client struct {
	URL        string
	User       string
	Table      string
	HTTPClient *http.Client // defaults to a client with a 2 minute timeout
}

var defaultHTTPClient = &http.Client{Timeout: 2 * time.Minute}

// query runs a query and decodes each row of the result.
func query[Row any](ctx context.Context, c *Client, sql string) ([]Row, error) {
	params := url.Values{
		"user":           {cmp.Or(c.User, PlaygroundUser)},
		"default_format": {"JSONEachRow"},
		"output_format_json_quote_64bit_integers": {"0"},
	}
	endpoint := cmp.Or(c.URL, PlaygroundURL) + "/?" + params.Encode()
	sql = strings.ReplaceAll(sql, "{table}", cmp.Or(c.Table, PlaygroundTable))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(sql))
	if err != nil {
		return nil, err
	}
	resp, err := cmp.Or(c.HTTPClient, defaultHTTPClient).Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		message, _ := io.ReadAll(io.LimitReader(resp.Body, 1000))
		return nil, fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(message)))
	}
	var rows []Row
	for decoder := json.NewDecoder(resp.Body); ; {
		var row Row
		err := decoder.Decode(&row)
		if err == io.EOF {
			return rows, nil
		}
		if err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
}
