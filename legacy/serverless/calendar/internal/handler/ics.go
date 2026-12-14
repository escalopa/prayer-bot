package handler

import (
	"bytes"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/escalopa/prayer-bot/domain"
)

const (
	eventDuration = 15 * time.Minute
	icsTimeFormat = "20060102T150405Z"
	icsDateFormat = "20060102"
	// refreshInterval is a hint only: Google, Apple and Outlook decide when a
	// subscribed calendar is actually refetched.
	refreshInterval = "PT12H"
)

type calendarEvent struct {
	prayerID domain.PrayerID
	at       time.Time
}

// calendarFeed is the input for writeCalendar. Times in days must already
// have the chat's fixed overrides applied.
type calendarFeed struct {
	botID     int64
	timezone  string
	text      *Text
	days      []*domain.PrayerDay
	createdAt time.Time
}

// writeCalendar renders an RFC 5545 VCALENDAR with one timed event per prayer
// (Shuruq included, as in the bot's daily schedule). Event times are written
// in UTC, so no VTIMEZONE block is needed. UIDs are stable per bot, date and
// prayer, letting clients update an event in place when a schedule changes.
func writeCalendar(feed calendarFeed) []byte {
	var out bytes.Buffer
	writeLine(&out, "BEGIN:VCALENDAR")
	writeLine(&out, "VERSION:2.0")
	writeLine(&out, "PRODID:-//Prayer Bot//Prayer Calendar//EN")
	writeLine(&out, "CALSCALE:GREGORIAN")
	writeLine(&out, "METHOD:PUBLISH")
	writeLine(&out, "X-WR-CALNAME:"+escapeText(feed.text.Name))
	writeLine(&out, "X-WR-TIMEZONE:"+escapeText(feed.timezone))
	writeLine(&out, "X-PUBLISHED-TTL:"+refreshInterval)
	writeLine(&out, "REFRESH-INTERVAL;VALUE=DURATION:"+refreshInterval)

	stamp := feed.createdAt.UTC().Format(icsTimeFormat)
	for _, day := range feed.days {
		for _, event := range dayEvents(day) {
			if event.at.IsZero() {
				continue
			}
			uid := fmt.Sprintf("%d-%s-%s@prayer-bot", feed.botID, day.Date.Format(icsDateFormat), event.prayerID)
			writeLine(&out, "BEGIN:VEVENT")
			writeLine(&out, "UID:"+uid)
			writeLine(&out, "DTSTAMP:"+stamp)
			writeLine(&out, "DTSTART:"+event.at.UTC().Format(icsTimeFormat))
			writeLine(&out, "DTEND:"+event.at.Add(eventDuration).UTC().Format(icsTimeFormat))
			writeLine(&out, "SUMMARY:"+escapeText(feed.text.Prayer[int(event.prayerID)]))
			writeLine(&out, "CATEGORIES:"+escapeText(feed.text.Name))
			writeLine(&out, "END:VEVENT")
		}
	}

	writeLine(&out, "END:VCALENDAR")
	return out.Bytes()
}

func dayEvents(day *domain.PrayerDay) []calendarEvent {
	return []calendarEvent{
		{domain.PrayerIDFajr, day.Fajr},
		{domain.PrayerIDShuruq, day.Shuruq},
		{domain.PrayerIDDhuhr, day.Dhuhr},
		{domain.PrayerIDAsr, day.Asr},
		{domain.PrayerIDMaghrib, day.Maghrib},
		{domain.PrayerIDIsha, day.Isha},
	}
}

func escapeText(value string) string {
	return strings.NewReplacer(
		`\`, `\\`,
		"\r\n", `\n`,
		"\r", `\n`,
		"\n", `\n`,
		";", `\;`,
		",", `\,`,
	).Replace(value)
}

// writeLine folds content lines at 75 octets (RFC 5545 §3.1) without splitting
// a UTF-8 sequence. Continuation lines start with one space, so they carry at
// most 74 octets of content.
func writeLine(target *bytes.Buffer, line string) {
	remaining := line
	limit := 75
	for len(remaining) > limit {
		cut := limit
		for cut > 0 && !utf8.RuneStart(remaining[cut]) {
			cut--
		}
		target.WriteString(remaining[:cut])
		target.WriteString("\r\n ")
		remaining = remaining[cut:]
		limit = 74
	}
	target.WriteString(remaining)
	target.WriteString("\r\n")
}
