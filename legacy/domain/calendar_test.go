package domain

import (
	"errors"
	"net/url"
	"testing"
)

func TestCalendarFeedURLRoundTrip(t *testing.T) {
	q := CalendarQuery{
		BotID:        12345,
		LanguageCode: "ru",
		Overrides:    &PrayerOverrideConfig{Dhuhr: "13:00", Isha: "21:30"},
	}

	link, err := CalendarFeedURL("https://calendar.example.run.app/", q)
	if err != nil {
		t.Fatalf("CalendarFeedURL: %v", err)
	}
	const want = "https://calendar.example.run.app/prayer-times.ics?bot=12345&dhuhr=13%3A00&isha=21%3A30&lang=ru"
	if link != want {
		t.Fatalf("link = %q, want %q", link, want)
	}

	parsed, err := url.Parse(link)
	if err != nil {
		t.Fatalf("parse link: %v", err)
	}
	got, err := ParseCalendarQuery(parsed.Query())
	if err != nil {
		t.Fatalf("ParseCalendarQuery: %v", err)
	}
	if got.BotID != q.BotID || got.LanguageCode != "ru" || got.Days != CalendarDefaultDays {
		t.Fatalf("unexpected query: %+v", got)
	}
	if got.Overrides.Get(PrayerIDDhuhr) != "13:00" || got.Overrides.Get(PrayerIDIsha) != "21:30" || got.Overrides.Get(PrayerIDFajr) != "" {
		t.Fatalf("unexpected overrides: %+v", got.Overrides)
	}
}

func TestCalendarFeedURLRejectsRelativeBase(t *testing.T) {
	for _, base := range []string{"", "calendar.example.com", "ftp://calendar.example.com"} {
		if _, err := CalendarFeedURL(base, CalendarQuery{BotID: 1}); !errors.Is(err, ErrInvalidArgument) {
			t.Fatalf("base %q: err = %v, want ErrInvalidArgument", base, err)
		}
	}
}

func TestParseCalendarQueryDefaultsAndLimits(t *testing.T) {
	got, err := ParseCalendarQuery(url.Values{"bot": {"7"}})
	if err != nil {
		t.Fatalf("ParseCalendarQuery: %v", err)
	}
	if got.Days != CalendarDefaultDays || got.LanguageCode != "" || got.Overrides != nil {
		t.Fatalf("unexpected defaults: %+v", got)
	}

	got, err = ParseCalendarQuery(url.Values{"bot": {"7"}, "days": {"366"}, "lang": {"EN"}})
	if err != nil {
		t.Fatalf("ParseCalendarQuery max days: %v", err)
	}
	if got.Days != 366 || got.LanguageCode != "en" {
		t.Fatalf("unexpected query: %+v", got)
	}
}

func TestParseCalendarQueryRejectsInvalidInput(t *testing.T) {
	cases := map[string]url.Values{
		"missing bot":      {},
		"negative bot":     {"bot": {"-1"}},
		"text bot":         {"bot": {"abc"}},
		"zero days":        {"bot": {"1"}, "days": {"0"}},
		"too many days":    {"bot": {"1"}, "days": {"367"}},
		"bad clock":        {"bot": {"1"}, "fajr": {"25:00"}},
		"malformed lang":   {"bot": {"1"}, "lang": {"en-US"}},
		"overlong lang":    {"bot": {"1"}, "lang": {"abcdefghi"}},
		"non numeric days": {"bot": {"1"}, "days": {"week"}},
	}
	for name, values := range cases {
		if _, err := ParseCalendarQuery(values); !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("%s: err = %v, want ErrInvalidArgument", name, err)
		}
	}
}

func TestCalendarQueryValuesOmitsDefaults(t *testing.T) {
	values := CalendarQuery{BotID: 9, Days: CalendarDefaultDays}.Values()
	if values.Encode() != "bot=9" {
		t.Fatalf("values = %q, want bot=9", values.Encode())
	}
}
