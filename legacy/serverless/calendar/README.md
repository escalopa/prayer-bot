# calendar

The **public HTTP Cloud Function that serves each city bot's prayer schedule
as an iCalendar (`.ics`) feed**, so users can subscribe in Google Calendar,
Apple Calendar, Outlook or any RFC 5545 client.

Module: `github.com/escalopa/prayer-bot/calendar`.

## How users get it

The dispatcher's `/calendar` command replies with:

- a **Google Calendar** button: `calendar.google.com/calendar/r?cid=webcal://…`
  (Google only fetches add-by-URL feeds given with the `webcal://` scheme);
- the raw `https://…/prayer-times.ics?…` link for Apple Calendar, Outlook and
  other "subscribe by URL" flows.

The dispatcher learns the base URL from the `CALENDAR_URL` env var, which
Terraform sets from this function's URI. If it is empty, `/calendar` replies
with a localized "unavailable" message.

## Request

`GET` or `HEAD` on any path (the bot uses `/prayer-times.ics`):

| Param | Required | Meaning |
|-------|----------|---------|
| `bot` | yes | `bot_id` from `APP_CONFIG`. Unknown → `404`. |
| `lang` | no | Event/calendar language (`en`, `ar`, `es`, `fr`, `ru`, `tr`, `tt`, `uz`). Unknown → English. |
| `days` | no | Window length, `1`–`366`, default `30`. |
| `fajr`, `dhuhr`, `asr`, `maghrib`, `isha` | no | Fixed local `HH:MM` from the chat's `/settime`. |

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
- `Cache-Control: public, max-age=3600`.

## Design notes

- **Stateless and anonymous.** Calendar clients cannot authenticate, and the
  schedule is the same public data `/today` prints. The request carries no chat
  or user ID; the endpoint reads only `public.prayers` and never `chats`.
- **Overrides travel in the link.** A chat's `/settime` values are encoded as
  query params and applied with `PrayerDay.WithOverrides` on copies of the
  stored rows. After changing `/settime`, users send `/calendar` again and
  re-subscribe with the new link.
- **Bounded.** `max_instance_count` (Terraform `calendar_max_instances`, default
  3) caps cost and Supabase pooler connections under abusive traffic.

## File map

| File | Responsibility |
|------|----------------|
| [`calendar.go`](calendar.go) | GCP entrypoint `CalendarHTTP`: method check, query parsing, status mapping, headers. |
| [`internal/handler/handler.go`](internal/handler/handler.go) | Resolves the bot's timezone and window, loads rows, applies overrides. |
| [`internal/handler/ics.go`](internal/handler/ics.go) | RFC 5545 rendering: escaping and 75-octet line folding. |
| [`internal/handler/languages/text.yaml`](internal/handler/languages/text.yaml) | Calendar name and prayer names per language. |
| [`internal/service/db.go`](internal/service/db.go) | `NewDB` wrapper over the shared `internal/db.Store`. |
