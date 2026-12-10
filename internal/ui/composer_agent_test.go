package desktopui

import (
	"slices"
	"testing"
	"time"

	"miya/internal/chat/model"
	"miya/internal/controller"
	svcproto "miya/internal/service/protocol"
)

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
