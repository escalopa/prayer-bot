package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/escalopa/prayer-bot/domain"
)

const testBotID int64 = 42

type fakeDB struct {
	days     []*domain.PrayerDay
	err      error
	from, to time.Time

	chats   map[string]*domain.Chat // by calendar token
	chatErr error
}

func (f *fakeDB) GetPrayerDays(_ context.Context, _ int64, from, to time.Time) ([]*domain.PrayerDay, error) {
	f.from, f.to = from, to
	return f.days, f.err
}

func (f *fakeDB) GetChatByCalendarToken(_ context.Context, _ int64, token string) (*domain.Chat, error) {
	if f.chatErr != nil {
		return nil, f.chatErr
	}
	chat, ok := f.chats[token]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return chat, nil
}

func newTestHandler(t *testing.T, db DB, now time.Time) *Handler {
	t.Helper()
	var cfg domain.BotConfig
	if err := json.Unmarshal([]byte(`{"bot_id":42,"location":"Europe/Moscow"}`), &cfg); err != nil {
		t.Fatalf("unmarshal config: %v", err)
	}
	h, err := New(map[int64]*domain.BotConfig{testBotID: &cfg}, db)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	h.now = func() time.Time { return now }
	return h
}

// moscowDay builds a schedule row the way the loader stores it: the local date
// as a UTC midnight, prayer instants as absolute times.
func moscowDay(t *testing.T, year int, month time.Month, day int) *domain.PrayerDay {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Moscow")
	if err != nil {
		t.Fatalf("load location: %v", err)
	}
	at := func(hour, minute int) time.Time { return time.Date(year, month, day, hour, minute, 0, 0, loc) }
	return domain.NewPrayerDay(
		domain.DateUTC(day, month, year),
		at(6, 10), at(8, 30), at(12, 40), at(14, 5), at(16, 20), at(18, 15),
	)
}

func TestHandleRendersScheduleWindow(t *testing.T) {
	db := &fakeDB{days: []*domain.PrayerDay{moscowDay(t, 2026, 12, 14), moscowDay(t, 2026, 12, 15)}}
	// 22:30 UTC on Dec 13 is already Dec 14 in Moscow (UTC+3).
	h := newTestHandler(t, db, time.Date(2026, 12, 13, 22, 30, 0, 0, time.UTC))

	body, err := h.Handle(context.Background(), &domain.CalendarQuery{BotID: testBotID, Days: 2})
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}

	if want := domain.DateUTC(14, 12, 2026); !db.from.Equal(want) {
		t.Fatalf("from = %s, want %s", db.from, want)
	}
	if want := domain.DateUTC(15, 12, 2026); !db.to.Equal(want) {
		t.Fatalf("to = %s, want %s", db.to, want)
	}

	ics := string(body)
	for _, want := range []string{
		"BEGIN:VCALENDAR\r\n",
		"X-WR-CALNAME:Prayer times\r\n",
		"X-WR-TIMEZONE:Europe/Moscow\r\n",
		"UID:42-20261214-fajr@prayer-bot\r\n",
		"DTSTART:20261214T031000Z\r\n", // 06:10 Moscow
		"DTEND:20261214T032500Z\r\n",
		"SUMMARY:Fajr\r\n",
		"UID:42-20261215-isha@prayer-bot\r\n",
		"END:VCALENDAR\r\n",
	} {
		if !strings.Contains(ics, want) {
			t.Errorf("calendar missing %q", want)
		}
	}
	if got := strings.Count(ics, "BEGIN:VEVENT"); got != 12 {
		t.Fatalf("events = %d, want 12 (6 per day incl. Shuruq)", got)
	}
}

func TestHandleAppliesOverridesAndLanguage(t *testing.T) {
	stored := moscowDay(t, 2026, 12, 14)
	db := &fakeDB{days: []*domain.PrayerDay{stored}}
	h := newTestHandler(t, db, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))

	body, err := h.Handle(context.Background(), &domain.CalendarQuery{
		BotID:        testBotID,
		LanguageCode: "ru",
		Days:         1,
		Overrides:    &domain.PrayerOverrideConfig{Dhuhr: "13:00"},
	})
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}

	ics := string(body)
	if !strings.Contains(ics, "DTSTART:20261214T100000Z\r\nDTEND:20261214T101500Z\r\nSUMMARY:Зухр\r\n") {
		t.Fatalf("dhuhr override (13:00 Moscow = 10:00Z) not applied:\n%s", ics)
	}
	if !strings.Contains(ics, "X-WR-CALNAME:Время намаза\r\n") {
		t.Fatalf("calendar name not localized:\n%s", ics)
	}
	// Shared schedule rows must not be mutated by a chat's overrides.
	if db.days[0] != stored || stored.Dhuhr.UTC().Hour() != 9 {
		t.Fatalf("override mutated the stored schedule: %s", stored.Dhuhr)
	}
}

func TestHandleUnknownLanguageFallsBackToEnglish(t *testing.T) {
	db := &fakeDB{days: []*domain.PrayerDay{moscowDay(t, 2026, 12, 14)}}
	h := newTestHandler(t, db, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))

	body, err := h.Handle(context.Background(), &domain.CalendarQuery{BotID: testBotID, LanguageCode: "xx", Days: 1})
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if !strings.Contains(string(body), "SUMMARY:Maghrib\r\n") {
		t.Fatalf("expected English fallback:\n%s", body)
	}
}

func TestHandleErrors(t *testing.T) {
	h := newTestHandler(t, &fakeDB{err: errors.New("boom")}, time.Now())

	if _, err := h.Handle(context.Background(), &domain.CalendarQuery{BotID: 999, Days: 1}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown bot err = %v, want ErrNotFound", err)
	}
	if _, err := h.Handle(context.Background(), &domain.CalendarQuery{BotID: testBotID, Days: 1}); !errors.Is(err, domain.ErrInternal) {
		t.Fatalf("db failure err = %v, want ErrInternal", err)
	}
}

func TestHandleEmptyScheduleIsValidCalendar(t *testing.T) {
	h := newTestHandler(t, &fakeDB{}, time.Now())

	body, err := h.Handle(context.Background(), &domain.CalendarQuery{BotID: testBotID, Days: 30})
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if strings.Contains(string(body), "BEGIN:VEVENT") || !strings.HasSuffix(string(body), "END:VCALENDAR\r\n") {
		t.Fatalf("unexpected empty calendar:\n%s", body)
	}
}

func TestWriteLineFoldsAtOctetLimitWithoutSplittingRunes(t *testing.T) {
	var out bytes.Buffer
	writeLine(&out, "SUMMARY:"+strings.Repeat("Мәгъриб ", 20))

	lines := strings.Split(strings.TrimSuffix(out.String(), "\r\n"), "\r\n")
	if len(lines) < 2 {
		t.Fatalf("expected folded output, got %q", out.String())
	}
	for i, line := range lines {
		if len(line) > 75 {
			t.Errorf("line %d is %d octets", i, len(line))
		}
		if i > 0 && !strings.HasPrefix(line, " ") {
			t.Errorf("continuation line %d must start with a space", i)
		}
		if !utf8.ValidString(line) {
			t.Errorf("line %d splits a UTF-8 sequence", i)
		}
	}
}

func TestEscapeText(t *testing.T) {
	if got := escapeText("a,b;c\\d\ne"); got != `a\,b\;c\\d\ne` {
		t.Fatalf("escapeText = %q", got)
	}
}

const testToken = "0123456789abcdef0123456789abcdef"

// A token link must follow the chat's *current* settings: changing /settime or
// /language after subscribing changes the next fetch, with no new link.
func TestHandleTokenUsesCurrentChatSettings(t *testing.T) {
	chat := &domain.Chat{BotID: testBotID, ChatID: 1001, LanguageCode: "ru", Reminder: &domain.Reminder{}}
	db := &fakeDB{
		days:  []*domain.PrayerDay{moscowDay(t, 2026, 12, 14)},
		chats: map[string]*domain.Chat{testToken: chat},
	}
	h := newTestHandler(t, db, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	q := &domain.CalendarQuery{
		BotID: testBotID, Token: testToken, Days: 1,
		// Values a stale/forged link might carry must be ignored for token links.
		LanguageCode: "en", Overrides: &domain.PrayerOverrideConfig{Dhuhr: "15:00"},
	}

	body, err := h.Handle(context.Background(), q)
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if !strings.Contains(string(body), "DTSTART:20261214T094000Z\r\nDTEND:20261214T095500Z\r\nSUMMARY:Зухр\r\n") {
		t.Fatalf("expected calculated dhuhr (12:40 Moscow) in Russian:\n%s", body)
	}

	// The chat fixes Dhuhr at 13:00 and switches to English after subscribing.
	chat.Reminder.Overrides = &domain.PrayerOverrideConfig{Dhuhr: "13:00"}
	chat.LanguageCode = "en"

	body, err = h.Handle(context.Background(), q)
	if err != nil {
		t.Fatalf("Handle after /settime: %v", err)
	}
	if !strings.Contains(string(body), "DTSTART:20261214T100000Z\r\nDTEND:20261214T101500Z\r\nSUMMARY:Dhuhr\r\n") {
		t.Fatalf("expected new fixed dhuhr (13:00 Moscow) in English:\n%s", body)
	}
}

func TestHandleTokenErrors(t *testing.T) {
	db := &fakeDB{days: []*domain.PrayerDay{moscowDay(t, 2026, 12, 14)}}
	h := newTestHandler(t, db, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))

	if _, err := h.Handle(context.Background(), &domain.CalendarQuery{BotID: testBotID, Token: testToken, Days: 1}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown token err = %v, want ErrNotFound", err)
	}

	db.chatErr = errors.New("boom")
	if _, err := h.Handle(context.Background(), &domain.CalendarQuery{BotID: testBotID, Token: testToken, Days: 1}); !errors.Is(err, domain.ErrInternal) {
		t.Fatalf("lookup failure err = %v, want ErrInternal", err)
	}
}

func TestHandleTokenChatWithoutReminder(t *testing.T) {
	db := &fakeDB{
		days:  []*domain.PrayerDay{moscowDay(t, 2026, 12, 14)},
		chats: map[string]*domain.Chat{testToken: {BotID: testBotID, LanguageCode: "en"}},
	}
	h := newTestHandler(t, db, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))

	body, err := h.Handle(context.Background(), &domain.CalendarQuery{BotID: testBotID, Token: testToken, Days: 1})
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if strings.Count(string(body), "BEGIN:VEVENT") != 6 {
		t.Fatalf("expected 6 events:\n%s", body)
	}
}
