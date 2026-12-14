package function

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"sync"

	// funcframework is linked so the Cloud Functions Go buildpack can start
	// this package; the function itself is registered in init.
	_ "github.com/GoogleCloudPlatform/functions-framework-go/funcframework"
	"github.com/GoogleCloudPlatform/functions-framework-go/functions"
	"github.com/escalopa/prayer-bot/calendar/internal/handler"
	"github.com/escalopa/prayer-bot/calendar/internal/service"
	"github.com/escalopa/prayer-bot/config"
	"github.com/escalopa/prayer-bot/domain"
	"github.com/escalopa/prayer-bot/log"
)

const (
	// publicCacheControl lets clients and caches reuse a legacy (token-less)
	// feed for an hour: it is static, public schedule data.
	publicCacheControl = "public, max-age=3600"
	// privateCacheControl applies to per-chat token feeds: they reflect the
	// chat's current /settime values and must not be shared by caches.
	privateCacheControl = "private, max-age=600"
)

func init() {
	functions.HTTP("CalendarHTTP", CalendarHTTP)
}

var (
	calendarOnce sync.Once
	calendarH    *handler.Handler
	calendarErr  error
)

func getCalendarHandler(ctx context.Context) (*handler.Handler, error) {
	calendarOnce.Do(func() {
		botConfig, err := config.Load()
		if err != nil {
			calendarErr = err
			return
		}

		// The pool outlives this request, so it must not use the request
		// context (which is cancelled once the response is written).
		db, err := service.NewDB(context.WithoutCancel(ctx))
		if err != nil {
			calendarErr = err
			return
		}

		calendarH, calendarErr = handler.New(botConfig, db)
	})

	return calendarH, calendarErr
}

// CalendarHTTP serves a read-only iCalendar feed of a city bot's prayer
// schedule. Calendar clients fetch subscriptions anonymously, so access is by
// link: /calendar links carry a private per-chat token (a bearer credential,
// never logged by this code) that selects the chat's current fixed times and
// language. No chat or user ID appears in the request.
func CalendarHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}

	q, err := domain.ParseCalendarQuery(r.URL.Query())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	h, err := getCalendarHandler(r.Context())
	if err != nil {
		log.Error("calendar.gcp.initHandler: failed",
			log.Op("initHandler"), log.Err(err))
		http.Error(w, "init handler", http.StatusInternalServerError)
		return
	}

	body, err := h.Handle(r.Context(), q)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		http.Error(w, "calendar not found", http.StatusNotFound)
		return
	case err != nil:
		http.Error(w, "render calendar", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	w.Header().Set("Content-Disposition", `inline; filename="prayer-times.ics"`)
	if q.Token != "" {
		w.Header().Set("Cache-Control", privateCacheControl)
	} else {
		w.Header().Set("Cache-Control", publicCacheControl)
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write(body)
	}
}
