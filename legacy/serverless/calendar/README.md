# calendar

The **public HTTP Cloud Function that serves each city bot's prayer schedule
as an iCalendar (`.ics`) feed**, so users can subscribe in Google Calendar,
Apple Calendar, Outlook or any RFC 5545 client.

Module: `github.com/escalopa/prayer-bot/calendar`.

## How users get it

The dispatcher's `/calendar` command replies with:

- a **Google Calendar** button: `calendar.google.com/calendar/r?cid=webcal://…`
  (Google only fetches add-by-URL feeds given with the `webcal://` scheme);
- a **Copy link** button (Telegram `copy_text`) that copies the
  `https://…/prayer-times.ics?bot=<bot_id>&token=<token>` link, for Apple
  Calendar, Outlook and other "subscribe by URL" flows. The link is not shown in
  the message text.

The link is **stable per chat**: the first `/calendar` stores a random 128-bit
token in `chats.calendar_token`, and later calls return the same link.

The dispatcher learns the base URL from the `CALENDAR_URL` env var, which
Terraform sets from this function's URI. If it is empty, `/calendar` replies
with a localized "unavailable" message.

## Request

`GET` or `HEAD` on any path (the bot uses `/prayer-times.ics`):

| Param | Required | Meaning |
|-------|----------|---------|
| `bot` | yes | `bot_id` from `APP_CONFIG`. Unknown → `404`. |
| `token` | no | The chat's private calendar token (32 hex chars). Unknown → `404`. When present, language and fixed times come from the chat's **current** settings, and `lang`/prayer params are ignored. |
| `days` | no | Window length, `1`–`366`, default `30`. |
| `lang` | no | Token-less links only: event/calendar language (`en`, `ar`, `es`, `fr`, `ru`, `tr`, `tt`, `uz`). Unknown → English. |
| `fajr`, `dhuhr`, `asr`, `maghrib`, `isha` | no | Token-less links only: fixed local `HH:MM`. |

Token-less links are what `/calendar` handed out before per-chat tokens; they
keep working, with their settings frozen in the link.

Malformed parameters return `400`. The query contract (names, limits,
encoding) lives in [`domain/calendar.go`](../../domain/calendar.go) and is
shared with the dispatcher, so a link the bot hands out always parses here.

## Response

- One 15-minute event per prayer per day, Shuruq included, starting **today in
  the bot's timezone** and covering `days` local dates. Days past the end of the
  loaded CSV schedule are simply absent.
- Times are written in UTC (`…Z`), so no `VTIMEZONE` block is needed;
  `X-WR-TIMEZONE` names the city zone for display.
- UIDs are `<bot_id>-<YYYYMMDD>-<prayer>@prayer-bot`, stable across fetches so
  clients update events in place when a schedule is re-uploaded.
- `REFRESH-INTERVAL`/`X-PUBLISHED-TTL` hint 12h; clients choose the real
  cadence (Google typically refreshes every several hours to a day).
- `Cache-Control: private, max-age=600` for token feeds (they reflect one chat's
  settings) and `public, max-age=3600` for token-less feeds.

## Design notes

- **Access by private link.** Calendar clients cannot authenticate, so the
  token is a bearer credential: it only lets the holder read that chat's prayer
  calendar. The link contains no chat or user ID, and this code never logs the
  token. Note that Cloud Run's own request logs record request URLs, tokens
  included.
- **Dynamic settings.** For token links the feed reads the chat's `reminder`
  and `language_code` on every fetch (`GetChatByCalendarToken`), so `/settime`,
  `/resettime` and `/language` changes reach subscribed calendars on their next
  refresh. Overrides are applied with `PrayerDay.WithOverrides` on copies of the
  stored rows. When the client actually refetches is up to the client (Google
  typically every several hours).
- **Revocation by deletion.** If the chat row is deleted, its token stops
  resolving and the feed returns `404`.
- **Bounded.** `max_instance_count` (Terraform `calendar_max_instances`, default
  3) caps cost and Supabase pooler connections under abusive traffic.

## File map

| File | Responsibility |
|------|----------------|
| [`calendar.go`](calendar.go) | GCP entrypoint `CalendarHTTP`: method check, query parsing, status mapping, headers. |
| [`internal/handler/handler.go`](internal/handler/handler.go) | Resolves the bot's timezone and window, the chat's settings for token links, loads rows, applies overrides. |
| [`internal/handler/ics.go`](internal/handler/ics.go) | RFC 5545 rendering: escaping and 75-octet line folding. |
| [`internal/handler/languages/text.yaml`](internal/handler/languages/text.yaml) | Calendar name and prayer names per language. |
| [`internal/service/db.go`](internal/service/db.go) | `NewDB` wrapper over the shared `internal/db.Store`. |
