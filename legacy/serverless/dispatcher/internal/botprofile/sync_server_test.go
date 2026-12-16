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
	"slices"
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

func newFakeBot(t *testing.T) (*fakeTelegram, *bot.Bot) {
	t.Helper()
	fake := &fakeTelegram{commands: map[string][]models.BotCommand{}}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)

	b, err := bot.New("123:test", bot.WithServerURL(srv.URL), bot.WithSkipGetMe())
	if err != nil {
		t.Fatal(err)
	}
	return fake, b
}

func hasCommand(cmds []models.BotCommand, name string) bool {
	return slices.ContainsFunc(cmds, func(c models.BotCommand) bool { return c.Command == name })
}

func TestSyncAgainstFakeTelegram(t *testing.T) {
	fake, b := newFakeBot(t)

	if err := Sync(context.Background(), b, 42); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	for _, scope := range []string{"default", "chat"} {
		if !hasCommand(fake.commands[scope], "calendar") {
			t.Fatalf("%s scope commands missing /calendar: %+v", scope, fake.commands[scope])
		}
	}
	if fake.name != "Kazan Prayer Times" {
		t.Fatalf("name = %q", fake.name)
	}

	// Commands must be synced before the rate-limited cosmetic fields.
	setCommands, getName := slices.Index(fake.calls, "setMyCommands"), slices.Index(fake.calls, "getMyName")
	if setCommands < 0 || getName < 0 || setCommands > getName {
		t.Fatalf("expected commands before name, calls: %v", fake.calls)
	}

	// Second run is a no-op for setters.
	fake.calls = nil
	if err := Sync(context.Background(), b, 42); err != nil {
		t.Fatalf("second Sync: %v", err)
	}
	if i := slices.IndexFunc(fake.calls, func(c string) bool { return strings.HasPrefix(c, "set") }); i >= 0 {
		t.Fatalf("unexpected %s on idempotent re-run: %v", fake.calls[i], fake.calls)
	}
}

func TestFakeTelegramRejectsEmptyMultipart(t *testing.T) {
	// Guards the fake itself: the old call shape must reproduce the CI failure.
	_, b := newFakeBot(t)
	_, err := b.GetMyName(context.Background(), &bot.GetMyNameParams{})
	if err == nil || !strings.Contains(err.Error(), "unexpected end of JSON input") {
		t.Fatalf("expected empty-body decode error for zero-part multipart, got %v", err)
	}
	if _, err := b.GetMyName(context.Background(), nil); err != nil {
		t.Fatalf("nil params must work: %v", err)
	}
}
