---
license: odc-by
task_categories:
- text-generation
- feature-extraction
- text-classification
- question-answering
language:
- en
pretty_name: Hacker News - Complete Archive
size_categories:
- 10M<n<100M
tags:
- hacker-news
- forum
- text
- parquet
- community
- tech
- comments
- live-updated
configs:
- config_name: default
  data_files:
  - split: train
    path: data/*/*.parquet
- config_name: today
  data_files:
  - split: train
    path: today/**/*.parquet
---

# Hacker News - Complete Archive

Every story, comment, job and poll posted to [Hacker News](https://news.ycombinator.com) since October 2006, as Parquet files. New items are added every five minutes.

| | |
|---|---|
| **Items** | 431,961 |
| **Months** | 2006-10 to 2026-12 |
| **Download size** | 104 MB |
| **Last updated** | 2027-01-01 01:06 UTC |

## Contents

- [Quick start](#quick-start)
- [Files](#files)
- [Columns](#columns)
- [Live items](#live-items)
- [Items per year](#items-per-year)
- [What people post](#what-people-post)
- [More ways to load the data](#more-ways-to-load-the-data)
- [Things to know](#things-to-know)
- [How it is made](#how-it-is-made)
- [Personal information](#personal-information)
- [License and credits](#license-and-credits)

## Quick start

DuckDB can query the files where they are, without downloading the dataset first:

```sql
-- The 20 highest scoring stories of 2024
SELECT id, title, "by", score, url, time
FROM 'hf://datasets/me/hacker-news/data/2024/*.parquet'
WHERE type = 1
ORDER BY score DESC
LIMIT 20;
```

Or stream it with the `datasets` library:

```python
from datasets import load_dataset

items = load_dataset("me/hacker-news", split="train", streaming=True)
for item in items.take(10):
    print(item["id"], item["by"], item["title"])
```

## Files

There is one file per calendar month. Items posted since the last monthly update are in small files that cover five minutes each.

```
data/2006/2006-10.parquet         the first month
...
data/2026/2026-12.parquet         the newest month
today/2027/01/01/00/00.parquet    five minutes of live items
...
stats.csv                         one row per monthly file
stats_today.csv                   one row per live block
```

Shortly after midnight UTC the day's items move into the monthly file. The same commit removes their live blocks, so loading `data/` and `today/` together doesn't give you duplicates.

`stats.csv` is handy for checking a download. It has `year`, `month`, `lowest_id`, `highest_id`, `count`, `dur_fetch_s`, `dur_commit_s`, `size_bytes` and `committed_at` for every month.

## Columns

Every file has the same columns. They follow the [official Hacker News API](https://github.com/HackerNewsAPI/HN-API).

| Column | Type | Meaning |
|--------|------|---------|
| `id` | uint32 | Item ID. Newer items have higher IDs |
| `type` | int8 | `1` story, `2` comment, `3` poll, `4` poll option, `5` job |
| `by` | string | Who posted it |
| `time` | timestamp | When it was posted, in UTC |
| `title` | string | Title of a story, job or poll |
| `url` | string | Link of a story. Empty for text posts |
| `text` | string | Body of a comment or text post, as HTML |
| `score` | int32 | Points. Hacker News doesn't publish the points of comments |
| `descendants` | int32 | Number of comments on a story |
| `parent` | uint32 | For a comment, the story or comment it replies to |
| `kids` | list of uint32 | IDs of the direct replies |
| `poll` | uint32 | For a poll option, the poll it belongs to |
| `parts` | list of uint32 | For a poll, its options |
| `dead` | uint8 | `1` if the item was killed by flags, software or a moderator |
| `deleted` | uint8 | `1` if the item was deleted |
| `words` | list of string | The distinct words in `text`, lowercase and sorted |

This is the very first item:

```json
{
  "id": 1, "type": 1, "by": "pg", "time": "2006-10-09T18:21:51Z",
  "title": "Y Combinator", "url": "http://ycombinator.com", "text": "",
  "score": 57, "descendants": 15, "parent": 0, "kids": [15, 234509, 487171, 454426, 454424, 454410, 82729],
  "poll": 0, "parts": [], "dead": 0, "deleted": 0, "words": []
}
```

## Live items

60 items since 2027-01-01 00:00 UTC, by hour:

```
01-01 00:00  ████████████████████████████████████████  40
01-01 01:00  ████████████████████                      20
```

## Items per year

```
2006  █                                         62
2026  ████████████████████████████████████████  431,839
2027  █                                         60
```

## What people post

| Type | `type` | Items | Share |
|------|-------:|------:|------:|
| Comment | 2 | 44,000,000 | 87.9% |
| Story | 1 | 6,000,000 | 12.0% |
| Job | 5 | 18,000 | 0.036% |
| Poll option | 4 | 15,000 | 0.03% |
| Poll | 3 | 2,200 | 0.0044% |

1,200,000 people have posted at least once. 90.0% of the stories link to another site, the rest are text posts such as Ask HN.

Most stories go unnoticed. The median score is 1 and the average is 12.5.

| Stories with | Count | Share |
|---|---:|---:|
| 100 points or more | 220,000 | 3.7% |
| 1,000 points or more | 3,100 | 0.052% |

The highest score so far is 6,015. Stories with at least one comment get 15.1 on average, and the busiest one has 9,000.

### Most linked sites

| # | Site | Stories |
|--:|---|---:|
| 1 | github.com | 200,000 |
| 2 | example.com | 900 |

### People with the most stories

| # | Name | Stories |
|--:|---|---:|
| 1 | someone | 50,000 |

## More ways to load the data

Load one year, or only the live items:

```python
from datasets import load_dataset

year = load_dataset("me/hacker-news", data_files="data/2024/*.parquet", split="train")
live = load_dataset("me/hacker-news", name="today", split="train")
```

Download files with the Hugging Face CLI:

```bash
# One month
hf download me/hacker-news data/2024/2024-01.parquet --repo-type dataset --local-dir hn

# Everything
hf download me/hacker-news --repo-type dataset --local-dir hn
```

Some more queries to start from:

```sql
-- Stories and comments per month
SELECT strftime(time, '%Y-%m') AS month,
       count(*) FILTER (type = 1) AS stories,
       count(*) FILTER (type = 2) AS comments
FROM 'hf://datasets/me/hacker-news/data/2025/*.parquet'
GROUP BY month
ORDER BY month;

-- How often Rust makes it into a title, by year
SELECT year(time) AS year, count(*) AS stories
FROM 'hf://datasets/me/hacker-news/data/*/*.parquet'
WHERE type = 1 AND regexp_matches(title, '\bRust\b')
GROUP BY year
ORDER BY year;

-- The five most linked sites of every year
SELECT year(time) AS year,
       regexp_extract(url, '^https?://(?:www\.)?([^/]+)', 1) AS site,
       count(*) AS stories
FROM 'hf://datasets/me/hacker-news/data/*/*.parquet'
WHERE type = 1 AND url != ''
GROUP BY year, site
QUALIFY row_number() OVER (PARTITION BY year ORDER BY stories DESC) <= 5
ORDER BY year, stories DESC;
```

## Things to know

- **`type` is a number.** Write `type = 1`, not `type = 'story'`.
- **`by` is a keyword in SQL.** Put it in double quotes: `"by"`.
- **`text` is HTML.** Paragraphs are `<p>` tags and quotes are entities such as `&#x27;`.
- **Scores and comment counts are snapshots.** In monthly files they are from at least two days after an item was posted, except for the newest items. Discussions have mostly settled by then.
- **Live items are fresh.** Files in `today/` are written within minutes, before most votes, replies and flags come in. The monthly file gets newer values.
- **Nothing is filtered out.** Monthly files include dead and deleted items. A deleted item keeps its ID and little else.
- **The community has its own slant.** Hacker News is mostly read by people who work in software and startups, many of them in the United States. Topics and opinions reflect that, and so does what gets flagged.

## How it is made

[hn-live](https://github.com/tamnd/hn-live) publishes this dataset. It is open source and written in Go.

1. All items come from the [official Hacker News API](https://github.com/HackerNewsAPI/HN-API).
2. A live block is published about a minute after its five minutes are over. Once a day the new items are added to the monthly file. Items are fetched again each day until they are two days old, to pick up votes, replies and deletions.
3. Each update is a single commit with the data, the CSV files and this page, so they always match.

## Personal information

The dataset has user names and texts exactly as they are shown publicly on Hacker News. If something should be removed, please open a discussion on the [Community tab](https://huggingface.co/datasets/me/hacker-news/discussions). Discussions are public, so leave private details out.

## License and credits

The dataset is available under the [Open Data Commons Attribution License](https://opendatacommons.org/licenses/by/1-0/). Posts belong to the people who wrote them.

Thanks to Y Combinator for the open API, and to ClickHouse for the playground, which also provides the statistics on this page. This is an independent project that isn't affiliated with either of them.
