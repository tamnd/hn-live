package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	hnlive "github.com/tamnd/hn-live"
	"github.com/tamnd/hn-live/clickhouse"
	"github.com/tamnd/hn-live/hn"
	"github.com/tamnd/hn-live/hub"
	"github.com/tamnd/hn-live/stats"
)

// version is set by the release build.
var version string

type options struct {
	repo  string
	local string
	dir   string
	from  string
}

func newCommand() *cobra.Command {
	var opts options
	root := &cobra.Command{
		Use:   "hn-live",
		Short: "Publish Hacker News as a live dataset on Hugging Face",
		Long: `hn-live publishes Hacker News as Parquet files on Hugging Face, one per month,
and adds new items every five minutes.

It needs an access token with write permission in HF_TOKEN. With --local it
writes to a folder instead, which is a good way to try it.`,
		Version:       buildVersion(),
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	flags := root.PersistentFlags()
	flags.StringVar(&opts.repo, "repo", os.Getenv("HN_LIVE_REPO"), "dataset to publish to, as `owner/name` (default $HN_LIVE_REPO)")
	flags.StringVar(&opts.local, "local", "", "publish to this `folder` instead of Hugging Face")
	flags.StringVar(&opts.dir, "dir", "", "`folder` for temporary files (default the user's cache folder)")
	flags.StringVar(&opts.from, "from", stats.FirstMonth.String(), "first `month` of the dataset")

	root.AddCommand(
		runCommand(&opts),
		catchUpCommand(&opts),
		statusCommand(&opts),
		cardCommand(&opts),
		pruneCommand(&opts),
	)
	return root
}

func runCommand(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "run",
		Short: "Publish what is missing, then new items every five minutes",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			p, err := opts.publisher(cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			return p.Run(cmd.Context())
		},
	}
}

func catchUpCommand(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "catchup",
		Short: "Publish what is missing and exit",
		Args:  cobra.NoArgs,
		RunE: opts.synced(func(ctx context.Context, p *hnlive.Publisher, _ io.Writer) error {
			return errors.Join(p.CatchUp(ctx), p.PublishBlocks(ctx))
		}),
	}
}

func statusCommand(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show what is published and what is missing",
		Args:  cobra.NoArgs,
		RunE: opts.synced(func(ctx context.Context, p *hnlive.Publisher, out io.Writer) error {
			return printStatus(out, p)
		}),
	}
}

func printStatus(out io.Writer, p *hnlive.Publisher) error {
	table := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	months := p.Months()
	var items int64
	var newest stats.MonthRow
	for _, row := range months {
		items += row.Count
		if newest.Month.Compare(row.Month) < 0 {
			newest = row
		}
	}
	fmt.Fprintf(table, "Months\t%d files, %d items\n", len(months), items)
	if len(months) > 0 {
		fmt.Fprintf(table, "Newest month\t%s, %d items, published %s\n", newest.Month, newest.Count, newest.CommittedAt.Format(time.DateTime))
	}
	blocks := p.Blocks()
	var live int64
	var last time.Time
	for _, row := range blocks {
		live += row.Count
		if row.Start.After(last) {
			last = row.Start
		}
	}
	fmt.Fprintf(table, "Live blocks\t%d, %d items\n", len(blocks), live)
	if len(blocks) > 0 {
		fmt.Fprintf(table, "Newest block\t%s\n", last.Format("2006-01-02 15:04"))
	}
	var due []string
	for _, month := range p.Due() {
		due = append(due, month.String())
	}
	fmt.Fprintf(table, "To be updated\t%s\n", cmp.Or(strings.Join(due, ", "), "nothing"))
	return table.Flush()
}

func cardCommand(opts *options) *cobra.Command {
	var show bool
	cmd := &cobra.Command{
		Use:   "card",
		Short: "Publish a fresh dataset card",
		Args:  cobra.NoArgs,
		RunE: opts.synced(func(ctx context.Context, p *hnlive.Publisher, out io.Writer) error {
			if show {
				return p.WriteCard(ctx, out)
			}
			return p.PublishCard(ctx)
		}),
	}
	cmd.Flags().BoolVar(&show, "print", false, "print the card instead of publishing it")
	return cmd
}

func pruneCommand(opts *options) *cobra.Command {
	var remove bool
	cmd := &cobra.Command{
		Use:   "prune",
		Short: "Find live blocks that were left behind",
		Long: `Find live blocks that are in the dataset but not in stats_today.csv. They repeat
items from the monthly files. Without --delete they are only listed.`,
		Args: cobra.NoArgs,
		RunE: opts.synced(func(ctx context.Context, p *hnlive.Publisher, out io.Writer) error {
			files, err := p.Leftovers(ctx)
			if err != nil {
				return err
			}
			if remove {
				return p.Prune(ctx, files)
			}
			for _, file := range files {
				fmt.Fprintln(out, file)
			}
			return nil
		}),
	}
	cmd.Flags().BoolVar(&remove, "delete", false, "delete them")
	return cmd
}

// synced wraps a command that needs to know what is published.
func (o *options) synced(run func(context.Context, *hnlive.Publisher, io.Writer) error) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, _ []string) error {
		p, err := o.publisher(cmd.ErrOrStderr())
		if err != nil {
			return err
		}
		if err := p.Sync(cmd.Context()); err != nil {
			return err
		}
		return run(cmd.Context(), p, cmd.OutOrStdout())
	}
}

func (o *options) publisher(logs io.Writer) (*hnlive.Publisher, error) {
	owner, name, ok := strings.Cut(o.repo, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return nil, errors.New("set --repo to the dataset, as owner/name")
	}
	from, err := stats.ParseMonth(o.from)
	if err != nil {
		return nil, err
	}
	if from.Compare(stats.FirstMonth) < 0 {
		return nil, fmt.Errorf("Hacker News started in %s", stats.FirstMonth)
	}
	dir := o.dir
	if dir == "" {
		cache, err := os.UserCacheDir()
		if err != nil {
			return nil, err
		}
		dir = filepath.Join(cache, "hn-live", owner, name)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	var repo hnlive.Repository = &hub.Dataset{ID: o.repo, Token: os.Getenv("HF_TOKEN")}
	if o.local != "" {
		repo = hnlive.Folder(o.local)
	}
	return &hnlive.Publisher{
		Name:      o.repo,
		Repo:      repo,
		Source:    &hn.Client{},
		Dir:       dir,
		From:      from,
		Log:       slog.New(slog.NewTextHandler(logs, nil)),
		Analytics: new(clickhouse.Client).Analytics,
	}, nil
}

// buildVersion falls back to what the Go toolchain recorded, which covers
// go install.
func buildVersion() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		return cmp.Or(info.Main.Version, "unknown")
	}
	return "unknown"
}
