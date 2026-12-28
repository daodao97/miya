package desktopui

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	"miya/internal/controller"
	"miya/internal/remote"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
	"miya/internal/service/workspaces"
)

func TestWorkspaceMenuRenameFromDetachedWindow(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	main, mainView := motionApp(t)
	defer mainView.Close()
	m := main.EnsureDesktopWorkspaces()
	m.CheckComputer = func(ctx context.Context, link string) workspaces.ComputerCheck {
		<-ctx.Done()
		return workspaces.ComputerCheck{}
	}
	remote := controller.NewMirrorController()
	t.Cleanup(remote.Cancel)
	remote.Mirror.RemoteHost = true
	window := &workspaceWindow{id: "remote"}
	other := NewChatAppWithController(remote)
	m.Sessions[window.id] = other
	m.bind(other)
	m.Store.Items = append(m.Store.Items,
		workspaces.Workspace{ID: window.id, Name: "Studio"},
		workspaces.Workspace{ID: "other", Name: "Lab"})
	m.windows = []*workspaceWindow{window}
	// A tester has no native window. Detach it before the hub cleans up.
	defer func() { m.windows = nil }()
	view := ui.NewTester(func() { m.renderWorkspaceWindow(window) }, 900, 700)
	defer view.Close()
	view.Advance(time.Second)
	deviceClick(t, view, tr("Switch workspace"))
	if row, ok := view.AccessByRole(ui.RoleMenuItemRadio, "Studio"); !ok || !row.Checked {
		t.Fatal("the detached window checked the main window's workspace")
	}
	deviceClick(t, view, tr("Manage paired computers…"))
	deviceClick(t, view, tr("Rename computer"))
	mainView.Advance(time.Second)
	if !view.Focused(tr("Computer name")) || mainView.HasText(tr("Computer name")) {
		t.Fatal("rename did not open exclusively in the requesting window")
	}
	view.Key(ui.Cmd, ui.KeyA)
	view.Type("Office")
	view.Key(0, ui.KeyEnter)
	view.Advance(time.Second)
	if m.Open || !view.HasExactText("Office") || m.Store.Active != workspaces.Local || m.Active != main {
		t.Fatal("rename changed the main workspace or did not refresh the detached title", view.Texts())
	}
	deviceClick(t, view, tr("Close paired computers"))
	deviceClick(t, mainView, tr("Switch workspace"))
	if !mainView.HasExactText("Office") || mainView.HasExactText("Studio") {
		t.Fatal("the main window did not pick up the workspace's new name")
	}
	// A second window can request the shared editor while the first is
	// still open. The old form must not be able to edit the new target.
	deviceClick(t, mainView, tr("Manage paired computers…"))
	deviceClick(t, mainView, tr("Rename computer"))
	mainView.Key(ui.Cmd, ui.KeyA)
	mainView.Type("Unsubmitted")
	deviceClick(t, view, tr("Switch workspace"))
	deviceClick(t, view, tr("Manage paired computers…"))
	deviceClick(t, view, "Lab")
	deviceClick(t, view, tr("Rename computer"))
	mainView.Advance(time.Second)
	field, ok := view.AccessByRole(ui.RoleTextField, tr("Computer name"))
	if mainView.HasText(tr("Computer name")) || !ok || field.Value != "Lab" {
		t.Fatal("the previous window retained a stale editor for another computer")
	}
	view.Key(0, ui.KeyEscape)
	view.Advance(time.Second)
	if m.workspaceTitle("remote") != "Office" || m.workspaceTitle("other") != "Lab" {
		t.Fatal("unsubmitted text was applied across windows")
	}
}

func TestDesktopComputerChecksAndRemoval(t *testing.T) {
	app, c, v, events := pairedUI(t)
	agent, full := shareCodes()
	m := app.WorkspaceHub
	m.Store = workspaces.Defaults()
	primary, _ := m.Store.Remember(full, "mac-mini")
	limited, _ := m.Store.Remember(agent, "mbp-home")
	if err := m.Store.Save(); err != nil {
		t.Fatal(err)
	}
	type request struct {
		ctx      context.Context
		link     string
		response chan workspaces.ComputerCheck
	}
	requests := make(chan request, 5)
	m.CheckComputer = func(ctx context.Context, link string) workspaces.ComputerCheck {
		call := request{ctx, link, make(chan workspaces.ComputerCheck, 1)}
		requests <- call
		select {
		case result := <-call.response:
			return result
		case <-ctx.Done():
			return workspaces.ComputerCheck{}
		}
	}
	receive := func(want string) request {
		t.Helper()
		select {
		case call := <-requests:
			if call.link != want {
				t.Fatal("checked another computer")
			}
			return call
		case <-time.After(3 * time.Second):
			t.Fatal("no check")
		}
		return request{}
	}
	app.Refresh()
	v.Advance(time.Second)
	deviceClick(t, v, tr("Switch workspace"))
	if v.HasText("mbp-home") || !v.HasText("mac-mini") {
		t.Fatal("agent-only computer exposed as workspace", v.Texts())
	}
	v.Key(0, ui.KeyEscape)
	v.Advance(time.Second)
	app.refreshCommandPalette()
	seenFull := false
	for _, entry := range app.CommandPalette.items {
		if entry.id == "workspace:"+limited.ID {
			t.Fatal("agent-only workspace appeared in command palette")
		}
		if entry.id == "workspace:"+primary.ID {
			seenFull = true
		}
	}
	if !seenFull {
		t.Fatal("full workspace is missing from the command palette")
	}
	m.SelectWorkspace(limited.ID)
	if m.Busy || m.Store.Active != workspaces.Local {
		t.Fatal("agent-only pairing changed workspace")
	}
	deviceClick(t, v, tr("Agent computer"))
	if !v.HasText("mbp-home") {
		t.Fatal("agent-only computer missing from agent picker")
	}
	deviceClick(t, v, tr("Manage paired computers…"))
	first := receive(full)
	deviceClick(t, v, "mbp-home")
	second := receive(agent)
	if first.ctx.Err() == nil {
		t.Fatal("selecting a new computer did not cancel the first check")
	}
	second.response <- workspaces.ComputerCheck{AgentOnly: true, CatalogOK: true, Agents: []string{model.AgentClaude}}
	deviceLoaded(t, v, events)
	if !v.HasText(tr("Agents only")) || !v.HasText("Claude Code") || v.HasText(tr("Connectable")) {
		t.Fatal("wrong agent grant shown", v.Texts())
	}
	deviceClick(t, v, tr("Check connection"))
	retry := receive(agent)
	retry.response <- workspaces.ComputerCheck{AgentOnly: true}
	deviceLoaded(t, v, events)
	if !v.HasText(tr("Cannot connect")) || !v.HasText(tr("Agents only")) {
		t.Fatal("offline peer lost its grant", v.Texts())
	}
	deviceClick(t, v, tr("Remove pairing…"))
	if !v.HasText(tr("Remove this pairing?")) {
		t.Fatal("missing removal confirmation")
	}
	deviceClick(t, v, tr("Cancel"))
	if len(m.Store.Items) != 3 {
		t.Fatal("cancel removed a computer")
	}
	deviceClick(t, v, tr("Remove pairing…"))
	c.SetThreads([]model.Thread{{ID: 7, AgentDevice: model.AgentDevice{ID: limited.ID}, Busy: true}})
	deviceClick(t, v, tr("Remove pairing"))
	if len(m.Store.Items) != 3 || !v.HasText(tr("Wait for this computer’s agent tasks to finish.")) {
		t.Fatal("busy peer was not protected", v.Texts())
	}
	c.SetThreads(nil)
	c.SelectPairedAgent(model.AgentDevice{ID: limited.ID, Name: limited.Name}, svcproto.AgentOption{Agent: model.AgentClaude, ProfileID: "test"})
	c.RememberDraft("local draft")
	deviceClick(t, v, tr("Remove pairing"))
	last := receive(full)
	saved, err := workspaces.Load()
	if err != nil || len(saved.Items) != 2 || saved.Items[1] != primary || saved.Active != workspaces.Local || c.Draft() != "local draft" || c.CurrentAgentDevice().ID != "" {
		t.Fatalf("unexpected state after removal %v", err)
	}
	deviceClick(t, v, tr("Close paired computers"))
	if last.ctx.Err() == nil {
		t.Fatal("close left a probe running")
	}
}

func TestDesktopComputerReceivesAgentCode(t *testing.T) {
	app, c, v, events := pairedUI(t)
	agent, full := shareCodes()
	m := app.WorkspaceHub
	m.Store = workspaces.Defaults()
	m.CheckComputer = func(ctx context.Context, link string) workspaces.ComputerCheck {
		return workspaces.ComputerCheck{AgentOnly: link != full, CatalogOK: true, Agents: []string{model.AgentCodex}}
	}
	m.Connect = func(context.Context, workspaces.Workspace) (*svcclient.Client, svcproto.State, error) {
		t.Error("agent code attempted workspace connection")
		return nil, svcproto.State{}, context.Canceled
	}
	app.agentDevice.lookup = func(_ context.Context, link string) ([]svcproto.AgentOption, error) {
		if link != agent {
			t.Error("wrong grant for agent catalog")
		}
		return []svcproto.AgentOption{{Agent: model.AgentCodex, ProfileID: "dev", ProfileName: "Studio"}}, nil
	}
	app.Refresh()
	v.Advance(time.Second)
	deviceClick(t, v, tr("Switch workspace"))
	deviceClick(t, v, tr("Add remote workspace…"))
	v.Type("Build Mac")
	deviceClick(t, v, tr("Connection code"))
	v.Type(agent)
	deviceClick(t, v, tr("Pair computer"))
	deviceLoaded(t, v, events)
	if m.Busy || m.Open || m.Store.Active != workspaces.Local || m.computers == nil || !v.HasText(tr("Agents only")) {
		t.Fatal("agent code did not stay in the local workspace", v.Texts())
	}
	deviceClick(t, v, tr("Close paired computers"))
	deviceClick(t, v, tr("Agent computer"))
	deviceClick(t, v, "Build Mac")
	deviceLoaded(t, v, events)
	deviceClick(t, v, "Codex · Studio")
	if c.CurrentAgentDevice().ID != m.Store.Items[1].ID || c.CurrentAgentDevice().ProfileID != "dev" {
		t.Fatal("could not use the paired agent")
	}
}

func TestDesktopComputerRawGrantAndDuplicate(t *testing.T) {
	app, _, v, events := pairedUI(t)
	agent, _ := shareCodes()
	addr, _ := remote.ParseLink(agent)
	m := app.WorkspaceHub
	m.Store = workspaces.Defaults()
	m.CheckComputer = func(context.Context, string) workspaces.ComputerCheck {
		return workspaces.ComputerCheck{AgentOnly: true, CatalogOK: true}
	}
	app.manageComputers("")
	v.Advance(time.Second)
	v.Type("Studio Mac")
	deviceClick(t, v, tr("Connection code"))
	v.Type("invalid")
	deviceClick(t, v, tr("Pair computer"))
	if !v.HasText(tr("Invalid connection code")) || len(m.Store.Items) != 1 {
		t.Fatal("invalid pairing was accepted")
	}
	deviceClick(t, v, tr("Connection code"))
	v.Key(ui.Cmd, ui.KeyA)
	v.Type(string(addr))
	deviceClick(t, v, tr("Pair computer"))
	deviceLoaded(t, v, events)
	if !v.HasText(tr("No available agents")) {
		t.Fatal("empty catalog confused with offline host", v.Texts())
	}
	deviceClick(t, v, tr("Add computer"))
	v.Type("Different name")
	deviceClick(t, v, tr("Connection code"))
	v.Type(agent)
	deviceClick(t, v, tr("Pair computer"))
	deviceLoaded(t, v, events)
	saved, err := workspaces.Load()
	if err != nil || len(saved.Items) != 2 || saved.Items[1].Name != "Studio Mac" || !saved.Items[1].AgentOnly() {
		t.Fatalf("wrong persisted grant or alias after duplicate %v", err)
	}
	deviceClick(t, v, tr("Remove pairing…"))
	deviceClick(t, v, tr("Remove pairing"))
	if len(m.Store.Items) != 1 || !v.HasText(tr("No paired computers")) {
		t.Fatal("last computer removal left a stale selection", v.Texts())
	}
}
