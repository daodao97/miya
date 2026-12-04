package desktopui

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"miya/internal/appmodel"
	svcproto "miya/internal/service/protocol"
)

type panelTestHost struct {
	Host
	state  appmodel.WindowState
	thread int
}

func (h *panelTestHost) State() *appmodel.WindowState { return &h.state }

func TestRightPanelSharesTabsAndKeepsProjectEdits(t *testing.T) {
	host := &panelTestHost{thread: 1}
	host.state.Active = func() int { return host.thread }
	firstRoot := filepath.Join(t.TempDir(), "first")
	host.state.Cwd = firstRoot
	app := &App{C: host}
	p := app.Panel()
	terminal := &PanelSurface{Id: 1, Kind: SurfaceTerminal, ownerThread: 1, openedIn: firstRoot}
	p.Surfaces = append(p.Surfaces, terminal)
	p.Active = 0
	app.openPanel(p)

	const file = "notes.md"
	buf := editor.NewBuffer("original")
	buf.Edit(editor.Edit{Start: 0, End: 8, Text: "unsaved"})
	project := p.Project
	project.Selected = file
	project.Editors[file] = &fileEditor{State: &editor.State{Buffer: buf}}

	for _, thread := range []int{2, 0} {
		host.thread = thread
		if got := app.Panel(); got != p || !got.Visible || got.Active != 0 || got.Surfaces[0] != terminal {
			t.Fatalf("thread %d lost the selected terminal", thread)
		}
	}
	host.state.Cwd = filepath.Join(t.TempDir(), "second")
	if got := app.Panel(); got != p || got.Surfaces[0] != terminal || got.Project == project || got.Project.Selected != "" {
		t.Fatal("switching projects should keep the terminal and switch the file view")
	}
	app.HidePanel(p)
	host.state.Cwd = firstRoot
	if got := app.Panel(); got.Visible || got.Project != project || got.Project.Selected != file ||
		got.Project.Editors[file].State.Buffer != buf || !buf.Modified() {
		t.Fatal("returning to the project should restore the unsaved editor and keep the panel hidden")
	}
	if terminal.closed || terminal.openedIn != firstRoot {
		t.Fatal("switching projects must keep the original terminal alive in its original directory")
	}
	if another := (&App{C: host}).Panel(); len(another.Surfaces) != 0 {
		t.Fatal("a separate desktop workspace must have its own panels")
	}
}

func TestAgentPanelToolsKeepTerminalAndBrowserScopedToTheirThread(t *testing.T) {
	host := &panelTestHost{thread: 1}
	host.state.Active = func() int { return host.thread }
	host.state.Cwd = t.TempDir()
	app := &App{C: host}
	p := app.Panel()
	terminal := &PanelSurface{Id: 1, Kind: SurfaceTerminal, ownerThread: 1}
	browser := &PanelSurface{Id: 2, Kind: surfaceBrowser, ownerThread: 2}
	p.Surfaces = []*PanelSurface{terminal, browser}

	request := func(action, id string) svcproto.PanelResult {
		return app.handlePanelRequest(svcproto.PanelRequest{
			Thread: host.thread, Deadline: time.Now().Add(time.Minute),
			PanelAction: svcproto.PanelAction{Action: action, Panel: id},
		})
	}

	list := request("list", "")
	if len(list.Panels) != 1 || list.Panels[0].ID != app.agentPanelID(terminal) {
		t.Fatalf("thread 1 sees the wrong panels: %+v", list)
	}
	host.thread = 2
	list = request("list", "")
	if len(list.Panels) != 1 || list.Panels[0].ID != app.agentPanelID(browser) {
		t.Fatalf("thread 2 sees the wrong panels: %+v", list)
	}
	for _, action := range []string{"select", "close", "terminal_read", "terminal_send"} {
		result := request(action, app.agentPanelID(terminal))
		if result.Error == "" || result.Panel != nil || terminal.closed {
			t.Fatalf("thread 2 could %s thread 1's terminal: %+v", action, result)
		}
	}
	if result := request("select", app.agentPanelID(browser)); result.Error != "" || p.Active != 1 {
		t.Fatalf("thread 2 could not select its own browser: %+v", result)
	}
}

func TestDraftPanelsTransferOnlyWithinTheirProject(t *testing.T) {
	host := &panelTestHost{}
	host.state.Cwd = filepath.Join(t.TempDir(), "first")
	app := &App{C: host}
	p := app.Panel()
	terminal := &PanelSurface{Kind: SurfaceTerminal, openedIn: host.state.Cwd}
	browser := &PanelSurface{Kind: surfaceBrowser, openedIn: filepath.Join(t.TempDir(), "second")}
	p.Surfaces = []*PanelSurface{terminal, browser}
	app.adoptDraftPanel(host.state.Cwd, 1)
	if !terminal.availableTo(1) || browser.availableTo(1) {
		t.Fatal("only the submitted project's draft tabs should transfer to the new conversation")
	}
}
