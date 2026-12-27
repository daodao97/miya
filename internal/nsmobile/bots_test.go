package nsmobile

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"miya/internal/bot"
	"miya/internal/chat/model"
	"miya/internal/nswidgets"
	phoneproto "miya/internal/phone/protocol"
)

func TestMobileBotsSheetAndOpenUIRendering(t *testing.T) {
	m := NewMobileApp()
	m.Loaded = true
	m.Link = "desktop-1"
	m.Connected = true
	m.State = phoneproto.State{
		BotsSupported: true,
		Bots: []bot.View{
			{ID: "b1", Name: "Release Bot", Agent: model.AgentCodex, Purpose: "Tracks CI", HomePath: "/bots/release"},
		},
		BotThreads: map[string][]model.Thread{
			"/bots/release": {{
				ID:            42,
				Title:         "Release Check",
				Agent:         model.AgentCodex,
				HistoryLoaded: true,
				Messages: []model.Message{
					{ID: 1, Role: "user", Content: "Status?"},
					{ID: 2, Role: "assistant", Status: "completed", Content: "```openui\nroot = Card([Title(\"Phone OpenUI\"), Badge(\"OK\", \"success\")])\n```"},
				},
			}},
		},
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetTheme(nswidgets.Theme())
		return m.Render(cx)
	}, nsgotest.Size(390, 844), nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone}))

	// Open mobile Bots page and verify bot entry renders.
	app.Post(func() { m.pages.Open("bots") })
	app.Settle()
	if !app.Exists("id:mobile-bot-b1") || !app.Exists("text:Release Bot") {
		t.Fatalf("mobile bots page missing Release Bot: %v", app.Texts())
	}

	// Tap bot to open its thread and verify native OpenUI renders on phone.
	app.Press("id:mobile-bot-b1")
	app.Settle()
	if m.Open != 42 {
		t.Fatalf("Open thread = %d, want 42", m.Open)
	}
	if !app.Exists("text:Phone OpenUI") || !app.Exists("text:OK") {
		t.Fatalf("mobile OpenUI card did not render: %v", app.Texts())
	}
}
