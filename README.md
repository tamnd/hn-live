# hn-live

[![CI](https://github.com/tamnd/hn-live/actions/workflows/ci.yml/badge.svg)](https://github.com/tamnd/hn-live/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/tamnd/hn-live.svg)](https://pkg.go.dev/github.com/tamnd/hn-live)

hn-live publishes Hacker News as a dataset on Hugging Face and adds new items every five minutes. It runs [open-index/hacker-news](https://huggingface.co/datasets/open-index/hacker-news), which has every story, comment, job and poll since 2006.

You can use it to publish a dataset of your own, or as a Go library for the Hacker News API, Parquet files and Hugging Face commits.

If you only want the data, you don't need hn-live. DuckDB reads it directly:

```sql
SELECT id, title, score
FROM 'hf://datasets/open-index/hacker-news/data/2026/*.parquet'
WHERE type = 1
ORDER BY score DESC
LIMIT 10;
```

## Install

Download a binary for Linux or macOS from the [releases page](https://github.com/tamnd/hn-live/releases), or build it with Go 1.27 and a C compiler:

```bash
go install github.com/tamnd/hn-live/cmd/hn-live@latest
```

Uploads need [uv](https://docs.astral.sh/uv/) as well. It runs a [short Python script](hub/commit.py) that makes the commits with Hugging Face's own client.

## Run your own dataset

Try it with a folder first. This fetches everything since the start of January 2027:

```bash
hn-live catchup --repo you/hacker-news --local ./dataset --from 2027-01
```

Then create an empty dataset on Hugging Face and an [access token](https://huggingface.co/settings/tokens) that can write to it:

```bash
export HF_TOKEN=hf_...
hn-live run --repo you/hacker-news --from 2027-01
```

`run` publishes the missing months, then the items since midnight, and then a new block every five minutes. You can stop it whenever you like. When it starts again, here or on another machine, it reads from the dataset what has been published and continues from there. Only run one at a time for each dataset.

The Hacker News API returns one item per request. hn-live gets a few hundred items per second, so a recent month takes about 15 minutes, and the whole history of about 50 million items takes more than a day. Without `--from` it starts in October 2006.

| Command | What it does |
|---|---|
| `hn-live run` | Publishes what is missing, then new items every five minutes |
| `hn-live catchup` | Publishes what is missing and exits |
| `hn-live status` | Shows what is published and what is missing |
| `hn-live card` | Publishes a fresh dataset card, or prints it with `--print` |
| `hn-live prune` | Lists live files that were left behind, and deletes them with `--delete` |

All of them take `--repo`, or the `HN_LIVE_REPO` environment variable. `hn-live help` has the other options.

To keep it running after you log out, start it in `screen` or `tmux`:

```bash
screen -dmS hn-live hn-live run --repo you/hacker-news
```

## How the dataset is laid out

```
data/2026/2026-12.parquet         one file per month
today/2027/01/01/09/35.parquet    five minutes of new items
stats.csv                         one row per month
stats_today.csv                   one row per live block
README.md                         the dataset card
```

Every commit contains the data together with the CSV files and the card, so they can't disagree.

- **Live blocks** are published about a minute after their five minutes are over. The two blocks before are checked again for items that showed up late.
- **The current month** is updated once a day, shortly after midnight UTC. The live blocks it now covers are deleted in the same commit.
- **Votes, replies and deletions** still change a lot in the first two days. So items are fetched again each day until they are two days old, and a month gets one last update two days after its end.

The columns are described on the [dataset card](https://huggingface.co/datasets/open-index/hacker-news#columns).

## Use it as a library

```bash
go get github.com/tamnd/hn-live
```

This prints the stories of the last ten minutes:

```go
var client hn.Client
first, err := client.FirstSince(ctx, time.Now().Add(-10*time.Minute))
if err != nil {
	return err
}
latest, err := client.Latest(ctx)
if err != nil {
	return err
}
for item, err := range client.Items(ctx, first, latest+1) {
	if err != nil {
		return err
	}
	if item.Type == hn.Story {
		fmt.Println(item.Title)
	}
}
```

| Package | What it is for |
|---|---|
| [`hnlive`](https://pkg.go.dev/github.com/tamnd/hn-live) | The publisher itself |
| [`hn`](https://pkg.go.dev/github.com/tamnd/hn-live/hn) | Read items from the official Hacker News API |
| [`parquet`](https://pkg.go.dev/github.com/tamnd/hn-live/parquet) | Write, merge and inspect the Parquet files |
| [`hub`](https://pkg.go.dev/github.com/tamnd/hn-live/hub) | Read, list and commit files of a Hugging Face dataset |
| [`stats`](https://pkg.go.dev/github.com/tamnd/hn-live/stats) | File names and the two CSV files |
| [`card`](https://pkg.go.dev/github.com/tamnd/hn-live/card) | Write the dataset card |
| [`clickhouse`](https://pkg.go.dev/github.com/tamnd/hn-live/clickhouse) | Statistics for the card, from the ClickHouse playground |

`hn`, `hub`, `stats`, `card` and `clickhouse` are plain Go. Only `parquet` and `hnlive` need cgo, for DuckDB.

[examples/export](examples/export/main.go) is a small program that saves the last few hours to a Parquet file.

## Development

```bash
go test ./...
go test ./card -update    # after changing the dataset card
```

The tests need neither network access nor a token. The card's text is in [card/README.md.tmpl](card/README.md.tmpl).

Bug reports and pull requests are welcome. Please open an issue before starting on something big.

## License

[MIT](LICENSE). The dataset itself has its own license, see its card.

hn-live isn't affiliated with Hacker News, Y Combinator, Hugging Face or ClickHouse.
