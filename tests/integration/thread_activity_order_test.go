package integration

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/egoist/mygo/ui"

	claudenative "miya/internal/agent/claude/native"
	"miya/internal/appmodel"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/controller"
	projectmodel "miya/internal/project/model"
	svcproto "miya/internal/service/protocol"
	serviceserver "miya/internal/service/server"
	desktopui "miya/internal/ui"
)

func activityOrderFixture(t *testing.T, agent string) (*desktopui.App, *ui.Tester) {
	t.Helper()
	app, _ := testApp(t)
	c := app.C.(*controller.Controller)
	c.SetThreads([]model.Thread{
		{ID: 1, Agent: agent, ServerID: "old", Title: "旧对话", LastActivityAt: 100, HistoryLoaded: true},
		{ID: 2, Agent: agent, ServerID: "recent", Title: "最近对话", LastActivityAt: 200, HistoryLoaded: true},
	})
	c.SetActive(2)
	c.SetProjects([]projectmodel.Project{{Name: "其他项目", Path: "/other"}, {Name: "demo", Path: c.Cwd}})
	c.ProjectCache = map[string][]model.Thread{
		c.Cwd:    c.Threads(),
		"/other": {{ID: 3, LastActivityAt: 300}},
	}
	return app, ui.NewTester(app.SidebarView, 260, 750)
}

func TestOpeningConversationDoesNotChangeActivityOrder(t *testing.T) {
	for _, agent := range []string{appmodel.AgentCodex, appmodel.AgentClaude} {
		t.Run(agent, func(t *testing.T) {
			app, tt := activityOrderFixture(t, agent)
			c := app.C.(*controller.Controller)
			beforeProjects := append([]projectmodel.Project(nil), c.Projects()...)
			tt.Frame()
			beforeOld, _ := tt.Find("旧对话")
			beforeRecent, _ := tt.Find("最近对话")
			if beforeOld.Y <= beforeRecent.Y {
				t.Fatal("fixture must put the older conversation below the recent one")
			}
			if err := tt.Click("旧对话"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			c.RememberDraft("只是写草稿，还没发送")
			tt.Frame()
			afterOld, _ := tt.Find("旧对话")
			afterRecent, _ := tt.Find("最近对话")
			if c.Active() != 1 || c.Current().LastActivityAt != 100 {
				t.Fatalf("opening a conversation changed activity: %+v", c.Current())
			}
			if beforeOld.Y != afterOld.Y || beforeRecent.Y != afterRecent.Y || !reflect.DeepEqual(c.Projects(), beforeProjects) {
				t.Fatal("opening or drafting reordered conversations or projects")
			}
		})
	}
}

func TestServiceOpenDoesNotChangeActivityOrder(t *testing.T) {
	for _, agent := range []string{appmodel.AgentCodex, appmodel.AgentClaude} {
		t.Run(agent, func(t *testing.T) {
			app, _ := activityOrderFixture(t, agent)
			c := app.C.(*controller.Controller)
			beforeProjects := append([]projectmodel.Project(nil), c.Projects()...)
			s := serviceserver.New(c, nil)
			if _, err := s.Handle(&serviceserver.Peer{}, svcproto.Request{Op: "open", Args: json.RawMessage(`1`)}); err != nil {
				t.Fatal(err)
			}
			shown := msgfmt.DisplayedThreads(c.Threads(), true)
			if shown[0].ID != 2 || shown[1].LastActivityAt != 100 || !reflect.DeepEqual(c.Projects(), beforeProjects) {
				t.Fatal("service open changed conversation activity or project order")
			}
		})
	}
}

func TestNewConversationTurnUpdatesActivityOrder(t *testing.T) {
	app, _ := activityOrderFixture(t, appmodel.AgentCodex)
	c := app.C.(*controller.Controller)
	c.SelectThread(c.ThreadWithID(1))
	c.Handle(event("turn/started", `{"threadId":"old","turn":{"id":"new-turn"}}`))
	if c.ThreadWithID(1).LastActivityAt <= 300 || msgfmt.DisplayedThreads(c.Threads(), true)[0].ID != 1 || c.Projects()[0].Path != c.Cwd {
		t.Fatal("a real conversation turn did not update conversation and project order")
	}
}

func TestStreamingDoesNotReorderRunningThreadsAndCompletionUpdatesActivity(t *testing.T) {
	t.Run("codex", func(t *testing.T) {
		app, _ := testApp(t)
		c := app.C.(*controller.Controller)
		c.SetThreads([]model.Thread{
			{ID: 1, Agent: appmodel.AgentCodex, ServerID: "t1", TurnID: "turn-1", Title: "对话 1", Busy: true, LastActivityAt: 100, HistoryLoaded: true},
			{ID: 2, Agent: appmodel.AgentCodex, ServerID: "t2", TurnID: "turn-2", Title: "对话 2", Busy: true, LastActivityAt: 200, HistoryLoaded: true},
		})
		c.Handle(event("item/agentMessage/delta", `{"threadId":"t1","turnId":"turn-1","itemId":"i1","delta":"streaming..."}`))
		if got := c.ThreadWithID(1).LastActivityAt; got != 100 {
			t.Fatalf("streaming delta changed LastActivityAt to %d, want 100", got)
		}
		_, running, _ := app.SidebarActivityThreads()
		if len(running) != 2 || running[0].ID != 2 || running[1].ID != 1 {
			t.Fatalf("streaming reordered running threads: %+v", running)
		}

		c.Handle(event("turn/completed", `{"threadId":"t1","turn":{"id":"turn-1","status":"completed"}}`))
		done := c.ThreadWithID(1)
		if done.Busy || done.CompletedAtMs <= 200 || done.LastActivityAt != done.CompletedAtMs {
			t.Fatalf("turn completion did not update LastActivityAt: completed=%d activity=%d", done.CompletedAtMs, done.LastActivityAt)
		}
		if shown := msgfmt.DisplayedThreads(c.Threads(), true); shown[0].ID != 1 {
			t.Fatalf("completed thread did not rise to top: %+v", shown)
		}
	})

	t.Run("claude", func(t *testing.T) {
		app, _ := testApp(t)
		c := app.C.(*controller.Controller)
		c.SetThreads([]model.Thread{
			{ID: 1, Agent: appmodel.AgentClaude, ServerID: "c1", Title: "Claude 1", Busy: true, LastActivityAt: 100, HistoryLoaded: true},
			{ID: 2, Agent: appmodel.AgentClaude, ServerID: "c2", Title: "Claude 2", Busy: true, LastActivityAt: 200, HistoryLoaded: true},
		})
		c.HandleClaude(1, claudenative.Frame{
			Type:  "stream_event",
			Event: json.RawMessage(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"working"}}`),
		})
		if got := c.ThreadWithID(1).LastActivityAt; got != 100 {
			t.Fatalf("claude streaming changed LastActivityAt to %d, want 100", got)
		}
		_, running, _ := app.SidebarActivityThreads()
		if len(running) != 2 || running[0].ID != 2 || running[1].ID != 1 {
			t.Fatalf("claude streaming reordered running threads: %+v", running)
		}

		c.HandleClaude(1, claudenative.Frame{Type: "result", KeepingAlive: true, Result: "done"})
		done := c.ThreadWithID(1)
		if done.Busy || done.CompletedAtMs <= 200 || done.LastActivityAt != done.CompletedAtMs {
			t.Fatalf("claude completion did not update LastActivityAt: completed=%d activity=%d", done.CompletedAtMs, done.LastActivityAt)
		}
		completedActivity := done.LastActivityAt
		// A keepalive process exiting later while idle must not bump LastActivityAt again.
		c.Update(1, func(th *model.Thread) { th.LastActivityAt = completedActivity - 5000 })
		c.FinishClaude(1, c.Cwd, nil)
		if got := c.ThreadWithID(1).LastActivityAt; got != completedActivity-5000 {
			t.Fatalf("idle keepalive FinishClaude bumped LastActivityAt to %d, want %d", got, completedActivity-5000)
		}
	})
}
