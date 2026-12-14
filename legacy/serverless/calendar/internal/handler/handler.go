package handler

import (
	"context"
	"fmt"
	"time"

	"github.com/escalopa/prayer-bot/domain"
	"github.com/escalopa/prayer-bot/log"
)

type (
	DB interface {
		GetPrayerDays(ctx context.Context, botID int64, from, to time.Time) ([]*domain.PrayerDay, error)
	}

	Handler struct {
		cfg map[int64]*domain.BotConfig
		lp  *languagesProvider
		db  DB
		now func() time.Time
	}
)

func New(cfg map[int64]*domain.BotConfig, db DB) (*Handler, error) {
	lp, err := newLanguagesProvider()
	if err != nil {
		return nil, fmt.Errorf("create languages provider: %w", err)
	}

	return &Handler{cfg: cfg, lp: lp, db: db, now: time.Now}, nil
}

// Handle renders the feed for q, starting from today in the bot's city
// timezone and covering q.Days local dates. It returns domain.ErrNotFound for
// an unknown bot and domain.ErrInternal for storage failures. A window that
// runs past the loaded schedule yields only the days that exist.
func (h *Handler) Handle(ctx context.Context, q *domain.CalendarQuery) ([]byte, error) {
	botConfig, ok := h.cfg[q.BotID]
	if !ok || botConfig.Location.V() == nil {
		return nil, domain.ErrNotFound
	}
	loc := botConfig.Location.V()

	// Schedule rows are keyed by the city's local calendar date stored as a
	// UTC midnight (see loader and dispatcher nowDateUTC).
	now := h.now().In(loc)
	from := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	to := from.AddDate(0, 0, q.Days-1)

	days, err := h.db.GetPrayerDays(ctx, q.BotID, from, to)
	if err != nil {
		logCalendar("Handle.getPrayerDays", "failed to load schedule", log.Err(err), log.BotID(q.BotID))
		return nil, domain.ErrInternal
	}

	// WithOverrides returns copies, so stored rows stay untouched.
	scheduled := make([]*domain.PrayerDay, 0, len(days))
	for _, day := range days {
		scheduled = append(scheduled, day.WithOverrides(q.Overrides, loc))
	}

	return writeCalendar(calendarFeed{
		botID:     q.BotID,
		timezone:  loc.String(),
		text:      h.lp.GetText(q.LanguageCode),
		days:      scheduled,
		createdAt: now,
	}), nil
}
