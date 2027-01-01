package main

import (
	"bytes"
	"strings"
	"testing"
)

func execute(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	cmd := newCommand()
	cmd.SetArgs(args)
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	err := cmd.ExecuteContext(t.Context())
	return out.String(), err
}

func TestStatusOfEmptyDataset(t *testing.T) {
	out, err := execute(t, "status", "--repo", "me/news", "--local", t.TempDir(), "--dir", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"0 files, 0 items", "2006-10, 2006-11"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestBadFlags(t *testing.T) {
	t.Setenv("HN_LIVE_REPO", "")
	for name, tt := range map[string]struct {
		args []string
		want string
	}{
		"no repo":   {[]string{"status"}, "--repo"},
		"bad repo":  {[]string{"status", "--repo", "a/b/c"}, "--repo"},
		"bad month": {[]string{"status", "--repo", "a/b", "--from", "May"}, "YYYY-MM"},
		"too early": {[]string{"status", "--repo", "a/b", "--from", "2005-01"}, "2006-10"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := execute(t, tt.args...); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one with %q", err, tt.want)
			}
		})
	}
}
