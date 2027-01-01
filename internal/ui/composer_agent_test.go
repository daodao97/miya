package desktopui

import (
	"encoding/json"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"miya/internal/agent/catalog"
	"miya/internal/bot"
	"miya/internal/chat/model"
	"miya/internal/controller"
	"miya/internal/interaction"
	svcproto "miya/internal/service/protocol"
)

func TestBotComposerModelCommandAndMentions(t *testing.T) {
	app, view := motionApp(t)
	defer view.Close()
	cc := app.C.(*controller.Controller)
	cc.ApplyState(svcproto.State{
		Cwd: "/team", Ready: true,
		Bots: []bot.View{
			{ID: "team", Name: "Studio", HomePath: "/team", Members: []string{"lucy"}},
			{ID: "lucy", Name: "Lucy", HomePath: "/lucy", Agent: model.AgentCodex},
			{ID: "other", Name: "Other", HomePath: "/other", Agent: model.AgentCodex},
		},
		Collaboration: &model.CollaborationStatus{Version: 1, BotGroups: true},
		AgentAccounts: map[string]bool{model.AgentCodex: true},
		Models:        []svcproto.LegacyModel{{Model: "one"}, {Model: "two"}},
		Model:         "one",
	})
	app.Refresh()
	view.Advance(time.Second)
	cc.RememberDraft("/model")
	app.SendDraft(false)
	view.Advance(time.Second)
	if !app.modelOpen || !view.HasText("two") {
		t.Fatalf("model picker not available via /model: %q", view.Texts())
	}
	if err := view.Click("two"); err != nil {
		t.Fatal(err)
	}
	view.Advance(time.Second)
	if app.modelOpen || cc.Model() != "two" {
		t.Fatalf("model picker did not apply and dismiss: %q", view.Texts())
	}
	cc.RememberDraft("请帮忙检查")
	view.Advance(time.Second)
	app.Complete.Input.Doc.SetSelection(1, 1)
	if err := view.Click(tr("Mention assistant")); err != nil {
		t.Fatal(err)
	}
	view.Advance(time.Second)
	if choices := app.Complete.Choices; len(choices) != 1 || choices[0].BotID != "lucy" {
		t.Fatalf("expected only the group member, got %+v", choices)
	}
	if err := view.Click("@Lucy"); err != nil {
		t.Fatal(err)
	}
	view.Advance(time.Second)
	if cc.Draft() != "请 @Lucy 帮忙检查" {
		t.Fatalf("mention did not preserve text around caret: %q", cc.Draft())
	}
}

func TestGroupQueueAndDelegatedTranscript(t *testing.T) {
	app, view := motionApp(t)
	defer view.Close()
	app.Sidebar = false // Find the title in the header, not the sidebar.
	cc := app.C.(*controller.Controller)
	cc.ApplyState(svcproto.State{
		Cwd: "/team", Ready: true, TurnControls: true,
		Bots:          []bot.View{{ID: "team", Name: "Studio", HomePath: "/team", Members: []string{"lucy"}}},
		AgentAccounts: map[string]bool{model.AgentCodex: true},
		Threads: []model.Thread{
			{ID: 1, Agent: model.AgentCodex, Busy: true, Queue: []model.QueuedMessage{
				{ID: 1, SendRequest: model.SendRequest{Text: "@Lucy First"}},
				{ID: 2, SendRequest: model.SendRequest{Text: "Second"}},
			}},
			{ID: 2, Agent: model.AgentCodex, ExecutionID: "task-review", Title: "Review draft"},
		},
	})
	cc.SetActive(1)
	app.Refresh()
	view.Advance(time.Second)
	if !view.HasText("2 queued · One per turn") || view.HasText("Steer now") || view.HasText("Combine") || view.HasText("Split turns") {
		t.Fatalf("group replies must stay separate: %q", view.Texts())
	}
	groupTitle, ok := view.Find("Studio")
	if !ok {
		t.Fatal("missing group title", view.Texts())
	}
	cc.SetActive(2)
	app.Refresh()
	view.Advance(time.Second)
	title, ok := view.Find("Review draft")
	if app.IMName() != "" || view.HasText("Model settings") || !ok {
		t.Fatalf("delegated run presented as a group chat: %q", view.Texts())
	}
	if title.X != groupTitle.X || title.Center().Y != groupTitle.Center().Y {
		t.Fatalf("group and session titles should align: group=%v session=%v", groupTitle, title)
	}
}

func TestAgentPickerShowsAvailableAgentsOnClick(t *testing.T) {
	app, view := motionApp(t)
	cc := app.C.(*controller.Controller)
	cc.ApplyState(svcproto.State{
		Cwd: cc.Cwd,
		AgentAccounts: map[string]bool{
			model.AgentCodex:  true,
			model.AgentClaude: true,
		},
	})
	app.Refresh()
	view.Frame()
	view.Advance(time.Second)

	if err := view.Click(model.AgentName(model.AgentCodex)); err != nil {
		t.Fatalf("click agent picker: %v (texts=%q)", err, view.Texts())
	}
	view.Frame()
	view.Advance(time.Second)

	texts := view.Texts()
	if !app.agentOpen {
		t.Fatalf("agent popover did not stay open after click; texts=%q", texts)
	}
	if r, ok := view.Find(tr("Agents")); !ok || r.W <= 0 || r.H <= 0 {
		t.Fatalf("popover header %q not visible: ok=%v rect=%+v texts=%q", tr("Agents"), ok, r, texts)
	}
	if r, ok := view.Find(model.AgentName(model.AgentClaude)); !ok || r.W <= 0 || r.H <= 0 {
		t.Fatalf("agent option %q not visible in popover: ok=%v rect=%+v texts=%q", model.AgentName(model.AgentClaude), ok, r, texts)
	}
	if err := view.Click(model.AgentName(model.AgentClaude)); err != nil {
		t.Fatalf("click Claude option: %v", err)
	}
	view.Frame()
	view.Advance(time.Second)
	if cc.CurrentAgent() != model.AgentClaude {
		t.Fatalf("expected current agent claude, got %q", cc.CurrentAgent())
	}
	if err := view.Click(model.AgentName(model.AgentClaude)); err != nil {
		t.Fatalf("reopen agent picker after switching: %v", err)
	}
	view.Frame()
	view.Advance(time.Second)
	if r, ok := view.Find(model.AgentName(model.AgentCodex)); !ok || r.W <= 0 || r.H <= 0 {
		t.Fatalf("agent option %q not visible after reopen: ok=%v rect=%+v texts=%q", model.AgentName(model.AgentCodex), ok, r, view.Texts())
	}
}

func TestCodexFastCommandUpdatesSpeedBadgeImmediately(t *testing.T) {
	app, view := motionApp(t)
	cc := app.C.(*controller.Controller)
	cc.ApplyState(svcproto.State{
		Cwd: cc.Cwd,
		AgentAccounts: map[string]bool{
			model.AgentCodex:  true,
			model.AgentClaude: true,
		},
	})
	app.Refresh()
	view.Frame()
	view.Advance(time.Second)

	if slices.Contains(view.Texts(), "2x") {
		t.Fatalf("unexpected 2x badge before /fast: %q", view.Texts())
	}

	cc.RememberDraft("/fast")
	app.SendDraft(false)
	view.Frame()
	view.Advance(time.Second)

	if !slices.Contains(view.Texts(), "2x") {
		t.Fatalf("2x badge did not appear immediately after /fast; texts=%q", view.Texts())
	}

	cc.RememberDraft("/fast off")
	app.SendDraft(false)
	view.Frame()
	view.Advance(time.Second)

	if slices.Contains(view.Texts(), "2x") {
		t.Fatalf("2x badge did not disappear immediately after /fast off; texts=%q", view.Texts())
	}
}

func TestDesktopComposerHidesSteerWhileBlockingQuestionWaits(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			app, view := motionApp(t)
			defer view.Close()
			app.Appearance = theme
			cc := app.C.(*controller.Controller)
			ask := interaction.Request{
				ID:       json.RawMessage(`"antigravity:q1"`),
				Agent:    catalog.Antigravity,
				Category: interaction.Questions,
				Method:   "elicitation/create",
				ThreadID: "s1",
				Message:  "The agent has a question.",
				Questions: []interaction.Question{{
					ID:       "q1",
					Question: "接下来希望怎么处理这个问题？",
					Options:  []interaction.Option{{Label: "只读排查"}, {Label: "直接修复"}},
				}},
			}
			cc.ApplyState(svcproto.State{
				Cwd:           cc.Cwd,
				Ready:         true,
				TurnControls:  true,
				AgentAccounts: map[string]bool{catalog.Antigravity: true},
				Threads: []model.Thread{
					{ID: 1, Agent: catalog.Antigravity, ServerID: "s1", Busy: true, Queue: []model.QueuedMessage{
						{ID: 1, SendRequest: model.SendRequest{Text: "先帮我核对一下 limit"}},
					}},
				},
				Approvals: []interaction.Request{ask},
			})
			cc.SetActive(1)
			cc.RememberDraft("补充一句")
			app.Refresh()
			view.Frame()
			view.Advance(time.Second)

			if view.HasText(tr("Steer now")) {
				t.Fatalf("desktop composer showed Steer now while blocking question waited: %q", view.Texts())
			}
			if _, ok := view.Find(tr("Steer now")); ok {
				t.Fatalf("queue steer button visible while blocking question waited")
			}
			if dir := os.Getenv("MIYA_SNAPSHOT"); dir != "" {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				f, err := os.Create(filepath.Join(dir, "desktop-blocking-question-"+theme+".png"))
				if err != nil {
					t.Fatal(err)
				}
				if err := png.Encode(f, view.Image()); err != nil {
					f.Close()
					t.Fatal(err)
				}
				if err := f.Close(); err != nil {
					t.Fatal(err)
				}
			}

			// Clearing the blocking question restores Steer now while still busy.
			cc.SetApprovals(nil)
			app.Refresh()
			view.Frame()
			view.Advance(time.Second)
			if !view.HasText(tr("Steer now")) {
				t.Fatalf("desktop composer did not restore Steer now after clearing question: %q", view.Texts())
			}
		})
	}
}
