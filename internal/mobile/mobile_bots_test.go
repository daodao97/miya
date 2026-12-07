package mobile

import (
	"encoding/json"
	"testing"

	"miya/internal/bot"
	"miya/internal/chat/model"
	phoneproto "miya/internal/phone/protocol"
)

func TestMobileBotsReceiveAndThreadLookup(t *testing.T) {
	app := &App{
		State: phoneproto.State{
			BotsSupported: true,
			Projects: []model.ProjectSnapshot{
				{Name: "repo-a", Path: "/tmp/repo-a"},
			},
			Bots: []bot.View{
				{ID: "bot_1", Name: "Scout", HomePath: "/tmp/bots/scout", HomeServerID: "srv-1"},
			},
			BotThreads: map[string][]model.Thread{
				"/tmp/bots/scout": {{ID: 42, ServerID: "srv-1", Title: "Daily triage"}},
			},
		},
	}

	// Bot threads are discoverable through find() and allPhoneProjects() without entering State.Projects.
	th, snap := app.find(42)
	if th.ID != 42 || snap.Path != "/tmp/bots/scout" {
		t.Fatalf("find(42) = (%+v, %+v)", th, snap)
	}
	if len(app.State.Projects) != 1 {
		t.Fatalf("State.Projects len = %d, want 1", len(app.State.Projects))
	}

	// ReceiveBots populates detail editor fields cleanly.
	app.Bots.PendingID = "req-1"
	payload, _ := json.Marshal(phoneproto.BotReply{
		RequestID: "req-1",
		Action:    "detail",
		Detail: &bot.Detail{
			Bot:    bot.View{ID: "bot_1", Name: "Scout", Agent: "claude-code", CanUndoMem: true},
			Soul:   "# Scout\n",
			Memory: "# Memory\n",
		},
	})
	app.ReceiveBots(payload, "")
	if app.Bots.Detail == nil || app.Bots.SoulText != "# Scout\n" || app.Bots.MemoryText != "# Memory\n" {
		t.Fatalf("unexpected mobile bot detail state: %+v", app.Bots)
	}
}
