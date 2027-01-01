//go:build unix

package hub

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeUV returns a dataset that runs a shell script in place of uv. The script
// finds its arguments and input in the files named args and stdin.
func fakeUV(t *testing.T, script string) (d *Dataset, dir string) {
	t.Helper()
	dir = t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CACHE_HOME", dir)
	path := filepath.Join(dir, "uv")
	script = "#!/bin/sh\ncd '" + dir + "'\necho \"$@\" >args\ncat >stdin\n" + script + "\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return &Dataset{ID: "me/news", Token: "secret", UV: path}, dir
}

func TestCommit(t *testing.T) {
	d, dir := fakeUV(t, `echo "{\"url\": \"https://example.com/$HF_TOKEN\"}"`)
	local := filepath.Join(dir, "month.parquet")
	if err := os.WriteFile(local, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	url, err := d.Commit(t.Context(), "Update", []Op{Put("data/a.parquet", local), Delete("today/b.parquet")})
	if err != nil || url != "https://example.com/secret" {
		t.Fatalf("Commit() = %q, %v", url, err)
	}
	stdin, _ := os.ReadFile(filepath.Join(dir, "stdin"))
	want := `{"repo":"me/news","endpoint":"https://huggingface.co","message":"Update",` +
		`"ops":[{"path":"data/a.parquet","local":"` + local + `"},{"path":"today/b.parquet"}]}`
	if string(stdin) != want {
		t.Errorf("request is\n%s, want\n%s", stdin, want)
	}
	args, _ := os.ReadFile(filepath.Join(dir, "args"))
	if strings.Contains(string(args), "secret") {
		t.Error("the token shows up in the process list")
	}
}

func TestCommitErrors(t *testing.T) {
	t.Run("from the Hub", func(t *testing.T) {
		d, _ := fakeUV(t, `echo '{"error": "no write access"}'`)
		if _, err := d.Commit(t.Context(), "Update", nil); err == nil || !strings.Contains(err.Error(), "no write access") {
			t.Errorf("error = %v", err)
		}
	})
	t.Run("rate limit", func(t *testing.T) {
		d, _ := fakeUV(t, `echo '{"error": "slow down", "rate_limited": true, "retry_after": 60}'`)
		_, err := d.Commit(t.Context(), "Update", nil)
		var limit *RateLimitError
		if !errors.As(err, &limit) || limit.RetryAfter != time.Minute {
			t.Errorf("error = %v, want a RateLimitError for a minute", err)
		}
	})
	t.Run("crash", func(t *testing.T) {
		d, _ := fakeUV(t, "echo 'no such package' >&2; exit 2")
		if _, err := d.Commit(t.Context(), "Update", nil); err == nil || !strings.Contains(err.Error(), "no such package") {
			t.Errorf("error = %v", err)
		}
	})
	t.Run("missing file", func(t *testing.T) {
		d, _ := fakeUV(t, "")
		_, err := d.Commit(t.Context(), "Update", []Op{Put("a", filepath.Join(t.TempDir(), "a"))})
		if !errors.Is(err, os.ErrNotExist) {
			t.Errorf("error = %v, want os.ErrNotExist", err)
		}
	})
}

func TestCommitStopsChildren(t *testing.T) {
	d, dir := fakeUV(t, "(sleep 2; touch finished) & wait")
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if _, err := d.Commit(ctx, "Update", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error = %v, want context.DeadlineExceeded", err)
	}
	time.Sleep(2500 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(dir, "finished")); err == nil {
		t.Error("the script's child kept running")
	}
}
