package handler

import (
	"net/url"
	"strings"
	"testing"
)

func TestGoogleCalendarSubscribeURLUsesWebcal(t *testing.T) {
	feed := "https://calendar.example.run.app/prayer-times.ics?bot=1&lang=en"

	link := googleCalendarSubscribeURL(feed)

	parsed, err := url.Parse(link)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.Scheme != "https" || parsed.Host != "calendar.google.com" {
		t.Fatalf("unexpected link %q", link)
	}
	if cid := parsed.Query().Get("cid"); cid != "webcal://calendar.example.run.app/prayer-times.ics?bot=1&lang=en" {
		t.Fatalf("cid = %q", cid)
	}
}

// Every language must define the calendar copy, keep exactly one %s for the
// feed URL, and stay valid Telegram MarkdownV2 (reserved characters escaped
// outside the code span), or Telegram rejects the whole message.
func TestCalendarTextIsCompleteInEveryLanguage(t *testing.T) {
	lp, err := newLanguageProvider()
	if err != nil {
		t.Fatalf("newLanguageProvider: %v", err)
	}

	for _, language := range lp.GetLanguages() {
		text := lp.GetText(language.Code)
		if text.Calendar.Google == "" || text.Calendar.Unavailable == "" {
			t.Errorf("%s: calendar button or unavailable text is empty", language.Code)
		}
		if got := strings.Count(text.Calendar.Start, "%s"); got != 1 || !strings.Contains(text.Calendar.Start, "`%s`") {
			t.Errorf("%s: calendar start must contain exactly one `%%s` code span, found %d", language.Code, got)
		}
		if !strings.Contains(text.Help, "/calendar") {
			t.Errorf("%s: help does not mention /calendar", language.Code)
		}
		for name, message := range map[string]string{
			"help":                 text.Help,
			"calendar.start":       text.Calendar.Start,
			"calendar.unavailable": text.Calendar.Unavailable,
		} {
			if bad := unescapedMarkdownV2(message); bad != "" {
				t.Errorf("%s: %s has unescaped MarkdownV2 character %q", language.Code, name, bad)
			}
		}
	}
}

// unescapedMarkdownV2 returns the first reserved character that is not
// backslash-escaped, ignoring `code` spans and *bold* markers.
func unescapedMarkdownV2(message string) string {
	const reserved = "_[]()~>#+-=|{}.!"
	inCode, escaped := false, false
	for _, r := range message {
		switch {
		case escaped:
			escaped = false
		case r == '\\':
			escaped = true
		case r == '`':
			inCode = !inCode
		case inCode || r == '*':
		case strings.ContainsRune(reserved, r):
			return string(r)
		}
	}
	return ""
}
