package handler

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/escalopa/prayer-bot/domain"
	"github.com/escalopa/prayer-bot/log"
	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

const (
	defaultLanguageCode = "en"

	prayerDayFormat  = "02/01/2006"
	prayerTimeFormat = "15:04"
	prayerText       = `
🗓 %s,  %s

🕊 %s — %s
🌤 %s — %s
☀️ %s — %s
🌇 %s — %s
🌅 %s — %s
🌙 %s — %s
`
)

type command string

const (
	regexCommandTmpl command = "^/[a-zA-Z_]+@%s$" // example: /next@global_prayer_bot

	// user commands

	startCommand       command = "start"
	helpCommand        command = "help"
	todayCommand       command = "today"
	tomorrowCommand    command = "tomorrow"
	dateCommand        command = "date" // 2 stages
	nextCommand        command = "next"
	calendarCommand    command = "calendar"
	remindCommand      command = "remind" // 1 stage
	setTimeCommand     command = "settime"
	resetTimeCommand   command = "resettime"
	bugCommand         command = "bug"      // 1 stage
	feedbackCommand    command = "feedback" // 1 stage
	languageCommand    command = "language" // 1 stage
	subscribeCommand   command = "subscribe"
	unsubscribeCommand command = "unsubscribe"
	cancelCommand      command = "cancel"

	// admin commands

	adminCommand    command = "admin"
	infoCommand     command = "info"
	replyCommand    command = "reply" // 1 stage
	statsCommand    command = "stats"
	announceCommand command = "announce" // 1 stage
)

func (c command) String() string {
	return string(c)
}

func (h *Handler) start(ctx context.Context, b *bot.Bot, update *models.Update) error {
	return h.help(ctx, b, update)
}

func (h *Handler) help(ctx context.Context, b *bot.Bot, _ *models.Update) error {
	chat := getContextChat(ctx)

	_, err := b.SendMessage(ctx, markdownMessage(chat.ChatID, h.lp.GetText(chat.LanguageCode).Help))

	if err != nil {
		logCommand("help: send message", log.Err(err), log.BotID(chat.BotID), log.ChatID(chat.ChatID))
		return domain.ErrInternal
	}

	h.resetState(ctx, chat)
	return nil
}

// setTime fixes one obligatory prayer to a daily local clock time for this chat.
// It deliberately works in both private chats and groups: the configuration is
// stored against the chat, not against an individual Telegram user.
func (h *Handler) setTime(ctx context.Context, b *bot.Bot, update *models.Update) error {
	chat := getContextChat(ctx)
	parts := strings.Fields(update.Message.Text)
	if len(parts) != 3 {
		_, _ = b.SendMessage(ctx, markdownMessage(chat.ChatID, "Usage: `/settime <fajr|dhuhr|asr|maghrib|isha> <HH:MM>`\nExample: `/settime dhuhr 13:00`"))
		return nil
	}
	prayerID := domain.ParsePrayerID(strings.ToLower(parts[1]))
	if prayerID == domain.PrayerIDUnknown || prayerID == domain.PrayerIDShuruq {
		_, _ = b.SendMessage(ctx, markdownMessage(chat.ChatID, "Choose one of: fajr, dhuhr, asr, maghrib, isha."))
		return nil
	}
	if _, _, err := domain.ParsePrayerClock(parts[2]); err != nil {
		_, _ = b.SendMessage(ctx, markdownMessage(chat.ChatID, "Use a 24-hour clock in `HH:MM` format, for example `13:00`."))
		return nil
	}
	if err := h.db.SetPrayerOverride(ctx, chat.BotID, chat.ChatID, prayerID, parts[2]); err != nil {
		logCommand("setTime: save override", log.Err(err), log.BotID(chat.BotID), log.ChatID(chat.ChatID))
		return domain.ErrInternal
	}
	_, err := b.SendMessage(ctx, &bot.SendMessageParams{
		ChatID: chat.ChatID,
		Text:   fmt.Sprintf("%s is now fixed at %s every day for this chat. It will be used in schedules and reminders.", strings.Title(prayerID.String()), parts[2]),
	})
	return err
}

func (h *Handler) resetTime(ctx context.Context, b *bot.Bot, update *models.Update) error {
	chat := getContextChat(ctx)
	parts := strings.Fields(update.Message.Text)
	if len(parts) != 2 {
		_, _ = b.SendMessage(ctx, markdownMessage(chat.ChatID, "Usage: `/resettime <fajr|dhuhr|asr|maghrib|isha|all>`"))
		return nil
	}
	ids := []domain.PrayerID{domain.ParsePrayerID(strings.ToLower(parts[1]))}
	if strings.EqualFold(parts[1], "all") {
		ids = []domain.PrayerID{domain.PrayerIDFajr, domain.PrayerIDDhuhr, domain.PrayerIDAsr, domain.PrayerIDMaghrib, domain.PrayerIDIsha}
	}
	for _, prayerID := range ids {
		if prayerID == domain.PrayerIDUnknown || prayerID == domain.PrayerIDShuruq {
			_, _ = b.SendMessage(ctx, markdownMessage(chat.ChatID, "Choose a prayer or `all`."))
			return nil
		}
		if err := h.db.SetPrayerOverride(ctx, chat.BotID, chat.ChatID, prayerID, ""); err != nil {
			return domain.ErrInternal
		}
	}
	_, err := b.SendMessage(ctx, markdownMessage(chat.ChatID, "The calculated prayer time is active again for this chat."))
	return err
}

func (h *Handler) today(ctx context.Context, b *bot.Bot, _ *models.Update) error {
	chat := getContextChat(ctx)

	prayerDay, err := h.db.GetPrayerDay(ctx, chat.BotID, h.nowDateUTC(chat.BotID))
	if err != nil {
		logCommand("today: get prayer day", log.Err(err), log.BotID(chat.BotID), log.ChatID(chat.ChatID))
		return domain.ErrInternal
	}

	_, err = b.SendMessage(ctx, markdownMessage(chat.ChatID, h.formatPrayerDay(chat.BotID, prayerDay.WithOverrides(chat.Reminder.Overrides, h.cfg[chat.BotID].Location.V()), chat.LanguageCode)))
	if err != nil {
		logCommand("today: send message", log.Err(err), log.BotID(chat.BotID), log.ChatID(chat.ChatID))
		return domain.ErrInternal
	}

	h.resetState(ctx, chat)
	return nil
}

func (h *Handler) tomorrow(ctx context.Context, b *bot.Bot, _ *models.Update) error {
	chat := getContextChat(ctx)

	tomorrow := h.nowDateUTC(chat.BotID).Add(24 * time.Hour)
	prayerDay, err := h.db.GetPrayerDay(ctx, chat.BotID, tomorrow)
	if err != nil {
		logCommand("tomorrow: get prayer day", log.Err(err), log.BotID(chat.BotID), log.ChatID(chat.ChatID))
		return domain.ErrInternal
	}

	_, err = b.SendMessage(ctx, markdownMessage(chat.ChatID, h.formatPrayerDay(chat.BotID, prayerDay.WithOverrides(chat.Reminder.Overrides, h.cfg[chat.BotID].Location.V()), chat.LanguageCode)))
	if err != nil {
		logCommand("tomorrow: send message", log.Err(err), log.BotID(chat.BotID), log.ChatID(chat.ChatID))
		return domain.ErrInternal
	}

	h.resetState(ctx, chat)
	return nil
}

func (h *Handler) date(ctx context.Context, b *bot.Bot, _ *models.Update) error {
	chat := getContextChat(ctx)

	_, err := b.SendMessage(ctx, markdownMessageWithMarkup(
		chat.ChatID,
		h.lp.GetText(chat.LanguageCode).PrayerDate,
		h.monthsKeyboard(chat.LanguageCode),
	))
	if err != nil {
		logCommand("date: send message", log.Err(err), log.BotID(chat.BotID), log.ChatID(chat.ChatID))
		return domain.ErrInternal
	}

	h.resetState(ctx, chat)
	return nil
}

func (h *Handler) next(ctx context.Context, b *bot.Bot, _ *models.Update) error {
	chat := getContextChat(ctx)

	var (
		now  = h.now(chat.BotID)
		date = h.nowDateUTC(chat.BotID)
	)

	prayerDay, err := h.db.GetPrayerDay(ctx, chat.BotID, date)
	if err != nil {
		logCommand("next: get prayer day", log.Err(err), log.BotID(chat.BotID), log.ChatID(chat.ChatID))
		return domain.ErrInternal
	}
	prayerDay = prayerDay.WithOverrides(chat.Reminder.Overrides, h.cfg[chat.BotID].Location.V())

	var prayerTime time.Time
	prayerID, duration := domain.PrayerIDUnknown, time.Duration(0)
	switch {
	case prayerDay.Fajr.After(now):
		prayerID, duration, prayerTime = domain.PrayerIDFajr, prayerDay.Fajr.Sub(now), prayerDay.Fajr
	case prayerDay.Shuruq.After(now):
		prayerID, duration, prayerTime = domain.PrayerIDShuruq, prayerDay.Shuruq.Sub(now), prayerDay.Shuruq
	case prayerDay.Dhuhr.After(now):
		prayerID, duration, prayerTime = domain.PrayerIDDhuhr, prayerDay.Dhuhr.Sub(now), prayerDay.Dhuhr
	case prayerDay.Asr.After(now):
		prayerID, duration, prayerTime = domain.PrayerIDAsr, prayerDay.Asr.Sub(now), prayerDay.Asr
	case prayerDay.Maghrib.After(now):
		prayerID, duration, prayerTime = domain.PrayerIDMaghrib, prayerDay.Maghrib.Sub(now), prayerDay.Maghrib
	case prayerDay.Isha.After(now):
		prayerID, duration, prayerTime = domain.PrayerIDIsha, prayerDay.Isha.Sub(now), prayerDay.Isha
	case prayerDay.NextDay.Fajr.After(now):
		prayerID, duration, prayerTime = domain.PrayerIDFajr, prayerDay.NextDay.Fajr.Sub(now), prayerDay.NextDay.Fajr
	case prayerDay.NextDay.Shuruq.After(now):
		prayerID, duration, prayerTime = domain.PrayerIDShuruq, prayerDay.NextDay.Shuruq.Sub(now), prayerDay.NextDay.Shuruq
	default:
		logCommand("next: no prayer time found",
			log.BotID(chat.BotID),
			log.ChatID(chat.ChatID),
			log.String("date", date.String()),
			log.String("prayer_day", fmt.Sprintf("%+v", prayerDay)),
			log.String("now", now.String()),
		)
		return nil
	}

	text := h.lp.GetText(chat.LanguageCode)
	_, err = b.SendMessage(ctx, markdownMessage(chat.ChatID, fmt.Sprintf(text.PrayerSoon,
		text.Prayer[int(prayerID)],
		domain.FormatDuration(duration),
		prayerTime.In(h.cfg[chat.BotID].Location.V()).Format(prayerTimeFormat),
	)))
	if err != nil {
		logCommand("next: send message",
			log.Err(err),
			log.BotID(chat.BotID),
			log.ChatID(chat.ChatID),
			log.String("date", date.String()),
			log.String("prayer_day", fmt.Sprintf("%+v", prayerDay)),
		)
		return domain.ErrInternal
	}

	h.resetState(ctx, chat)
	return nil
}

// calendar replies with this chat's private calendar subscription link. The
// link is only in the buttons (Google subscribe and copy), never in the text.
// It carries a stable per-chat token; the feed resolves it on every fetch, so
// later /settime and /language changes reach the calendar automatically and
// sending /calendar again returns the same link.
func (h *Handler) calendar(ctx context.Context, b *bot.Bot, _ *models.Update) error {
	chat := getContextChat(ctx)
	text := h.lp.GetText(chat.LanguageCode)

	feedURL, err := h.calendarFeedURL(ctx, chat)
	if err != nil {
		logCommand("calendar: build feed url", log.Err(err), log.BotID(chat.BotID), log.ChatID(chat.ChatID))
		if _, err := b.SendMessage(ctx, markdownMessage(chat.ChatID, text.Calendar.Unavailable)); err != nil {
			logCommand("calendar: send unavailable message", log.Err(err), log.BotID(chat.BotID), log.ChatID(chat.ChatID))
			return domain.ErrInternal
		}
		h.resetState(ctx, chat)
		return nil
	}

	_, err = b.SendMessage(ctx, markdownMessageWithMarkup(
		chat.ChatID,
		text.Calendar.Start,
		calendarKeyboard(text, feedURL),
	))
	if err != nil {
		logCommand("calendar: send message", log.Err(err), log.BotID(chat.BotID), log.ChatID(chat.ChatID))
		return domain.ErrInternal
	}

	h.resetState(ctx, chat)
	return nil
}

// calendarFeedURL returns the chat's stable token link, creating the token on
// first use. The token is never logged: it is a bearer credential for the feed.
func (h *Handler) calendarFeedURL(ctx context.Context, chat *domain.Chat) (string, error) {
	if h.calendarURL == "" {
		return "", fmt.Errorf("%w: CALENDAR_URL is not configured", domain.ErrInvalidArgument)
	}

	candidate, err := domain.NewCalendarToken()
	if err != nil {
		return "", err
	}
	token, err := h.db.GetOrCreateCalendarToken(ctx, chat.BotID, chat.ChatID, candidate)
	if err != nil {
		return "", fmt.Errorf("get calendar token: %w", err)
	}

	return domain.CalendarFeedURL(h.calendarURL, domain.CalendarQuery{BotID: chat.BotID, Token: token})
}

func (h *Handler) remind(ctx context.Context, b *bot.Bot, _ *models.Update) error {
	chat := getContextChat(ctx)
	text := h.lp.GetText(chat.LanguageCode)

	var messageText string
	if chat.Subscribed {
		messageText = text.RemindMenu.TitleEnabled
	} else {
		messageText = text.RemindMenu.TitleDisabled
	}

	_, err := b.SendMessage(ctx, markdownMessageWithMarkup(chat.ChatID, messageText, h.remindMenuKeyboard(chat)))
	if err != nil {
		logCommand("remind: send message", log.Err(err), log.BotID(chat.BotID), log.ChatID(chat.ChatID))
		return domain.ErrInternal
	}

	h.resetState(ctx, chat)
	return nil
}

func (h *Handler) bug(ctx context.Context, b *bot.Bot, _ *models.Update) error {
	chat := getContextChat(ctx)

	_, err := b.SendMessage(ctx, markdownMessage(chat.ChatID, h.lp.GetText(chat.LanguageCode).Bug.Start))
	if err != nil {
		logCommand("bug: send message", log.Err(err), log.BotID(chat.BotID), log.ChatID(chat.ChatID))
		return domain.ErrInternal
	}

	err = h.db.SetState(ctx, chat.BotID, chat.ChatID, bugState.String())
	if err != nil {
		logCommand("bug: set state", log.Err(err), log.BotID(chat.BotID), log.ChatID(chat.ChatID))
		return domain.ErrInternal
	}

	return nil
}

func (h *Handler) feedback(ctx context.Context, b *bot.Bot, _ *models.Update) error {
	chat := getContextChat(ctx)

	_, err := b.SendMessage(ctx, markdownMessage(chat.ChatID, h.lp.GetText(chat.LanguageCode).Feedback.Start))
	if err != nil {
		logCommand("feedback: send message", log.Err(err), log.BotID(chat.BotID), log.ChatID(chat.ChatID))
		return domain.ErrInternal
	}

	err = h.db.SetState(ctx, chat.BotID, chat.ChatID, feedbackState.String())
	if err != nil {
		logCommand("feedback: set state", log.Err(err), log.BotID(chat.BotID), log.ChatID(chat.ChatID))
		return domain.ErrInternal
	}

	return nil
}

func (h *Handler) language(ctx context.Context, b *bot.Bot, _ *models.Update) error {
	chat := getContextChat(ctx)

	_, err := b.SendMessage(ctx, markdownMessageWithMarkup(
		chat.ChatID,
		h.lp.GetText(chat.LanguageCode).Language.Start,
		h.languagesKeyboard(),
	))
	if err != nil {
		logCommand("language: send message", log.Err(err), log.BotID(chat.BotID), log.ChatID(chat.ChatID))
		return domain.ErrInternal
	}

	h.resetState(ctx, chat)
	return nil
}

func (h *Handler) admin(ctx context.Context, b *bot.Bot, _ *models.Update) error {
	chat := getContextChat(ctx)

	_, err := b.SendMessage(ctx, markdownMessage(chat.ChatID, h.lp.GetText(chat.LanguageCode).HelpAdmin))
	if err != nil {
		logCommand("admin: send message", log.Err(err), log.BotID(chat.BotID), log.ChatID(chat.ChatID))
		return domain.ErrInternal
	}

	h.resetState(ctx, chat)
	return nil
}

func (h *Handler) info(ctx context.Context, b *bot.Bot, _ *models.Update) error {
	chat := getContextChat(ctx)
	text := h.lp.GetText(chat.LanguageCode)

	chatType := text.Info.Type.Private
	if isChatGroup(chat.ChatID) {
		chatType = text.Info.Type.Group
	}

	subscriptionStatus := text.Info.Disabled
	if chat.Subscribed {
		subscriptionStatus = text.Info.Enabled
	}

	jamaatInfo := ""
	if isChatGroup(chat.ChatID) {
		jamaatStatus := text.Info.Disabled
		if chat.Reminder.Jamaat.Enabled {
			jamaatStatus = text.Info.Enabled
		}
		jamaatInfo = fmt.Sprintf(text.Info.Jamaat,
			jamaatStatus,
			domain.FormatDuration(chat.Reminder.Jamaat.Delay.Fajr.Duration()),
			domain.FormatDuration(chat.Reminder.Jamaat.Delay.Dhuhr.Duration()),
			domain.FormatDuration(chat.Reminder.Jamaat.Delay.Asr.Duration()),
			domain.FormatDuration(chat.Reminder.Jamaat.Delay.Maghrib.Duration()),
			domain.FormatDuration(chat.Reminder.Jamaat.Delay.Isha.Duration()),
		)
	}

	message := fmt.Sprintf(text.Info.Default,
		fmt.Sprintf("%d", chat.ChatID),
		chatType,
		chat.LanguageCode,
		chat.State,
		subscriptionStatus,
		domain.FormatDuration(chat.Reminder.Tomorrow.Offset.Duration()),
		domain.FormatDuration(chat.Reminder.Soon.Offset.Duration()),
		jamaatInfo,
	)

	_, err := b.SendMessage(ctx, markdownMessage(chat.ChatID, message))
	if err != nil {
		logCommand("info: send message", log.Err(err), log.BotID(chat.BotID), log.ChatID(chat.ChatID))
		return domain.ErrInternal
	}

	h.resetState(ctx, chat)
	return nil
}

func (h *Handler) reply(ctx context.Context, b *bot.Bot, _ *models.Update) error {
	chat := getContextChat(ctx)

	err := h.db.SetState(ctx, chat.BotID, chat.ChatID, string(replyState))
	if err != nil {
		logCommand("reply: set state", log.Err(err), log.BotID(chat.BotID), log.ChatID(chat.ChatID))
		return domain.ErrInternal
	}

	_, err = b.SendMessage(ctx, markdownMessage(chat.ChatID, h.lp.GetText(chat.LanguageCode).Reply.Start))
	if err != nil {
		logCommand("reply: send message", log.Err(err), log.BotID(chat.BotID), log.ChatID(chat.ChatID))
		return domain.ErrInternal
	}

	h.resetState(ctx, chat)
	return nil
}

func (h *Handler) stats(ctx context.Context, b *bot.Bot, _ *models.Update) error {
	chat := getContextChat(ctx)

	stats, err := h.db.GetStats(ctx, chat.BotID)
	if err != nil {
		logCommand("stats: get stats", log.Err(err), log.BotID(chat.BotID), log.ChatID(chat.ChatID))
		return domain.ErrInternal
	}

	languagesStats := &strings.Builder{}
	for _, lang := range h.lp.GetLanguages() {
		languagesStats.WriteString(fmt.Sprintf("%s: %d\n", lang.Code, stats.LanguagesGrouped[lang.Code]))
	}

	message := fmt.Sprintf(h.lp.GetText(chat.LanguageCode).Stats,
		stats.Users,
		stats.Subscribed,
		stats.Unsubscribed,
		languagesStats.String(),
	)
	_, err = b.SendMessage(ctx, markdownMessage(chat.ChatID, message))
	if err != nil {
		logCommand("stats: send message", log.Err(err), log.BotID(chat.BotID), log.ChatID(chat.ChatID))
		return domain.ErrInternal
	}

	h.resetState(ctx, chat)
	return nil
}

func (h *Handler) announce(ctx context.Context, b *bot.Bot, _ *models.Update) error {
	chat := getContextChat(ctx)

	err := h.db.SetState(ctx, chat.BotID, chat.ChatID, string(announceState))
	if err != nil {
		logCommand("announce: set state", log.Err(err), log.BotID(chat.BotID), log.ChatID(chat.ChatID))
		return domain.ErrInternal
	}

	_, err = b.SendMessage(ctx, markdownMessage(chat.ChatID, h.lp.GetText(chat.LanguageCode).Announce.Start))
	if err != nil {
		logCommand("announce: send message", log.Err(err), log.BotID(chat.BotID), log.ChatID(chat.ChatID))
		return domain.ErrInternal
	}

	h.resetState(ctx, chat)
	return nil
}

func (h *Handler) cancel(ctx context.Context, b *bot.Bot, _ *models.Update) error {
	chat := getContextChat(ctx)

	if chat.State == string(defaultState) {
		_, err := b.SendMessage(ctx, markdownMessage(chat.ChatID, h.lp.GetText(chat.LanguageCode).Noop))
		if err != nil {
			logCommand("cancel: send message", log.Err(err), log.BotID(chat.BotID), log.ChatID(chat.ChatID))
			return domain.ErrInternal
		}
		return nil
	}

	err := h.db.SetState(ctx, chat.BotID, chat.ChatID, string(defaultState))
	if err != nil {
		logCommand("cancel: set state", log.Err(err), log.BotID(chat.BotID), log.ChatID(chat.ChatID))
		return domain.ErrInternal
	}

	_, err = b.SendMessage(ctx, markdownMessage(chat.ChatID, h.lp.GetText(chat.LanguageCode).Cancel))
	if err != nil {
		logCommand("cancel: send message", log.Err(err), log.BotID(chat.BotID), log.ChatID(chat.ChatID))
		return domain.ErrInternal
	}

	return nil
}

func (h *Handler) defaultHandler(ctx context.Context, b *bot.Bot, update *models.Update) error {
	chat := getContextChat(ctx)

	var err error
	switch chat.State {
	case string(bugState):
		err = h.bugState(ctx, b, update)
	case string(feedbackState):
		err = h.feedbackState(ctx, b, update)
	case string(replyState):
		err = h.replyState(ctx, b, update)
	case string(announceState):
		err = h.announceState(ctx, b, update)
	default:
		ok := h.isDirectoBotCommand(ctx, chat, b, update)
		if ok {
			b.ProcessUpdate(ctx, update)
			return nil
		}
		infoDispatcher("defaultHandler.unexpectedUpdate", "received unexpected update type",
			log.BotID(chat.BotID), log.ChatID(chat.ChatID), "update", update)
		return nil // do nothing
	}

	if err != nil {
		logCommand("defaultHandler: process state",
			log.Err(err),
			log.BotID(chat.BotID),
			log.ChatID(chat.ChatID),
			log.String("state", chat.State),
		)
		return domain.ErrInternal
	}

	h.resetState(ctx, chat)
	return nil
}

func (h *Handler) isDirectoBotCommand(ctx context.Context, chat *domain.Chat, b *bot.Bot, update *models.Update) bool {
	user, err := b.GetMe(ctx)
	if err != nil {
		logCommand("get me", log.Err(err), log.BotID(chat.BotID), log.ChatID(chat.ChatID))
		return false
	}

	regexCommand := fmt.Sprintf(string(regexCommandTmpl), user.Username /* bot username */)
	exp, err := regexp.Compile(regexCommand)
	if err != nil {
		logCommand("regex compile", log.Err(err), log.BotID(chat.BotID), log.ChatID(chat.ChatID))
		return false
	}

	if update.Message == nil || !exp.Match([]byte(update.Message.Text)) {
		return false
	}

	// mutate the message and try to process it again
	update.Message.Text = strings.TrimSuffix(update.Message.Text, fmt.Sprintf("@%s", user.Username))
	update.Message.Entities[0].Length = len(update.Message.Text)
	// update.Message.Entities[0].Type = models.MessageEntityTypeBotCommand
	return true
}

func (h *Handler) resetState(ctx context.Context, chat *domain.Chat) {
	if chat.State == string(defaultState) {
		return
	}
	err := h.db.SetState(ctx, chat.BotID, chat.ChatID, string(defaultState))
	if err != nil {
		logCommand("reset state", log.Err(err))
	}
}
