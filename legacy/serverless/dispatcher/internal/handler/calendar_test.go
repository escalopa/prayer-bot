package handler

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/escalopa/prayer-bot/domain"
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
		if text.Calendar.Google == "" || text.Calendar.Copy == "" || text.Calendar.Unavailable == "" {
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

// tokenDB embeds the DB interface so only the method under test needs a body.
type tokenDB struct {
	DB
	tokens map[int64]string
	err    error
}

func (d *tokenDB) GetOrCreateCalendarToken(_ context.Context, _ int64, chatID int64, candidate string) (string, error) {
	if d.err != nil {
		return "", d.err
	}
	if token, ok := d.tokens[chatID]; ok {
		return token, nil
	}
	d.tokens[chatID] = candidate
	return candidate, nil
}

func TestCalendarFeedURLIsStablePerChat(t *testing.T) {
	db := &tokenDB{tokens: map[int64]string{}}
	h := &Handler{db: db, calendarURL: "https://calendar.example.run.app"}
	chat := &domain.Chat{
		BotID: 7, ChatID: 100, LanguageCode: "ru",
		Reminder: &domain.Reminder{Overrides: &domain.PrayerOverrideConfig{Dhuhr: "13:00"}},
	}

	first, err := h.calendarFeedURL(context.Background(), chat)
	if err != nil {
		t.Fatalf("calendarFeedURL: %v", err)
	}
	// /settime after subscribing must not change the link: the feed reads it.
	chat.Reminder.Overrides.Dhuhr = "13:30"
	second, err := h.calendarFeedURL(context.Background(), chat)
	if err != nil {
		t.Fatalf("calendarFeedURL again: %v", err)
	}
	if first != second {
		t.Fatalf("link changed between calls: %q vs %q", first, second)
	}

	parsed, _ := url.Parse(first)
	q, err := domain.ParseCalendarQuery(parsed.Query())
	if err != nil {
		t.Fatalf("link does not parse: %v", err)
	}
	if q.BotID != 7 || q.Token != db.tokens[100] || q.Overrides != nil || q.LanguageCode != "" {
		t.Fatalf("unexpected link query %+v", q)
	}
	if strings.Contains(first, "100") || strings.Contains(first, "dhuhr") {
		t.Fatalf("link leaks chat id or settings: %q", first)
	}

	other, _ := h.calendarFeedURL(context.Background(), &domain.Chat{BotID: 7, ChatID: 200})
	if other == first {
		t.Fatalf("two chats share a link")
	}
}

func TestCalendarFeedURLErrors(t *testing.T) {
	chat := &domain.Chat{BotID: 7, ChatID: 100}

	h := &Handler{db: &tokenDB{tokens: map[int64]string{}}}
	if _, err := h.calendarFeedURL(context.Background(), chat); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("missing CALENDAR_URL err = %v, want ErrInvalidArgument", err)
	}

	h = &Handler{db: &tokenDB{err: domain.ErrInternal}, calendarURL: "https://calendar.example.run.app"}
	if _, err := h.calendarFeedURL(context.Background(), chat); !errors.Is(err, domain.ErrInternal) {
		t.Fatalf("store failure err = %v, want ErrInternal", err)
	}
}

func TestCalendarKeyboardHasGoogleAndCopyButtons(t *testing.T) {
	lp, err := newLanguageProvider()
	if err != nil {
		t.Fatalf("newLanguageProvider: %v", err)
	}
	feed := "https://calendar.example.run.app/prayer-times.ics?bot=1&token=0123456789abcdef0123456789abcdef"

	kb := calendarKeyboard(lp.GetText("en"), feed)

	if len(kb.InlineKeyboard) != 2 || len(kb.InlineKeyboard[0]) != 1 || len(kb.InlineKeyboard[1]) != 1 {
		t.Fatalf("unexpected layout: %+v", kb.InlineKeyboard)
	}
	google, copyButton := kb.InlineKeyboard[0][0], kb.InlineKeyboard[1][0]
	if !strings.HasPrefix(google.URL, "https://calendar.google.com/") {
		t.Fatalf("google button url = %q", google.URL)
	}
	if copyButton.CopyText == nil || copyButton.CopyText.Text != feed {
		t.Fatalf("copy button = %+v, want it to copy the feed link", copyButton)
	}
	// Telegram limits copy_text to 256 characters.
	if len(feed) > 256 {
		t.Fatalf("feed link too long for copy_text: %d", len(feed))
	}
}
