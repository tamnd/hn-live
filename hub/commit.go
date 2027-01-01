package hub

import (
	"bytes"
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

//go:embed commit.py
var commitScript []byte

// commitTimeout is long enough to upload a month over a slow connection.
const commitTimeout = 30 * time.Minute

type commitRequest struct {
	Repo     string     `json:"repo"`
	Endpoint string     `json:"endpoint"`
	Message  string     `json:"message"`
	Ops      []commitOp `json:"ops"`
}

type commitOp struct {
	Path  string `json:"path"`
	Local string `json:"local,omitempty"`
}

type commitResult struct {
	URL         string `json:"url"`
	Error       string `json:"error"`
	RateLimited bool   `json:"rate_limited"`
	RetryAfter  int    `json:"retry_after"`
}

// Commit applies all operations in a single commit on the main branch and
// returns the commit's URL. Either everything is published or nothing is.
func (d *Dataset) Commit(ctx context.Context, message string, ops []Op) (string, error) {
	url, err := d.commit(ctx, message, ops)
	if err != nil {
		return "", fmt.Errorf("hub: commit %q: %w", message, err)
	}
	return url, nil
}

func (d *Dataset) commit(ctx context.Context, message string, ops []Op) (string, error) {
	request := commitRequest{Repo: d.ID, Endpoint: d.url(), Message: message}
	for _, op := range ops {
		if op.Local != "" {
			if _, err := os.Stat(op.Local); err != nil {
				return "", err
			}
		}
		request.Ops = append(request.Ops, commitOp(op))
	}
	stdin, err := json.Marshal(request)
	if err != nil {
		return "", err
	}
	uv, err := d.uv()
	if err != nil {
		return "", err
	}
	script, err := saveScript()
	if err != nil {
		return "", err
	}

	ctx, cancel := context.WithTimeout(ctx, commitTimeout)
	defer cancel()
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, uv, "run", "--quiet", "--script", script)
	cmd.Stdin = bytes.NewReader(stdin)
	cmd.Stderr = &stderr
	cmd.Env = append(os.Environ(),
		"HF_TOKEN="+d.Token,
		"HF_HUB_DISABLE_PROGRESS_BARS=1",
		"HF_HUB_DISABLE_TELEMETRY=1",
	)
	cmd.WaitDelay = 10 * time.Second
	killGroup(cmd)

	stdout, err := cmd.Output()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		return "", fmt.Errorf("%w: %s", err, tail(stderr.String(), 500))
	}
	var result commitResult
	if err := json.Unmarshal(stdout, &result); err != nil {
		return "", fmt.Errorf("read the script's answer: %w", err)
	}
	switch {
	case result.RateLimited:
		return "", &RateLimitError{
			RetryAfter: time.Duration(result.RetryAfter) * time.Second,
			Message:    result.Error,
		}
	case result.Error != "":
		return "", errors.New(result.Error)
	}
	return result.URL, nil
}

// uv finds the uv binary. Its installer uses ~/.local/bin, which isn't always
// in the PATH of a screen session or a service.
func (d *Dataset) uv() (string, error) {
	path, err := exec.LookPath(cmp.Or(d.UV, "uv"))
	if err == nil || d.UV != "" {
		return path, err
	}
	if home, homeErr := os.UserHomeDir(); homeErr == nil {
		if path, err := exec.LookPath(filepath.Join(home, ".local", "bin", "uv")); err == nil {
			return path, nil
		}
	}
	return "", errors.New("uv is not installed, see https://docs.astral.sh/uv")
}

// saveScript puts the embedded script in the user's cache directory.
func saveScript() (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	path := filepath.Join(cache, "hn-live", "commit.py")
	if current, err := os.ReadFile(path); err == nil && bytes.Equal(current, commitScript) {
		return path, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	return path, os.WriteFile(path, commitScript, 0o644)
}

func tail(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		s = "..." + s[len(s)-n:]
	}
	return s
}
