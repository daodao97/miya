package desktopui

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"miya/internal/controller"
	"miya/internal/service/workspaces"
	"miya/locales"
)

// Exercise the native sheet's content in its own render tree. The parent
// must not also mount the fallback dialog or start a second check.
func TestDesktopComputerSheetWindow(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	c := controller.NewMirrorController()
	defer c.Cancel()
	app := NewChatAppWithController(c)
	m := app.EnsureDesktopWorkspaces()
	m.Store = workspaces.Defaults()
	m.Store.Items = append(m.Store.Items,
		workspaces.Workspace{ID: "mini", Name: "Mac mini"},
		workspaces.Workspace{ID: "home", Name: "MacBook Pro"})
	checks := make(chan context.Context, 3)
	m.CheckComputer = func(ctx context.Context, _ string) workspaces.ComputerCheck {
		checks <- ctx
		<-ctx.Done()
		return workspaces.ComputerCheck{}
	}
	nextCheck := func() context.Context {
		t.Helper()
		select {
		case ctx := <-checks:
			return ctx
		case <-time.After(2 * time.Second):
			t.Fatal("selected computer was not checked")
			return nil
		}
	}
	app.manageComputers("mini")
	p := m.computers
	defer p.close()
	parent := new(mygo.Window)
	opts := p.sheetOptions(parent)
	if opts.Parent != parent || !opts.Modal || opts.Content == nil || !opts.HideWindowButtons || opts.Vibrancy != mygo.VibrancySheet {
		t.Fatal("expected a native sheet attached to the requesting window")
	}
	closed := 0
	p.closeSheet = func() { closed++ }
	host := ui.NewTester(app.renderWorkspace, 900, 700)
	defer host.Close()
	v := ui.NewTester(p.renderSheet, float32(opts.Width), float32(opts.Height))
	defer v.Close()
	first := nextCheck()
	if host.HasText(tr("Check connection")) || !v.Focused("Mac mini") {
		t.Fatal("computer manager is in the wrong window or missed initial selection")
	}
	v.Key(0, ui.KeyDown)
	second := nextCheck()
	if !v.Focused("MacBook Pro") || first.Err() == nil || second.Err() != nil {
		t.Fatal("keyboard selection did not move the connection check")
	}
	deviceClick(t, v, tr("Remove pairing…"))
	v.Key(0, ui.KeyEscape)
	v.Advance(time.Second)
	if !v.Focused("MacBook Pro") || len(m.Store.Items) != 3 || closed != 0 {
		t.Fatal("Escape from removal did not return to the selected computer")
	}
	v.Key(0, ui.KeyEnter)
	if closed != 1 || m.computers != nil || second.Err() == nil {
		t.Fatal("Return did not dismiss the sheet and cancel the pending check")
	}
}

func TestDesktopComputerEditKeyboard(t *testing.T) {
	app, _, v, _ := pairedUI(t)
	m := app.WorkspaceHub
	m.CheckComputer = func(ctx context.Context, _ string) workspaces.ComputerCheck {
		<-ctx.Done()
		return workspaces.ComputerCheck{}
	}
	v.SetReduceMotion(true)
	app.manageComputers("")
	v.Frame()
	deviceClick(t, v, tr("Rename computer"))
	v.Type("Unsubmitted")
	if field, ok := v.AccessByRole(ui.RoleTextField, tr("Computer name")); !ok || field.Value != "Unsubmitted" {
		t.Fatalf("typing did not replace the selected name: %q", field.Value)
	}
	v.Key(0, ui.KeyEscape)
	v.Advance(time.Second)
	if !v.Focused("Mac mini") || m.Store.Items[1].Name != "Mac mini" {
		t.Fatal("Escape from rename changed the pairing or closed the manager")
	}
	deviceClick(t, v, tr("Add computer"))
	v.Key(0, ui.KeyEnter)
	if !v.Focused(tr("Connection code")) {
		t.Fatal("Return did not advance past the optional name")
	}
	v.Type("invalid")
	v.Key(0, ui.KeyEnter)
	if !v.HasText(tr("Invalid connection code")) || len(m.Store.Items) != 2 {
		t.Fatal("invalid connection code was accepted or its error was hidden")
	}
	v.Key(0, ui.KeyEscape)
	v.Advance(time.Second)
	if !v.Focused("Mac mini") {
		t.Fatal("Escape from add did not restore the selected computer")
	}
	v.Key(0, ui.KeyEscape)
	v.Advance(time.Second)
	if m.computers != nil || v.HasText(tr("Check connection")) {
		t.Fatal("Escape from the computer list did not dismiss the dialog")
	}
}

func TestDesktopComputerLanguageChange(t *testing.T) {
	t.Cleanup(func() { locales.SetCurrent("en") })
	app, _, v, _ := pairedUI(t)
	m := app.WorkspaceHub
	for i := 1; i <= 8; i++ {
		id := fmt.Sprintf("Mac-%d", i)
		m.Store.Items = append(m.Store.Items, workspaces.Workspace{ID: id, Name: id})
	}
	m.CheckComputer = func(ctx context.Context, _ string) workspaces.ComputerCheck {
		<-ctx.Done()
		return workspaces.ComputerCheck{}
	}
	app.manageComputers("Mac-8")
	defer m.computers.close()
	v.Advance(time.Second)
	v.SetLocale("zh-Hans")
	v.Advance(time.Second)
	if row, ok := v.AccessByRole(ui.RoleRadio, "Mac-8"); !ok || !row.Checked || row.Bounds.H == 0 || row.Bounds.H < row.UnclippedBounds.H {
		t.Fatal("selected computer disappeared from the list on language change")
	}
	deviceClick(t, v, tr("Add computer"))
	v.Type("Mac Studio")
	v.Key(0, ui.KeyEnter)
	v.Type("partial")
	v.SetLocale("en")
	v.Advance(time.Second)
	for label, want := range map[string]string{tr("Computer name"): "Mac Studio", tr("Connection code"): "partial"} {
		if field, ok := v.AccessByRole(ui.RoleTextField, label); !ok || field.Value != want {
			t.Fatalf("language change lost the draft for %s", label)
		}
	}
}
