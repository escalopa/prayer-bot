package domain

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// Calendar feed contract shared by the dispatcher (which builds subscription
// links) and the calendar function (which serves them). Keeping both sides
// here means a link handed out by the bot always parses in the feed.
const (
	CalendarFeedPath = "/prayer-times.ics"

	CalendarParamBot      = "bot"
	CalendarParamLanguage = "lang"
	CalendarParamDays     = "days"
	CalendarParamToken    = "token"

	CalendarDefaultDays = 30
	CalendarMaxDays     = 366

	maxCalendarLanguageLen = 8
	calendarTokenBytes     = 16 // 128-bit, hex-encoded to 32 characters
)

// calendarOverridePrayers lists the prayers a chat may fix with /settime; each
// is encoded as its own query parameter (for example dhuhr=13:00).
var calendarOverridePrayers = []PrayerID{
	PrayerIDFajr,
	PrayerIDDhuhr,
	PrayerIDAsr,
	PrayerIDMaghrib,
	PrayerIDIsha,
}

// CalendarQuery is everything a calendar feed needs.
//
// Links from /calendar carry a Token: a private, random per-chat value the feed
// resolves on every fetch, so the chat's current /settime overrides and
// language apply without a new link, and no chat or user ID appears in it.
//
// Without a Token the feed is fully stateless: language and overrides travel
// in the link itself. That form remains for links handed out before tokens.
type CalendarQuery struct {
	BotID        int64
	Token        string
	LanguageCode string
	Days         int
	Overrides    *PrayerOverrideConfig
}

// NewCalendarToken returns a random 128-bit token, hex-encoded.
func NewCalendarToken() (string, error) {
	buf := make([]byte, calendarTokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate calendar token: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// Values encodes the query. Defaults and empty overrides are omitted to keep
// links short. With a Token, language and overrides are resolved by the feed
// and therefore not encoded.
func (q CalendarQuery) Values() url.Values {
	values := url.Values{}
	values.Set(CalendarParamBot, strconv.FormatInt(q.BotID, 10))
	if q.Days != 0 && q.Days != CalendarDefaultDays {
		values.Set(CalendarParamDays, strconv.Itoa(q.Days))
	}
	if q.Token != "" {
		values.Set(CalendarParamToken, q.Token)
		return values
	}
	if q.LanguageCode != "" {
		values.Set(CalendarParamLanguage, q.LanguageCode)
	}
	for _, prayerID := range calendarOverridePrayers {
		if clock := q.Overrides.Get(prayerID); clock != "" {
			values.Set(prayerID.String(), clock)
		}
	}
	return values
}

// CalendarFeedURL joins the calendar function base URL with the feed path and
// encoded query. The base must be an absolute http(s) URL.
func CalendarFeedURL(base string, q CalendarQuery) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(base))
	if err != nil {
		return "", fmt.Errorf("%w: calendar base url: %v", ErrInvalidArgument, err)
	}
	if (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
		return "", fmt.Errorf("%w: calendar base url must be absolute http(s)", ErrInvalidArgument)
	}
	parsed.Path = strings.TrimSuffix(parsed.Path, "/") + CalendarFeedPath
	parsed.RawQuery = q.Values().Encode()
	parsed.Fragment = ""
	return parsed.String(), nil
}

// ParseCalendarQuery validates a feed request. All errors wrap
// ErrInvalidArgument so callers can map them to HTTP 400.
func ParseCalendarQuery(values url.Values) (*CalendarQuery, error) {
	botID, err := strconv.ParseInt(values.Get(CalendarParamBot), 10, 64)
	if err != nil || botID <= 0 {
		return nil, fmt.Errorf("%w: %s must be a positive integer", ErrInvalidArgument, CalendarParamBot)
	}

	q := &CalendarQuery{
		BotID:        botID,
		LanguageCode: strings.ToLower(values.Get(CalendarParamLanguage)),
		Days:         CalendarDefaultDays,
	}
	if !validCalendarLanguage(q.LanguageCode) {
		return nil, fmt.Errorf("%w: %s is malformed", ErrInvalidArgument, CalendarParamLanguage)
	}

	if token := values.Get(CalendarParamToken); token != "" {
		if !validCalendarToken(token) {
			return nil, fmt.Errorf("%w: %s is malformed", ErrInvalidArgument, CalendarParamToken)
		}
		q.Token = token
	}

	if raw := values.Get(CalendarParamDays); raw != "" {
		days, err := strconv.Atoi(raw)
		if err != nil || days < 1 || days > CalendarMaxDays {
			return nil, fmt.Errorf("%w: %s must be between 1 and %d", ErrInvalidArgument, CalendarParamDays, CalendarMaxDays)
		}
		q.Days = days
	}

	for _, prayerID := range calendarOverridePrayers {
		clock := values.Get(prayerID.String())
		if clock == "" {
			continue
		}
		if _, _, err := ParsePrayerClock(clock); err != nil {
			return nil, fmt.Errorf("%w: %s must be HH:MM", ErrInvalidArgument, prayerID)
		}
		if q.Overrides == nil {
			q.Overrides = &PrayerOverrideConfig{}
		}
		q.Overrides.Set(prayerID, clock)
	}

	return q, nil
}

func validCalendarToken(token string) bool {
	if len(token) != 2*calendarTokenBytes {
		return false
	}
	for _, r := range token {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

func validCalendarLanguage(code string) bool {
	if len(code) > maxCalendarLanguageLen {
		return false
	}
	for _, r := range code {
		if r < 'a' || r > 'z' {
			return false
		}
	}
	return true
}
