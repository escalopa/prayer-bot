package handler

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/escalopa/prayer-bot/domain"
	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

type (
	contextBotIDKey struct{}
	contextChatKey  struct{}
)

func setContextBotID(ctx context.Context, botID int64) context.Context {
	return context.WithValue(ctx, contextBotIDKey{}, botID)
}

func getContextBotID(ctx context.Context) int64 {
	botID, _ := ctx.Value(contextBotIDKey{}).(int64)
	return botID
}

func setContextChat(ctx context.Context, chat *domain.Chat) context.Context {
	return context.WithValue(ctx, contextChatKey{}, chat)
}

func getContextChat(ctx context.Context) *domain.Chat {
	chat, _ := ctx.Value(contextChatKey{}).(*domain.Chat)
	return chat
}

// formatPrayerDay formats the domain.PrayerDay into a string.
func (h *Handler) formatPrayerDay(botID int64, date *domain.PrayerDay, languageCode string) string {
	loc := h.cfg[botID].Location.V()
	text := h.lp.GetText(languageCode)
	return fmt.Sprintf(prayerText,
		text.Weekday[int(date.Date.Weekday())], date.Date.Format(prayerDayFormat),
		text.Prayer[int(domain.PrayerIDFajr)], date.Fajr.In(loc).Format(prayerTimeFormat),
		text.Prayer[int(domain.PrayerIDShuruq)], date.Shuruq.In(loc).Format(prayerTimeFormat),
		text.Prayer[int(domain.PrayerIDDhuhr)], date.Dhuhr.In(loc).Format(prayerTimeFormat),
		text.Prayer[int(domain.PrayerIDAsr)], date.Asr.In(loc).Format(prayerTimeFormat),
		text.Prayer[int(domain.PrayerIDMaghrib)], date.Maghrib.In(loc).Format(prayerTimeFormat),
		text.Prayer[int(domain.PrayerIDIsha)], date.Isha.In(loc).Format(prayerTimeFormat),
	)
}

// now returns the current time with seconds and nanoseconds set to 0
func (h *Handler) now(botID int64) time.Time {
	return time.Now().In(h.cfg[botID].Location.V()).Truncate(time.Minute)
}

func (h *Handler) nowDateUTC(botID int64) time.Time {
	now := h.now(botID)
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
}

// daysInMonth returns the number of days in a month.
func daysInMonth(month time.Month, year int) int {
	// month is incremented by 1 and day is 0 because we want the last day of the month.
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// layoutRowsInfo calculates number of rows needed to display input count and number of empty cells in the last row.
func layoutRowsInfo(totalItems, itemsPerRow int) (filled int, empty int) {
	if totalItems%itemsPerRow == 0 {
		return totalItems / itemsPerRow, 0
	}
	empty = itemsPerRow - (totalItems % itemsPerRow)
	filled = (totalItems / itemsPerRow) + 1
	return
}

// parseAdjustment parses the adjustment string and returns the time duration.
func parseAdjustment(adj string) time.Duration {
	if strings.HasSuffix(adj, "m") {
		val, _ := strconv.Atoi(strings.TrimSuffix(adj, "m"))
		return time.Duration(val) * time.Minute
	}
	if strings.HasSuffix(adj, "h") {
		val, _ := strconv.Atoi(strings.TrimSuffix(adj, "h"))
		return time.Duration(val) * time.Hour
	}
	return 0
}

// isChatGroup checks if the chat is a group or supergroup.
func isChatGroup(chatID int64) bool {
	return chatID < 0
}

func markdownMessage(chatID int64, text string) *bot.SendMessageParams {
	return &bot.SendMessageParams{
		ChatID:    chatID,
		Text:      text,
		ParseMode: models.ParseModeMarkdown,
	}
}

func markdownMessageWithMarkup(chatID int64, text string, replyMarkup models.ReplyMarkup) *bot.SendMessageParams {
	params := markdownMessage(chatID, text)
	params.ReplyMarkup = replyMarkup
	return params
}

func markdownEditMessage(chatID int64, messageID int, text string) *bot.EditMessageTextParams {
	return &bot.EditMessageTextParams{
		ChatID:    chatID,
		MessageID: messageID,
		Text:      text,
		ParseMode: models.ParseModeMarkdown,
	}
}

func markdownEditMessageWithMarkup(chatID int64, messageID int, text string, replyMarkup models.ReplyMarkup) *bot.EditMessageTextParams {
	params := markdownEditMessage(chatID, messageID, text)
	params.ReplyMarkup = replyMarkup
	return params
}

// googleCalendarSubscribeURL builds Google Calendar's add-by-URL link. Google's
// cid parameter only fetches feeds given with the webcal:// scheme; an https://
// value is accepted but its events never load.
func googleCalendarSubscribeURL(feedURL string) string {
	webcal := "webcal://" + strings.TrimPrefix(strings.TrimPrefix(feedURL, "https://"), "http://")
	return "https://calendar.google.com/calendar/r?cid=" + url.QueryEscape(webcal)
}
