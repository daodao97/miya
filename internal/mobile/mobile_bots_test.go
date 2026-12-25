package mobile

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/agent/profile"
	"miya/internal/bot"
	"miya/internal/chat/model"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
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

func TestBotChatSharesSessionHeader(t *testing.T) {
	m := composerApp(t)
	m.State.Projects[0].Threads[0].Title = "Project chat"
	b := bot.View{ID: "scout", Name: "Release notes and announcements", Agent: model.AgentClaude, HomePath: "/scout", HomeServerID: "chat", ProfileID: "work"}
	m.State.Bots = []bot.View{b}
	m.State.BotThreads = map[string][]model.Thread{
		b.HomePath: {{ID: 2, ServerID: b.HomeServerID, Agent: b.Agent, ProfileID: b.ProfileID}},
	}
	m.State.Profiles = []profile.View{{ID: b.ProfileID, Name: "Work", Agent: b.Agent, Enabled: true, Usable: true}}
	tt := ui.NewTester(m.ViewRoot, 320, 750)
	defer tt.Close()
	tt.SetPreferences(ui.Preferences{TextScale: 1.6})
	tt.Advance(time.Second)
	find := func(label string) ui.Rect {
		t.Helper()
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("missing %q in %q", label, tt.Texts())
		}
		return r
	}
	title, subtitle := find("Project chat"), find("Claude Code · P")
	checkPosition := func(label string, want ui.Rect) {
		t.Helper()
		got := find(label)
		// Different glyphs can change line height by a fraction of a point.
		dy := got.Center().Y - want.Center().Y
		if got.X != want.X || got.W != want.W || dy < -1 || dy > 1 {
			t.Fatalf("%q in bot header %v does not align with session header %v", label, got, want)
		}
	}
	checkHeader := func(label string) {
		t.Helper()
		m.Refresh()
		tt.Advance(time.Second)
		checkPosition(b.Name, title)
		checkPosition(label, subtitle)
	}
	m.openBotChat(b, false)
	checkHeader("Claude Code · Work")
	saveVoiceSnapshot(t, tt, "bot-header-compact")
	m.State.Profiles = nil
	checkHeader("Claude Code")
	m.State.Bots[0].Paused = true
	checkHeader(tr("Paused"))
	m.Connected = false
	checkHeader(tr("Disconnected"))
}

func TestBotChatSwitchesComposerWithSameModel(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			m := composerApp(t)
			project := m.Viewer.Current()
			group := bot.View{ID: "room", Name: "Release team", HomePath: "/team", Agent: project.Agent, HomeServerID: "chat", Members: []string{"scout"}}
			m.State.BotsSupported = true
			m.State.Bots = []bot.View{group, {ID: "scout", Name: "Scout", Agent: project.Agent, HomePath: "/scout", Purpose: "Review release notes"}}
			m.State.Collaboration = &model.CollaborationStatus{Version: 1, BotGroups: true}
			chat := model.Thread{ID: 2, ServerID: group.HomeServerID, Agent: project.Agent, Title: "An old thread title", HistoryLoaded: true, Busy: true}
			worker := model.Thread{ID: 3, ServerID: "worker", Agent: project.Agent, ExecutionID: "task-1", Title: "Review notes", HistoryLoaded: true}
			m.State.BotThreads = map[string][]model.Thread{group.HomePath: {chat, worker}}
			tt := ui.NewTester(m.ViewRoot, 390, 844)
			defer tt.Close()
			tt.SetDark(theme == "dark")
			tt.Advance(time.Second)
			click := func(label string) {
				t.Helper()
				if err := tt.Click(label); err != nil {
					t.Fatal(err, tt.Texts())
				}
				tt.Advance(time.Second)
			}
			checkTools := func(im bool) {
				t.Helper()
				_, mentions := tt.Find(tr("Mention assistant"))
				_, effort := tt.Find(tr("Reasoning effort"))
				if mentions != im || effort == im || (m.View.IMName() != "") != im {
					t.Fatalf("wrong controls, want IM=%t, got %v", im, tt.Texts())
				}
			}
			checkTools(false)
			click(tr("Open sidebar"))
			click(group.Name)
			m.ShowThread(chat)
			tt.Advance(time.Second)
			if m.Open != chat.ID || !tt.HasText(group.Name) || tt.HasText(chat.Title) {
				t.Fatal(m.Open, tt.Texts())
			}
			checkTools(true)
			click(tr("Mention assistant"))
			if m.FileRefs != nil || tt.HasText(tr("Referenced conversation")) {
				t.Fatal("the assistant button searched project files or history")
			}
			click("@Scout")
			if m.Draft != "@Scout " {
				t.Fatal("wrong mention", m.Draft)
			}
			if _, ok := tt.Find(tr("Steer now")); ok {
				t.Fatal("group requests must queue")
			}
			m.State.TurnControls = true
			chat.Queue = []model.QueuedMessage{{ID: 1, SendRequest: model.SendRequest{Text: "Check notes"}}, {ID: 2, SendRequest: model.SendRequest{Text: "Report"}}}
			m.ShowThread(chat)
			tt.Advance(time.Second)
			if _, ok := tt.Find(tr("Steer queued message now")); ok || tt.HasText(tr("Split turns")) || !tt.HasText("One per turn") {
				t.Fatal("group messages must stay in separate turns", tt.Texts())
			}
			chat.Queue = nil
			chat.Busy = false
			m.ShowThread(chat)
			tt.Advance(time.Second)
			if !tt.HasText(group.Name) || !tt.HasText("@Scout") {
				t.Fatal("missing empty group welcome", tt.Texts())
			}
			click(tr("Model settings"))
			saveVoiceSnapshot(t, tt, "im-tools-phone-"+theme)
			click(tr("Reasoning effort"))
			if m.compose != composeEffort {
				t.Fatal("effort slider unreachable")
			}
			for _, th := range []model.Thread{worker, project} {
				m.OpenThread(th)
				m.ShowThread(th)
				tt.Advance(time.Second)
				checkTools(false)
				if th.ID == worker.ID && (m.ComposerProject() != group.HomePath || !tt.HasText(worker.Title)) {
					t.Fatal(m.ComposerProject(), tt.Texts())
				}
			}
		})
	}
}

func TestBotFirstReceiptKeepsChatUntilSidebarSync(t *testing.T) {
	m := composerApp(t)
	b := bot.View{ID: "scout", Name: "Scout", Agent: "claude-code", HomePath: "/scout", Policy: "on-request"}
	m.State.Bots = []bot.View{b}
	m.openBotChat(b, false)
	m.BeginSend(remote.Request{Agent: b.Agent, Project: b.HomePath, Text: "Review this"}, nil)
	m.Sent(42, "")
	if m.Open != 42 || m.ComposerProject() != b.HomePath || m.botComposer().id != b.ID {
		t.Fatalf("ack switched away from bot to %s", m.ComposerProject())
	}
	thread := model.Thread{ID: 42, ServerID: "session", Agent: b.Agent, ProfileID: "bot-profile"}
	m.ShowThread(thread)
	// On restart, the desktop reassigned the old numeric ID to a project
	// with a different profile and the same backend session ID.
	state := m.State
	state.Projects[0].Threads = []model.Thread{{ID: 42, ServerID: thread.ServerID, Agent: b.Agent, ProfileID: "other-profile"}}
	thread.ID = 89
	state.BotThreads = map[string][]model.Thread{b.HomePath: {thread}}
	m.ApplyPhoneState(state)
	if m.Open != thread.ID || m.ComposerProject() != b.HomePath {
		t.Fatalf("wrong bot on reconnect: %d %s", m.Open, m.ComposerProject())
	}
}

func TestBotDraftSwitchUpdatesWelcome(t *testing.T) {
	m := composerApp(t)
	m.State.BotsSupported = true
	scout := bot.View{ID: "scout", Name: "Scout", Agent: "claude-code", HomePath: "/scout", Purpose: "Review release notes"}
	room := bot.View{ID: "room", Name: "Release team", Agent: "claude-code", HomePath: "/team", Members: []string{scout.ID}}
	m.State.Bots = []bot.View{room, scout}
	m.openBotChat(room, false)
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	defer tt.Close()
	tt.Advance(time.Second)
	if !tt.HasText("@Scout") {
		t.Fatal(tt.Texts())
	}
	m.openBotChat(scout, false)
	tt.Advance(time.Second)
	if !tt.HasText(scout.Purpose) || tt.HasText("@Scout") || m.View.IMName() != scout.Name {
		t.Fatal(tt.Texts())
	}
}
