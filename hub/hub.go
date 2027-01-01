// Package hub publishes files to a dataset on the Hugging Face Hub.
//
// Listing and reading go straight to the Hub's HTTP API. Commits go through a
// small Python script that uses the official huggingface_hub client, because
// that is the only complete implementation of the Hub's Xet storage. The
// script is embedded and runs with uv, which installs what it needs.
package hub

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// URL is the address of the Hugging Face Hub.
const URL = "https://huggingface.co"

// Dataset is a dataset repository on the Hub.
type Dataset struct {
	ID         string // such as "open-index/hacker-news"
	Token      string // needed for commits and for private datasets
	URL        string // defaults to the public Hub
	UV         string // path of the uv binary, looked up when empty
	HTTPClient *http.Client
}

// Op adds, replaces or deletes one file in a commit.
type Op struct {
	Path  string // path in the dataset
	Local string // file to upload, empty to delete Path
}

// Put uploads the file at local to path.
func Put(path, local string) Op { return Op{Path: path, Local: local} }

// Delete removes path from the dataset.
func Delete(path string) Op { return Op{Path: path} }

// RateLimitError means the Hub asked for fewer requests.
type RateLimitError struct {
	RetryAfter time.Duration // zero if the Hub didn't say
	Message    string
}

func (e *RateLimitError) Error() string {
	if e.RetryAfter == 0 {
		return "rate limited: " + e.Message
	}
	return fmt.Sprintf("rate limited for %s: %s", e.RetryAfter, e.Message)
}

// Open reads a file from the main branch. The error is fs.ErrNotExist when the
// dataset has no such file. The caller closes the reader.
func (d *Dataset) Open(ctx context.Context, path string) (io.ReadCloser, error) {
	resp, err := d.get(ctx, fmt.Sprintf("%s/datasets/%s/resolve/main/%s", d.url(), d.ID, path))
	if err != nil {
		return nil, fmt.Errorf("hub: open %s: %w", path, err)
	}
	return resp.Body, nil
}

// List returns the paths of all files below a directory on the main branch. A
// missing directory has no files.
func (d *Dataset) List(ctx context.Context, dir string) ([]string, error) {
	var files []string
	next := fmt.Sprintf("%s/api/datasets/%s/tree/main/%s?recursive=true", d.url(), d.ID, url.PathEscape(dir))
	for next != "" {
		resp, err := d.get(ctx, next)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("hub: list %s: %w", dir, err)
		}
		var page []struct {
			Type string `json:"type"`
			Path string `json:"path"`
		}
		err = json.NewDecoder(resp.Body).Decode(&page)
		_ = resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("hub: list %s: %w", dir, err)
		}
		for _, entry := range page {
			if entry.Type == "file" {
				files = append(files, entry.Path)
			}
		}
		next = nextPage(resp.Header.Get("Link"))
	}
	return files, nil
}

var nextLink = regexp.MustCompile(`<([^>]+)>;\s*rel="next"`)

func nextPage(link string) string {
	if match := nextLink.FindStringSubmatch(link); match != nil {
		return match[1]
	}
	return ""
}

func (d *Dataset) url() string { return strings.TrimSuffix(cmp.Or(d.URL, URL), "/") }

var defaultHTTPClient = func() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = time.Minute
	return &http.Client{Transport: transport}
}()

func (d *Dataset) get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if d.Token != "" {
		req.Header.Set("Authorization", "Bearer "+d.Token)
	}
	resp, err := cmp.Or(d.HTTPClient, defaultHTTPClient).Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusOK {
		return resp, nil
	}
	defer func() { _ = resp.Body.Close() }()
	message, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
	text := strings.TrimSpace(string(message))
	switch resp.StatusCode {
	case http.StatusNotFound:
		return nil, fs.ErrNotExist
	case http.StatusTooManyRequests:
		seconds, _ := time.ParseDuration(resp.Header.Get("Retry-After") + "s")
		return nil, &RateLimitError{RetryAfter: seconds, Message: text}
	}
	return nil, fmt.Errorf("%s: %s", resp.Status, text)
}
