package handler

import "github.com/escalopa/prayer-bot/log"

func logCalendar(op, detail string, args ...any) {
	log.Error("calendar.handler."+op+": "+detail,
		append([]any{log.Op(op)}, args...)...)
}
