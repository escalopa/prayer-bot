package botprofile

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

// fakeTelegram mimics the Bot API closely enough for Sync. Like the real API,
// it answers a multipart request that has no parts with an empty body.
type fakeTelegram struct {
	mu       sync.Mutex
	calls    []string
	commands map[string][]models.BotCommand // keyed by scope type
	name     string
	short    string
	desc     string
}

func (f *fakeTelegram) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	fields, emptyMultipart := readForm(r)

	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, method)

	if emptyMultipart {
		return // Telegram replies 200 with an empty body
	}

	scopeType := "default"
	if raw := fields["scope"]; raw != "" {
		var scope struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal([]byte(raw), &scope)
		scopeType = scope.Type
	}

	var result any = true
	switch method {
	case "getMe":
		result = models.User{ID: 1, IsBot: true, Username: "kazan_prayer_bot"}
	case "getMyName":
		result = models.BotName{Name: f.name}
	case "setMyName":
		f.name = fields["name"]
	case "getMyShortDescription":
		result = models.BotShortDescription{ShortDescription: f.short}
	case "setMyShortDescription":
		f.short = fields["short_description"]
	case "getMyDescription":
		result = models.BotDescription{Description: f.desc}
	case "setMyDescription":
		f.desc = fields["description"]
	case "getMyCommands":
		result = f.commands[scopeType]
		if result == nil {
			result = []models.BotCommand{}
		}
	case "setMyCommands":
		var cmds []models.BotCommand
		_ = json.Unmarshal([]byte(fields["commands"]), &cmds)
		f.commands[scopeType] = cmds
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
}

// readForm returns the multipart fields of the request. emptyMultipart is true
// when the body is a multipart form with zero parts (as opposed to no body).
func readForm(r *http.Request) (fields map[string]string, emptyMultipart bool) {
	fields = map[string]string{}
	data, _ := io.ReadAll(r.Body)
	if len(data) == 0 {
		return fields, false
	}
	_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return fields, false
	}
	mr := multipart.NewReader(bytes.NewReader(data), params["boundary"])
	for {
		p, err := mr.NextPart()
		if err != nil {
			break
		}
		v, _ := io.ReadAll(p)
		fields[p.FormName()] = string(v)
	}
	return fields, len(fields) == 0
}

func TestSyncAgainstFakeTelegram(t *testing.T) {
	fake := &fakeTelegram{commands: map[string][]models.BotCommand{}}
	srv := httptest.NewServer(fake)
	defer srv.Close()

	b, err := bot.New("123:test", bot.WithServerURL(srv.URL), bot.WithSkipGetMe())
	if err != nil {
		t.Fatal(err)
	}

	if err := Sync(context.Background(), b, 42); err != nil {
		t.Fatalf("Sync: %v", err)
	}

	hasCalendar := func(cmds []models.BotCommand) bool {
		for _, c := range cmds {
			if c.Command == "calendar" {
				return true
			}
		}
		return false
	}
	if !hasCalendar(fake.commands["default"]) {
		t.Fatalf("default scope commands missing /calendar: %+v", fake.commands["default"])
	}
	if !hasCalendar(fake.commands["chat"]) {
		t.Fatalf("owner chat commands missing /calendar: %+v", fake.commands["chat"])
	}
	if fake.name != "Kazan Prayer Times" {
		t.Fatalf("name = %q", fake.name)
	}

	// Commands must be synced before the rate-limited cosmetic fields.
	firstCommands, firstName := -1, -1
	for i, c := range fake.calls {
		if c == "setMyCommands" && firstCommands < 0 {
			firstCommands = i
		}
		if c == "getMyName" && firstName < 0 {
			firstName = i
		}
	}
	if firstCommands < 0 || firstName < 0 || firstCommands > firstName {
		t.Fatalf("expected commands before name, calls: %v", fake.calls)
	}

	// Second run is a no-op for setters.
	fake.calls = nil
	if err := Sync(context.Background(), b, 42); err != nil {
		t.Fatalf("second Sync: %v", err)
	}
	for _, c := range fake.calls {
		if strings.HasPrefix(c, "set") {
			t.Fatalf("unexpected %s on idempotent re-run: %v", c, fake.calls)
		}
	}
}

func TestFakeTelegramRejectsEmptyMultipart(t *testing.T) {
	// Guards the fake itself: the old call shape must reproduce the CI failure.
	fake := &fakeTelegram{commands: map[string][]models.BotCommand{}}
	srv := httptest.NewServer(fake)
	defer srv.Close()

	b, err := bot.New("123:test", bot.WithServerURL(srv.URL), bot.WithSkipGetMe())
	if err != nil {
		t.Fatal(err)
	}
	_, err = b.GetMyName(context.Background(), &bot.GetMyNameParams{})
	if err == nil || !strings.Contains(err.Error(), "unexpected end of JSON input") {
		t.Fatalf("expected empty-body decode error for zero-part multipart, got %v", err)
	}
	if _, err := b.GetMyName(context.Background(), nil); err != nil {
		t.Fatalf("nil params must work: %v", err)
	}
}
