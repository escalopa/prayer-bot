# `_scripts`

Operational and one-off helper scripts. Not part of the deployed functions — the
leading underscore keeps the directory out of Go's default package globs.

## Contents

| Path | What it does |
|------|--------------|
| [`hook.sh`](hook.sh) | Registers each bot's Telegram webhook (URL + secret token). Run in the CI **Hook** stage after deploy. |
| [`setup-gcp-deploy.sh`](setup-gcp-deploy.sh) | Bootstraps the GCP project for deployment (APIs, service accounts, state bucket). |
| [`set-gcp-github-secrets.sh`](set-gcp-github-secrets.sh) | Pushes the required secrets/vars into the GitHub repository for the Actions pipeline. |
| [`update_serverless_packages.sh`](update_serverless_packages.sh) | Bulk-updates Go dependencies across the root module and all three serverless modules. |
| [`city/`](city) | A small standalone Go module that scrapes a city's yearly prayer schedule from 5namaz.com into the loader's CSV format (see [Yearly schedule update](#yearly-schedule-update)). |

## Notes

- `city/` has its **own `go.mod`** and is intentionally separate from the
  application modules.
- The CSV `city/` produces matches the format the [loader](../serverless/loader/README.md)
  parses: `date, fajr, shuruq, dhuhr, asr, maghrib, isha`.

## Yearly schedule update

Each bot reads its schedule from `public.prayers`, loaded from
`gs://prayer-bot-data-<env>/data/<bot_id>.csv`. Before a year ends, add the next
year for every city:

```sh
cd legacy/_scripts/city
go run . -city innopolis -year 2027 -out innopolis-2027.csv
go run . -city kazan -year 2027 -dhuhr 12:00 -out kazan-2027.csv   # Kazan uses a fixed 12:00 Dhuhr
go run . -region "" -city moskva -year 2027 -asr shafii -out moskva-2027.csv   # Moscow: no region segment, Shafi'i Asr
```

The scraper fails loudly if a month is missing, a day is skipped or a cell is
not a clock time, and it rejects any day whose prayers are out of order.
`-asr` picks the Hanafi (default) or Shafi'i column. Around the site's switch
to its summer high-latitude rule a few times cross midnight; the scraper clamps
them and prints a `WARN` line for each:

- Fajr listed late on the previous evening (e.g. `23:57`) becomes `00:00`.
- Isha listed after midnight (e.g. `00:17`) becomes `23:59`.

The site only serves the current and future years (past years redirect), which
the scraper detects and rejects.

Then:

1. Append the new rows to the current object, so each bucket file stays a full
   record (the loader only upserts; it never deletes days missing from a file).
2. Upload to **dev** first (`data/<dev bot_id>.csv`). Check that
   `prayer-bot-loader-dev` request logs show `200` and no `ERROR` lines.
3. Upload the same files to **prod** under the prod bot ids, and check
   `prayer-bot-loader-prod` the same way.

The data bucket has no object versioning: keep a local copy of the previous
objects before overwriting them. Re-uploading a corrected file overwrites the
affected days in place.
