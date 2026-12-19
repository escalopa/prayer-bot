# Architecture and rollout

This document defines the global system boundary and major trust relationships.
For package ownership, state, detailed flows, and operations, use the
[engineering guide](README.md).

```mermaid
flowchart LR
    T[Telegram] -->|secret-protected webhook| W[Cloud Run webhook]
    A[Telegram Mini App] -->|signed init data| W
    W -->|profile and rules| P[(Existing PostgreSQL\nenvironment-specific global schema)]
    W -->|location changes only| G[Google Time Zone and Geocoding]
    C[Cloud Scheduler] -->|OIDC| D[Cloud Run dispatch]
    D -->|claim due schedules and outbox| P
    D --> Q[Cloud Tasks]
    Q -->|OIDC and deterministic task name| S[Private Cloud Run sender]
    S --> P
    S --> T
```

## Mini App

The webhook service embeds and serves a dependency-free HTML/CSS/JavaScript Mini App at `/app/`. Deployment sets that HTTPS URL as the bot's default chat menu button. The app calls same-origin `/api/miniapp/*` endpoints and uses the same storage, location resolver, prayer calculator, and reminder planner as the conversational interface, so settings remain consistent across both interfaces.

The backend never trusts a Telegram user ID sent in JSON. Every Mini App API request carries the exact `Telegram.WebApp.initData` string in a header. The server verifies Telegram's HMAC signature with the environment's bot token, rejects duplicate fields and sessions older than 24 hours, and derives the private chat ID from the signed user object. The app is private-chat scoped; group configuration remains in the bot, where administrator authorization is enforced.

The Qibla tool derives a great-circle bearing from the rounded coordinates already present in the profile and sends only the resulting bearing and distance to the browser. The Mini App first uses Telegram's absolute device-orientation API and falls back to the browser orientation API, requesting iOS permission from the user's compass action when required. A device without a usable absolute heading retains the numeric bearing and static compass.

After an authenticated bootstrap, the Mini App stores a rendering snapshot for
at most 48 hours. Storage is namespaced by the signed Telegram user and uses
Telegram Device Storage when the client supports it, with browser local storage
as a compatibility fallback. A same-origin service worker caches the versioned
HTML, CSS, JavaScript, and Telegram SDK application shell so a previously opened
Mini App can start during a network interruption. The snapshot omits the numeric
Telegram ID and never contains raw coordinates, the bot token, signed init data,
or the private calendar feed URL. A cached launch is read-only until the
same-origin API responds: schedules, Qibla, and prayer-card sharing remain
available, while location, settings, reminders, and calendar mutations are
disabled. A fresh bootstrap replaces the snapshot.

Supported Telegram clients may add a Mini App shortcut to their home screen.
This is a client-side entry point to the same signed Mini App and creates no new
service or authentication path. Prayer cards are likewise generated entirely
in the browser as localized PNG files from the selected today/tomorrow
schedule. The native device share sheet is used when file sharing is supported;
otherwise an authenticated, size- and dimension-validated request sends the PNG
to the user's private bot chat for reliable saving or forwarding. The service
streams that fallback image directly to Telegram and does not retain it.

Calendar connection first creates or reuses a random private subscription URL
from an authenticated Mini App request. Google Calendar fetches that URL without
Telegram authentication, so possession of the URL is the access credential. The
feed calculates a localized rolling 30-day window on every fetch, emits event
instants in UTC for compatibility, and uses stable opaque UIDs so settings
changes update events instead of duplicating them. The URL and event UIDs expose
neither the Telegram user ID nor bot token. Users can revoke the URL from the
Mini App. Google controls its subscription refresh schedule, so midnight
rollover is eventually consistent rather than immediate.

The Mini App bootstrap also calculates the next three entries from the curated
Islamic occasion catalog. These entries use the profile's Hijri correction,
localize titles and recommendations, and expose HTTPS Quran/Hadith references
from the catalog. Commonly observed dates are explicitly labelled and carry a
moon-sighting and scholarly-practice disclaimer.

## Data ownership

The legacy `public.chats` and `public.prayers` tables remain untouched. Global testing data is owned by `global_bot_testing`, production data is owned by `global_bot_production`, foreign keys cascade from each schema's `chats` table, and `/delete_me` deletes the chat root.

Raw coordinates exist only in the webhook request while resolving the timezone and approximate place. Persistence rounds them to three decimals. The reverse-geocoded city is displayed in the immediate reply but is not stored; only Google's Place ID is retained. A future user-entered label can be stored because it is user-provided content.

Feedback is not stored in PostgreSQL. When a user explicitly replies to the localized feedback prompt, Telegram copies that message or screenshot into the private owner chat together with the sender's name, username, Telegram ID, and selected bot language. The prompt discloses that identity sharing before submission.

## Calculation profile

Every persisted profile records coordinates, IANA timezone, calculation method, madhab, high-latitude rule, per-prayer adjustments, a regional Hijri-date correction, and a monotonically increasing version. Reminder tasks carry that version. A task becomes stale instead of sending if the location or calculation settings changed after it was queued.

The current calculation engine is `github.com/hablullah/go-prayer`, hidden behind `prayertime.Calculator`. That boundary lets us replace or compare engines without changing handlers, storage, or reminders.

Daily schedule headers use the calculated Umm al-Qura calendar from `github.com/hablullah/go-hijri`. The independently stored -2 to +2 day correction accounts for local moon-sighting differences. It is applied to displayed Hijri dates and occasion matching, but does not affect prayer-time calculations. Conversion always uses the profile's local calendar day, never the UTC day: `hijri.FromGregorian` takes the year, month and day in the input's own location, whatever its time of day.

## Zakat niSab pricing

The Mini App includes a Zakat calculator whose niSab threshold is fixed in
Islamic law as grams of gold or silver, but whose monetary value depends on live
metal prices. A single shared `metal_prices` row caches the daily gold/silver
spot price and a USD currency rate table. The dispatch service's existing daily
maintenance job refreshes it from two free, key-less HTTP APIs (a metals price
feed and a broader USD FX feed), so no new secret, service, or Scheduler job is
introduced. This and the location-change path are the only server-side external
calls; everything else remains calculated locally. The cache is public market
data with no user identifiers, and the calculation runs in the browser from the
bootstrap snapshot.

## Delivery behavior

The dispatcher selects only due rows from the partial due-time index using `FOR UPDATE SKIP LOCKED`. It writes a durable outbox record in the same transaction and uses a deterministic Cloud Task name. The sender leases a delivery key before calling Telegram and records the next occurrence after a successful send. Prayer reminders, configurable pre-prayer notices, and opt-in weekly fasting/Al-Kahf reminders share this delivery path; all recurrence calculations use the profile's IANA timezone.

The sender also maintains one active Telegram message slot per cleanup category. Before-prayer and at-prayer notifications share the `prayer` slot, so Asr's arrival replaces its pre-reminder, or the prior Dhuhr notification when no pre-reminder is enabled. Tomorrow, weekly fasting, Al-Kahf, and Islamic occasions have independent slots. All three occasion reminder groups share `islamic_occasion`, so a new occasion replaces the prior occasion notice. Replaced messages are deleted immediately on a best-effort basis and through a durable Cloud Task fallback.

Telegram only permits message deletion for messages sent less than 48 hours ago. Every notification therefore receives a scheduled 36-hour cleanup task. This is especially important for weekly categories, whose next occurrence is too late to delete the previous Telegram message.

Outbox rows are removed after Cloud Tasks accepts them. A daily authenticated maintenance request deletes processed update keys after 7 days and terminal delivery records after 30 days, in bounded batches.

This prevents ordinary duplicate deliveries. A process crash after Telegram accepts a message but before PostgreSQL records it can still cause a retry because Telegram's Bot API has no idempotency parameter; delivery is therefore at-least-once in that narrow failure window.

The exact delivery state machine, cleanup categories, and required compensation
for post-send failures are documented in
[Reminder delivery](reminder-delivery.md).

## Rollout gates

1. Add the three new secrets to the GitHub `testing` environment.
2. Run the manual global deploy workflow for `testing`.
3. Compare a sample matrix covering Cairo, Makkah, Istanbul, Karachi, New York, London, Stockholm, and a southern-hemisphere city against trusted local authority timetables.
4. Verify private-chat location sharing, group-admin authorization, Hijri correction boundaries, all reminder toggles, pre-prayer lead times, category cleanup, secret-header rejection, reminder retries, and `/delete_me`.
5. Review Google API quotas/budget alerts and privacy wording.
6. Add the independent production values to the GitHub `production` environment and deploy it using the production bot token.
