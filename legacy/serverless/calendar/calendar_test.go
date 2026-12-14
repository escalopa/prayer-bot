package function

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// These paths are rejected before the handler (config + DB) is initialized,
// so they run without APP_CONFIG or DATABASE_URL.
func TestCalendarHTTPRejectsWrongMethod(t *testing.T) {
	rec := httptest.NewRecorder()
	CalendarHTTP(rec, httptest.NewRequest(http.MethodPost, "/prayer-times.ics?bot=1", nil))

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
	if allow := rec.Header().Get("Allow"); allow != "GET, HEAD" {
		t.Fatalf("Allow = %q", allow)
	}
}

func TestCalendarHTTPRejectsInvalidQuery(t *testing.T) {
	for _, target := range []string{
		"/prayer-times.ics",
		"/prayer-times.ics?bot=abc",
		"/prayer-times.ics?bot=1&days=1000",
		"/prayer-times.ics?bot=1&dhuhr=noon",
		"/prayer-times.ics?bot=1&token=not-a-token",
	} {
		rec := httptest.NewRecorder()
		CalendarHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", target, rec.Code)
		}
	}
}
