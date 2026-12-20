package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func withNotifConfig(t *testing.T, channels ...NotifChannel) {
	t.Helper()
	old := notifConfigPath
	notifConfigPath = filepath.Join(t.TempDir(), "notifications.json")
	t.Cleanup(func() { notifConfigPath = old })
	cfg := loadNotifConfig()
	cfg.Channels = channels
	if err := saveNotifConfig(cfg); err != nil { t.Fatal(err) }
}

const (
	tgToken      = "1234567890:AAFsecretsecretsecretsecretsecret"
	discordHook  = "https://discord.com/api/webhooks/123456/very-secret-token"
	gotifyToken  = "AxSecretGotifyToken"
)

func testChannels() []NotifChannel {
	return []NotifChannel{
		{ID: "tg", Type: "telegram", Name: "TG", BotToken: tgToken, ChatID: "-100", Enabled: true},
		{ID: "dc", Type: "discord", Name: "DC", Target: discordHook, Enabled: true},
		{ID: "go", Type: "gotify", Name: "GO", Target: "https://gotify.example.com", APIToken: gotifyToken, Enabled: true},
	}
}

func TestNotifChannelsResponsesHideSecrets(t *testing.T) {
	withNotifConfig(t, testChannels()...)
	s := &Server{}
	for _, url := range []string{"/api/notifications/channels", "/api/notifications/channels/tg", "/api/notifications/channels/dc", "/api/notifications/channels/go"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, url, nil)
		if strings.HasSuffix(url, "channels") { s.handleNotifChannels(rec, req) } else { s.handleNotifChannelItem(rec, req) }
		body := rec.Body.String()
		for _, secret := range []string{tgToken, "very-secret-token", gotifyToken} {
			if strings.Contains(body, secret) { t.Fatalf("%s ujawnia sekret %q: %s", url, secret, body) }
		}
		if rec.Code != http.StatusOK { t.Fatalf("%s: %d %s", url, rec.Code, body) }
	}
	// Niesekretne dane zostają czytelne.
	rec := httptest.NewRecorder()
	s.handleNotifChannels(rec, httptest.NewRequest(http.MethodGet, "/api/notifications/channels", nil))
	var list []NotifChannel
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if list[0].ChatID != "-100" || !strings.HasPrefix(list[1].Target, "https://discord.com/") || list[2].Target != "https://gotify.example.com" {
		t.Fatalf("zamaskowano za dużo: %+v", list)
	}
}

func TestNotifChannelToggleKeepsSecrets(t *testing.T) {
	withNotifConfig(t, testChannels()...)
	s := &Server{}
	// Przeglądarka dostaje zamaskowany kanał i odsyła go z enabled=false (jak przełącznik w UI).
	for _, id := range []string{"tg", "dc", "go"} {
		rec := httptest.NewRecorder()
		s.handleNotifChannelItem(rec, httptest.NewRequest(http.MethodGet, "/api/notifications/channels/"+id, nil))
		var ch map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &ch)
		ch["enabled"] = false
		body, _ := json.Marshal(ch)
		rec = httptest.NewRecorder()
		s.handleNotifChannelItem(rec, httptest.NewRequest(http.MethodPut, "/api/notifications/channels/"+id, strings.NewReader(string(body))))
		if rec.Code != http.StatusOK { t.Fatalf("PUT %s: %d %s", id, rec.Code, rec.Body.String()) }
	}
	got := loadNotifConfig().Channels
	if got[0].BotToken != tgToken || got[1].Target != discordHook || got[2].APIToken != gotifyToken {
		t.Fatalf("przełączenie skasowało sekrety: %+v", got)
	}
	if got[0].Enabled || got[1].Enabled || got[2].Enabled { t.Fatal("enabled nie został zapisany") }

	// Wpisanie nowego tokenu go zmienia.
	rec := httptest.NewRecorder()
	s.handleNotifChannelItem(rec, httptest.NewRequest(http.MethodPut, "/api/notifications/channels/tg",
		strings.NewReader(`{"type":"telegram","name":"TG","bot_token":"999:NEW","chat_id":"-100","enabled":true}`)))
	if loadNotifConfig().Channels[0].BotToken != "999:NEW" { t.Fatal("nowy token nie został zapisany") }
}
