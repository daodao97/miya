package nsui

import (
	"testing"
	"time"

	"miya/internal/bot"
	"miya/internal/chat/model"
	"miya/internal/prefs"
	"miya/internal/translate"
)

type mainSyncHost struct {
	*fakeHost
	bots        []bot.View
	detail      bot.Detail
	openedBotID string
	translated  string
}

func (h *mainSyncHost) BotViews() []bot.View { return h.bots }
func (h *mainSyncHost) BotDetail(id string) (bot.Detail, error) {
	return h.detail, nil
}
func (h *mainSyncHost) OpenBot(id string, _ bool) error {
	h.openedBotID = id
	return nil
}
func (h *mainSyncHost) Translate(r translate.Request) (string, error) {
	if h.translated != "" {
		return h.translated, nil
	}
	return "翻译: " + r.Text, nil
}

func TestDesktopSyncFeaturesBotsSettingsTranslateAndOpenUI(t *testing.T) {
	t.Setenv("MIYA_DIR", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	prefs.SaveMessageFontSize(13)

	openUIReply := "Summary:\n\n```openui\n$n = 1\nroot = Card([Title(\"Synced Card\"), Text(\"Val \" + $n), Button(\"Inc\", @Set($n, $n + 1))])\n```"
	h := &mainSyncHost{
		fakeHost: newFakeHost(model.Thread{
			ID:            1,
			Title:         "Synced",
			HistoryLoaded: true,
			Messages: []model.Message{
				{ID: 1, Role: "user", Content: "Hi"},
				{ID: 2, Role: "assistant", Status: "completed", Content: openUIReply},
			},
		}),
		bots: []bot.View{{ID: "b1", Name: "Ops Assistant", Agent: model.AgentCodex, Purpose: "Monitors releases", HomePath: "/tmp/bot-ops"}},
		detail: bot.Detail{
			Bot:  bot.View{ID: "b1", Name: "Ops Assistant", Agent: model.AgentCodex, HomePath: "/tmp/bot-ops"},
			Soul: "# Ops Soul",
		},
	}
	app := startDesktop(t, h)

	// 1. OpenUI renders natively and updates $n reactively.
	if !app.Exists("text:Synced Card") || !app.Exists("text:Val 1") {
		t.Fatalf("OpenUI did not render in desktop chat: %v", app.Texts())
	}
	app.Press("label:Inc")
	app.Settle()
	if !app.Exists("text:Val 2") {
		t.Fatalf("OpenUI reactive update failed: %v", app.Texts())
	}

	// 2. Reply translation invokes Host.Translate and renders translated panel.
	app.Press("id:translate")
	app.WaitUntil(time.Second, func() bool { return app.Exists("id:translation-2") })

	// 3. Bots page lists new Bot workspace views and opens Bot detail.
	app.Press("id:open-bots")
	app.Settle()
	if !app.Exists("text:Ops Assistant") {
		t.Fatalf("Bots page missing bot: %v", app.Texts())
	}
	app.Press("id:bot-profile-b1")
	app.WaitUntil(time.Second, func() bool { return app.Exists("id:bot-soul") })

	// 4. Settings exposes Message font size, Extensions, and Usage statistics.
	prefs.SaveMessageFontSize(15)
	if got := prefs.LoadMessageFontSize(); got != 15 {
		t.Fatalf("LoadMessageFontSize = %v, want 15", got)
	}
	settingsApp, _ := startSettings(t, h.fakeHost, true)
	if !settingsApp.Exists("id:message-font-size") {
		t.Fatalf("Settings missing message-font-size control")
	}
	settingsApp.Press("id:settings-nav-extensions")
	settingsApp.Settle()
	if !settingsApp.Exists("text:MCP servers") {
		t.Fatalf("Extensions settings tab missing MCP servers: %v", settingsApp.Texts())
	}
	settingsApp.Press("id:settings-nav-usage")
	settingsApp.Settle()
	if !settingsApp.Exists("text:Usage statistics") {
		t.Fatalf("Usage settings tab missing Usage statistics: %v", settingsApp.Texts())
	}
}
