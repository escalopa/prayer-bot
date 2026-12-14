package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"sync"
	"time"

	"github.com/escalopa/prayer-bot/domain"
	"github.com/escalopa/prayer-bot/log"
	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

type (
	DB interface {
		CreateChat(ctx context.Context, botID int64, chatID int64, languageCode string, state string, reminder *domain.Reminder) error
		GetChat(ctx context.Context, botID int64, chatID int64) (chat *domain.Chat, _ error)
		GetChats(ctx context.Context, botID int64) (chats []*domain.Chat, _ error)
		SetState(ctx context.Context, botID int64, chatID int64, state string) error

		GetStats(ctx context.Context, botID int64) (*domain.Stats, error)
		GetPrayerDay(ctx context.Context, botID int64, date time.Time) (*domain.PrayerDay, error)

		SetSubscribed(ctx context.Context, botID int64, chatID int64, subscribed bool) error
		SetLanguageCode(ctx context.Context, botID int64, chatID int64, languageCode string) error
		SetReminderOffset(ctx context.Context, botID int64, chatID int64, reminderType domain.ReminderType, offset time.Duration) error
		SetJamaatEnabled(ctx context.Context, botID int64, chatID int64, enabled bool) error
		SetJamaatDelay(ctx context.Context, botID int64, chatID int64, prayerID domain.PrayerID, delay time.Duration) error
		SetPrayerOverride(ctx context.Context, botID int64, chatID int64, prayerID domain.PrayerID, clock string) error
		GetOrCreateCalendarToken(ctx context.Context, botID int64, chatID int64, candidate string) (string, error)
	}

	Handler struct {
		cfg map[int64]*domain.BotConfig
		lp  *languagesProvider
		db  DB

		// calendarURL is the base URL of the public calendar function. Empty
		// disables /calendar with a friendly "unavailable" reply.
		calendarURL string

		bots   map[int64]*bot.Bot
		botsMu sync.Mutex
	}
)

func New(cfg map[int64]*domain.BotConfig, db DB, calendarURL string) (*Handler, error) {
	lp, err := newLanguageProvider()
	if err != nil {
		return nil, fmt.Errorf("create language provider: %w", err)
	}

	return &Handler{
		cfg:         cfg,
		lp:          lp,
		db:          db,
		calendarURL: calendarURL,
		bots:        make(map[int64]*bot.Bot),
	}, nil
}

func (h *Handler) opts() []bot.Option {
	return []bot.Option{
		// Webhook mode: ProcessUpdate must finish before HTTP handler returns;
		// default async handlers run after defer cancel() in dispatcher.go.
		bot.WithNotAsyncHandlers(),

		bot.WithDefaultHandler(h.errorH(h.chatH(h.defaultHandler))),

		bot.WithMessageTextHandler(startCommand.String(), bot.MatchTypeCommandStartOnly, h.errorH(h.chatH(h.start))),
		bot.WithMessageTextHandler(helpCommand.String(), bot.MatchTypeCommand, h.errorH(h.chatH(h.help))),
		bot.WithMessageTextHandler(todayCommand.String(), bot.MatchTypeCommand, h.errorH(h.chatH(h.today))),
		bot.WithMessageTextHandler(tomorrowCommand.String(), bot.MatchTypeCommand, h.errorH(h.chatH(h.tomorrow))),
		bot.WithMessageTextHandler(dateCommand.String(), bot.MatchTypeCommand, h.errorH(h.chatH(h.date))),
		bot.WithMessageTextHandler(nextCommand.String(), bot.MatchTypeCommand, h.errorH(h.chatH(h.next))),
		bot.WithMessageTextHandler(calendarCommand.String(), bot.MatchTypeCommand, h.errorH(h.chatH(h.calendar))),
		bot.WithMessageTextHandler(remindCommand.String(), bot.MatchTypeCommand, h.errorH(h.chatH(h.remind))),
		bot.WithMessageTextHandler(setTimeCommand.String(), bot.MatchTypeCommand, h.errorH(h.chatH(h.setTime))),
		bot.WithMessageTextHandler(resetTimeCommand.String(), bot.MatchTypeCommand, h.errorH(h.chatH(h.resetTime))),
		bot.WithMessageTextHandler(bugCommand.String(), bot.MatchTypeCommand, h.errorH(h.chatH(h.bug))),
		bot.WithMessageTextHandler(feedbackCommand.String(), bot.MatchTypeCommand, h.errorH(h.chatH(h.feedback))),
		bot.WithMessageTextHandler(languageCommand.String(), bot.MatchTypeCommand, h.errorH(h.chatH(h.language))),
		bot.WithMessageTextHandler(cancelCommand.String(), bot.MatchTypeCommand, h.errorH(h.chatH(h.cancel))),

		bot.WithMessageTextHandler(adminCommand.String(), bot.MatchTypeCommand, h.errorH(h.chatH(h.authorizeH(h.admin)))),
		bot.WithMessageTextHandler(infoCommand.String(), bot.MatchTypeCommand, h.errorH(h.chatH(h.authorizeH(h.info)))),
		bot.WithMessageTextHandler(replyCommand.String(), bot.MatchTypeCommand, h.errorH(h.chatH(h.authorizeH(h.reply)))),
		bot.WithMessageTextHandler(statsCommand.String(), bot.MatchTypeCommand, h.errorH(h.chatH(h.authorizeH(h.stats)))),
		bot.WithMessageTextHandler(announceCommand.String(), bot.MatchTypeCommand, h.errorH(h.chatH(h.authorizeH(h.announce)))),

		bot.WithCallbackQueryDataHandler(monthQuery.String(), bot.MatchTypePrefix, h.errorH(h.chatH(h.monthQuery))),
		bot.WithCallbackQueryDataHandler(dayQuery.String(), bot.MatchTypePrefix, h.errorH(h.chatH(h.dayQuery))),
		bot.WithCallbackQueryDataHandler(languageQuery.String(), bot.MatchTypePrefix, h.errorH(h.chatH(h.languageQuery))),
		bot.WithCallbackQueryDataHandler(emptyQuery.String(), bot.MatchTypePrefix, h.errorH(h.chatH(h.emptyQuery))),
		bot.WithCallbackQueryDataHandler(remindMenuQuery.String(), bot.MatchTypePrefix, h.errorH(h.chatH(h.remindMenuQuery))),
		bot.WithCallbackQueryDataHandler(remindToggleQuery.String(), bot.MatchTypePrefix, h.errorH(h.chatH(h.remindToggleQuery))),
		bot.WithCallbackQueryDataHandler(remindEditQuery.String(), bot.MatchTypePrefix, h.errorH(h.chatH(h.remindEditQuery))),
		bot.WithCallbackQueryDataHandler(remindAdjustQuery.String(), bot.MatchTypePrefix, h.errorH(h.chatH(h.remindAdjustQuery))),
		bot.WithCallbackQueryDataHandler(remindJamaatMenuQuery.String(), bot.MatchTypePrefix, h.errorH(h.chatH(h.remindJamaatMenuQuery))),
		bot.WithCallbackQueryDataHandler(remindJamaatToggleQuery.String(), bot.MatchTypePrefix, h.errorH(h.chatH(h.remindJamaatToggleQuery))),
		bot.WithCallbackQueryDataHandler(remindJamaatEditQuery.String(), bot.MatchTypePrefix, h.errorH(h.chatH(h.remindJamaatEditQuery))),
		bot.WithCallbackQueryDataHandler(remindJamaatAdjustQuery.String(), bot.MatchTypePrefix, h.errorH(h.chatH(h.remindJamaatAdjustQuery))),
		bot.WithCallbackQueryDataHandler(remindBackQuery.String(), bot.MatchTypePrefix, h.errorH(h.chatH(h.remindBackQuery))),
		bot.WithCallbackQueryDataHandler(remindCloseQuery.String(), bot.MatchTypePrefix, h.errorH(h.chatH(h.remindCloseQuery))),
	}
}

func (h *Handler) errorH(fn func(ctx context.Context, b *bot.Bot, update *models.Update) error) func(ctx context.Context, b *bot.Bot, update *models.Update) {
	return func(ctx context.Context, b *bot.Bot, update *models.Update) {
		defer func() {
			if r := recover(); r != nil {
				logDispatcher("errorH.recover", "panic recovered",
					log.String("stack", string(debug.Stack())),
					log.String("err", fmt.Sprintf("%+v", r)),
					"update", update,
				)
			}
		}()

		infoDispatcher("errorH.processUpdate", "received telegram update", "update", update)
		err := fn(ctx, b, update)
		if err != nil {
			logDispatcher("errorH.processUpdate", "handler returned error", log.Err(err), "update", update)
		}
	}
}

func (h *Handler) chatH(fn func(ctx context.Context, b *bot.Bot, update *models.Update) error) func(ctx context.Context, b *bot.Bot, update *models.Update) error {
	return func(ctx context.Context, b *bot.Bot, update *models.Update) error {
		chat, err := h.getChat(ctx, update)
		if err != nil {
			if errors.Is(err, domain.ErrInvalidArgument) {
				return nil
			}
			logDispatcher("chatH.getChat", "failed to resolve chat for update", log.Err(err))
			return err
		}
		ctx = setContextChat(ctx, chat)
		return fn(ctx, b, update)
	}
}

func (h *Handler) authorizeH(fn func(ctx context.Context, b *bot.Bot, update *models.Update) error) func(ctx context.Context, b *bot.Bot, update *models.Update) error {
	return func(ctx context.Context, b *bot.Bot, update *models.Update) error {
		chat := getContextChat(ctx)

		isAdminUser := h.cfg[chat.BotID].OwnerID == update.Message.From.ID
		if isAdminUser {
			return fn(ctx, b, update)
		}

		return h.help(ctx, b, update)
	}
}

func (h *Handler) Authenticate(headers map[string]string) (int64, error) {
	const telegramBotAPISecretTokenHeader = "X-Telegram-Bot-Api-Secret-Token"

	secretToken := headers[telegramBotAPISecretTokenHeader]
	if secretToken == "" {
		return 0, fmt.Errorf("empty secret token header")
	}

	for _, botConfig := range h.cfg {
		if botConfig.Secret == secretToken {
			return botConfig.BotID, nil
		}
	}

	return 0, fmt.Errorf("secret token mismatch")
}

func (h *Handler) Handle(ctx context.Context, botID int64, data string) error {
	b, err := h.getBot(botID)
	if err != nil {
		logDispatcher("Handle.getBot", "failed to get telegram bot client", log.Err(err), log.BotID(botID), log.String("payload", data))
		return err
	}

	var update models.Update
	err = json.Unmarshal([]byte(data), &update)
	if err != nil {
		logDispatcher("Handle.unmarshalUpdate", "failed to decode telegram update json", log.Err(err), log.String("payload", data))
		return nil
	}

	ctx = setContextBotID(ctx, botID)
	b.ProcessUpdate(ctx, &update)
	return nil
}

func (h *Handler) getBot(botID int64) (*bot.Bot, error) {
	h.botsMu.Lock()
	defer h.botsMu.Unlock()

	b, ok := h.bots[botID]
	if ok {
		return b, nil
	}

	botConfig, ok := h.cfg[botID]
	if !ok {
		logDispatcher("getBot.configLookup", "bot config not found", log.BotID(botID))
		return nil, domain.ErrNotFound
	}

	b, err := bot.New(botConfig.Token, h.opts()...)
	if err != nil {
		logDispatcher("getBot.createClient", "failed to create telegram bot client", log.BotID(botID), log.Err(err))
		return nil, domain.ErrInternal
	}

	h.bots[botID] = b
	return b, nil
}

func (h *Handler) getChat(ctx context.Context, update *models.Update) (*domain.Chat, error) {
	botID := getContextBotID(ctx)
	chatID := int64(0)

	switch {
	case update.Message != nil:
		chatID = update.Message.Chat.ID
	case update.CallbackQuery != nil && update.CallbackQuery.Message.Message != nil:
		chatID = update.CallbackQuery.Message.Message.Chat.ID
	default:
		bytes, _ := json.Marshal(update)
		infoDispatcher("getChat.ignoreUpdate", "ignoring update without message or callback", log.BotID(botID), log.String("update", string(bytes)))
		return nil, domain.ErrInvalidArgument // ignore message
	}

	chat, err := h.db.GetChat(ctx, botID, chatID)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		logDispatcher("getChat.loadExisting", "db GetChat failed", log.Err(err), log.BotID(botID), log.ChatID(chatID), "update", update)
		return nil, domain.ErrInternal
	}

	if chat != nil { // chat found
		return chat, nil
	}

	// chat not found then create it

	languageCode := defaultLanguageCode
	if h.lp.IsSupportedCode(update.Message.From.LanguageCode) {
		languageCode = update.Message.From.LanguageCode
	}

	now := h.now(botID)
	reminder := &domain.Reminder{
		Tomorrow: &domain.ReminderConfig{
			LastAt: now,
			Offset: domain.Duration(3 * time.Hour),
		},
		Soon: &domain.ReminderConfig{
			LastAt: now,
			Offset: domain.Duration(20 * time.Minute),
		},
		Arrive: &domain.ReminderConfig{LastAt: now},
		Jamaat: &domain.JamaatConfig{
			Delay: &domain.JamaatDelayConfig{
				Fajr:    domain.Duration(10 * time.Minute),
				Dhuhr:   domain.Duration(10 * time.Minute),
				Asr:     domain.Duration(10 * time.Minute),
				Maghrib: domain.Duration(10 * time.Minute),
				Isha:    domain.Duration(20 * time.Minute),
			},
		},
	}

	err = h.db.CreateChat(ctx, botID, chatID, languageCode, string(defaultState), reminder)
	if err != nil {
		logDispatcher("getChat.createNew", "db CreateChat failed", log.Err(err), log.BotID(botID), log.ChatID(chatID), "update", update)
		return nil, domain.ErrInternal
	}

	chat = &domain.Chat{
		BotID:        botID,
		ChatID:       chatID,
		State:        string(defaultState),
		LanguageCode: languageCode,
		Reminder:     reminder,
	}

	return chat, nil
}
