package desktopui

import (
	"path/filepath"
	"testing"
	"time"

	"miya/internal/automation"
	"miya/internal/chat/model"
	"miya/internal/controller"
	"miya/internal/notification"
)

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
