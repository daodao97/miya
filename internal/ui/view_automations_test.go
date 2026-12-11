package desktopui

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/agent/profile"
	"miya/internal/automation"
	"miya/internal/chat/model"
	"miya/internal/controller"
	"miya/internal/notification"
)

type stubRunAutoHost struct {
	stubAutoHost
	c    *controller.Controller
	sent []model.SendRequest
}

func (h *stubRunAutoHost) Submit(req model.SendRequest) int {
	h.sent = append(h.sent, req)
	id := h.c.NextID()
	h.c.AddThread(req.Project, model.Thread{
		ID:        id,
		Agent:     req.Agent,
		ProfileID: req.ProfileID,
		Busy:      true,
		Messages:  []model.Message{{ID: h.c.NextID(), Role: "user", Content: req.Text}},
	})
	return id
}

type stubAutoHost struct {
	dispatch func(func())
}

func (h stubAutoHost) Dispatch(fn func()) {
	if h.dispatch != nil {
		h.dispatch(fn)
		return
	}
	if fn != nil {
		fn()
	}
}

func (h stubAutoHost) Submit(model.SendRequest) int                 { return 0 }
func (h stubAutoHost) Thread(int) model.Thread                   { return model.Thread{} }
func (h stubAutoHost) UpdateThread(int, func(*model.Thread))     {}
func (h stubAutoHost) AwaitsUser(model.Thread) bool              { return false }
func (h stubAutoHost) Outcome(int) (string, string)              { return "", "" }
func (h stubAutoHost) AutoReport(model.Thread) *automation.Report { return nil }
func (h stubAutoHost) Deliver(notification.Notice)                 {}
func (h stubAutoHost) SyncLoginItem(bool)                        {}
func (h stubAutoHost) Changed()                                  {}
func (h stubAutoHost) AddWorkspace(string)                       {}
func (h stubAutoHost) RemoveWorkspace(string)                    {}

func TestToggleAutomationUpdatesAndRollsBackOnError(t *testing.T) {
	app, view := motionApp(t)
	cc := app.C.(*controller.Controller)
	rn := automation.NewRunner(stubAutoHost{dispatch: cc.Dispatch}, filepath.Join(t.TempDir(), "automations.json"))
	rn.Now = func() time.Time { return time.Unix(1700000000, 0).UTC() }
	saved, err := rn.Save(automation.Automation{
		ID:           "auto-1",
		Name:         "Nightly check",
		Project:      t.TempDir(),
		Agent:        "codex",
		Schedule:     "0 9 * * *",
		Instructions: "Check status",
		Enabled:      true,
	})
	if err != nil {
		t.Fatalf("save automation: %v", err)
	}
	cc.Auto = rn
	app.ShowAutomations()
	app.loadAutomations()
	view.Frame()
	view.Advance(200 * time.Millisecond)

	if len(app.Autos.list) != 1 || !app.Autos.list[0].Enabled {
		t.Fatalf("expected enabled automation initially, got %+v", app.Autos.list)
	}

	app.toggleAutomation(saved.ID, false)
	view.Frame()
	view.Advance(100 * time.Millisecond)
	if app.Autos.list[0].Enabled {
		t.Fatal("expected automation to be disabled after toggle off")
	}
	if rn.Store.Automations[0].Enabled {
		t.Fatal("expected store automation Enabled=false after toggle off")
	}

	// Simulate backend failure when toggling back on -> should roll back to false and set error.
	cc.Auto = nil
	app.toggleAutomation(saved.ID, true)
	view.Frame()
	view.Advance(100 * time.Millisecond)
	if app.Autos.list[0].Enabled {
		t.Fatal("expected optimistic state to roll back to false on error")
	}
	if app.Autos.err == "" {
		t.Fatal("expected error message when toggle fails")
	}
}

func TestEditAutomationSwitchAgentAndProfileSaveAndRunOnce(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("MIYA_SERVICE", "0")

	cc := controller.NewLocalWindowController()
	t.Cleanup(cc.Cancel)
	app := NewChatAppWithController(cc)
	view := ui.NewTester(app.renderWorkspace, 1100, 900)
	view.Advance(time.Second)

	cc.AgentAccounts = map[string]bool{
		model.AgentCodex:  true,
		model.AgentClaude: true,
	}
	cc.ClaudeBinary = "/bin/echo"
	if _, err := cc.SaveProfile(profile.Edit{
		ID:        "claude-work",
		Agent:     model.AgentClaude,
		Name:      "Claude Work",
		AuthMode:  profile.AuthNative,
		ConfigDir: t.TempDir(),
	}); err != nil {
		t.Fatalf("SaveProfile claude-work: %v", err)
	}

	host := &stubRunAutoHost{stubAutoHost: stubAutoHost{dispatch: cc.Dispatch}, c: cc}
	rn := automation.NewRunner(host, filepath.Join(t.TempDir(), "automations.json"))
	rn.Now = func() time.Time { return time.Unix(1700000000, 0).UTC() }
	workDir := t.TempDir()
	saved, err := rn.Save(automation.Automation{
		ID:           "auto-switch-1",
		Name:         "Issue Patrol",
		Project:      workDir,
		Agent:        model.AgentCodex,
		ProfileID:    profile.LegacyID(model.AgentCodex),
		Request:      "Check issues every weekday at 9 AM",
		Schedule:     "0 9 * * 1-5",
		Check:        "go test ./...",
		Rounds:       3,
		Instructions: "Inspect open issues and run tests",
		Access:       automation.AccessExternal,
		NoCarryOver:  true,
		Enabled:      true,
	})
	if err != nil {
		t.Fatalf("save initial automation: %v", err)
	}
	cc.Auto = rn

	app.ShowAutomations()
	app.loadAutomations()
	view.Frame()
	view.Advance(200 * time.Millisecond)

	// Open detail page and click Edit.
	app.Autos.Page, app.Autos.Detail = "detail", saved.ID
	app.Bump()
	view.Advance(300 * time.Millisecond)
	if err := view.Click(tr("Edit")); err != nil {
		t.Fatalf("click Edit: %v", err)
	}
	view.Advance(300 * time.Millisecond)

	// Switch execution Agent from Codex to Claude Code: draft settings must stay intact!
	if err := view.Click("Claude Code"); err != nil {
		t.Fatalf("click Claude Code: %v", err)
	}
	view.Frame()
	if app.Autos.Draft == nil {
		t.Fatal("switching execution agent wiped existing automation draft")
	}
	if app.Autos.Draft.Access != automation.AccessExternal || !app.Autos.Draft.NoCarryOver || app.Autos.Draft.Check != "go test ./..." {
		t.Fatalf("switching execution agent lost existing settings: %+v", app.Autos.Draft.Automation)
	}

	// Switch execution Profile to Claude Work.
	if err := view.Click("Claude Work"); err != nil {
		t.Fatalf("click Claude Work: %v", err)
	}
	view.Frame()
	if app.Autos.ProfileID != "claude-work" {
		t.Fatalf("Autos.ProfileID = %q, want claude-work", app.Autos.ProfileID)
	}

	// Click "Save and run once" — must save new agent/profile and trigger immediate run.
	if err := view.Click(tr("Save and run once")); err != nil {
		t.Fatalf("click Save and run once: %v", err)
	}
	view.Frame()
	view.Advance(200 * time.Millisecond)

	if app.Autos.DraftErr != "" || app.Autos.err != "" {
		t.Fatalf("unexpected save/run error: draftErr=%q err=%q", app.Autos.DraftErr, app.Autos.err)
	}
	if app.Autos.Page != "detail" {
		t.Fatalf("expected navigation to detail page after Save and run once, got %q", app.Autos.Page)
	}
	got := rn.Store.Automations[0]
	if got.Agent != model.AgentClaude || got.ProfileID != "claude-work" {
		t.Fatalf("saved automation agent/profile = %s/%s, want claude-code/claude-work", got.Agent, got.ProfileID)
	}
	if got.Access != automation.AccessExternal || !got.NoCarryOver {
		t.Fatalf("saved automation lost detail settings: %+v", got)
	}
	if len(host.sent) != 1 {
		t.Fatalf("expected 1 run started by Save and run once, got %d", len(host.sent))
	}
	if host.sent[0].Agent != model.AgentClaude || host.sent[0].ProfileID != "claude-work" {
		t.Fatalf("run submitted with agent/profile = %s/%s, want claude-code/claude-work", host.sent[0].Agent, host.sent[0].ProfileID)
	}
}

func TestEditAutomationShowsSwitchWhenLegacyBoundProfileDisabled(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("MIYA_SERVICE", "0")

	cc := controller.NewLocalWindowController()
	t.Cleanup(cc.Cancel)
	app := NewChatAppWithController(cc)
	view := ui.NewTester(app.renderWorkspace, 1100, 900)
	view.Advance(time.Second)

	cc.AgentAccounts = map[string]bool{model.AgentClaude: true}
	cc.ClaudeBinary = "/bin/echo"
	if _, err := cc.SaveProfile(profile.Edit{
		ID:          "claude-work",
		Agent:       model.AgentClaude,
		Name:        "Claude Work",
		AuthMode:    profile.AuthNative,
		ConfigDir:   t.TempDir(),
		MakeDefault: true,
	}); err != nil {
		t.Fatalf("SaveProfile claude-work: %v", err)
	}
	if err := cc.SetProfileEnabled(profile.LegacyID(model.AgentClaude), false); err != nil {
		t.Fatalf("disable legacy claude profile: %v", err)
	}

	host := &stubRunAutoHost{stubAutoHost: stubAutoHost{dispatch: cc.Dispatch}, c: cc}
	rn := automation.NewRunner(host, filepath.Join(t.TempDir(), "automations.json"))
	saved, err := rn.Save(automation.Automation{
		ID:           "auto-legacy-disabled",
		Name:         "Legacy Bound",
		Project:      t.TempDir(),
		Agent:        model.AgentClaude,
		Schedule:     "0 9 * * *",
		Instructions: "Run daily check",
		Enabled:      true,
	})
	if err != nil {
		t.Fatalf("save automation: %v", err)
	}
	cc.Auto = rn

	app.ShowAutomations()
	ev := rn.View(saved, time.Now())
	app.OpenAutomationForm(&ev)
	view.Frame()
	view.Advance(200 * time.Millisecond)

	// Even though only 1 usable profile ("Claude Work") remains, the form must
	// display it so the user can switch off the disabled legacy profile and save.
	if !view.HasText("Claude Work") {
		t.Fatalf("expected Claude Work chip to be visible when bound legacy profile is disabled; texts=%q", view.Texts())
	}
	if err := view.Click("Claude Work"); err != nil {
		t.Fatalf("click Claude Work: %v", err)
	}
	if err := view.Click(tr("Save and run once")); err != nil {
		t.Fatalf("click Save and run once: %v", err)
	}
	view.Frame()
	view.Advance(200 * time.Millisecond)

	if got := rn.Store.Automations[0].ProfileID; got != "claude-work" {
		t.Fatalf("saved ProfileID = %q, want claude-work", got)
	}
	if len(host.sent) != 1 || host.sent[0].ProfileID != "claude-work" {
		t.Fatalf("expected run with claude-work, got %+v", host.sent)
	}
}
