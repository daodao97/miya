package desktopui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"miya/internal/appmodel"
	projectaccess "miya/internal/project/access"
	svcproto "miya/internal/service/protocol"
)

type panelTestHost struct {
	Host
	state  appmodel.WindowState
	thread int
}

func (h *panelTestHost) State() *appmodel.WindowState { return &h.state }

type panelFilesTestHost struct {
	panelTestHost
	dispatched chan func()
}

func (h *panelFilesTestHost) WorkspaceFiles() projectaccess.Files { return projectaccess.Local{} }
func (h *panelFilesTestHost) Dispatch(f func())                   { h.dispatched <- f }

func TestFilesPanelCreatesFileFromToolbarAndFolderMenu(t *testing.T) {
	host := &panelFilesTestHost{dispatched: make(chan func(), 16)}
	root := t.TempDir()
	host.state.Cwd = root
	if err := os.Mkdir(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	app := &App{C: host}
	panel := app.Panel()
	app.openSurface(panel, SurfaceFiles)
	p := panel.Project
	waitFor := func(ready func() bool) {
		t.Helper()
		timeout := time.NewTimer(5 * time.Second)
		defer timeout.Stop()
		for !ready() {
			select {
			case f := <-host.dispatched:
				f()
			case <-timeout.C:
				t.Fatal("file panel operation did not finish")
			}
		}
	}
	waitFor(func() bool { return p.loading[""] == 0 })
	view := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { app.filesView(p) })
	}, 430, 420)

	if err := view.Click(tr("Create file")); err != nil {
		t.Fatal(err)
	}
	view.Type("notes.md")
	view.Key(0, ui.KeyEnter)
	waitFor(func() bool {
		ed := p.Editors["notes.md"]
		return ed != nil && ed.State != nil && p.loading[""] == 0
	})
	if p.Selected != "notes.md" || p.Editors["notes.md"].Preview || p.Editors["notes.md"].State.Buffer.Modified() {
		t.Fatal("the new Markdown file should open in the editor with a clean buffer")
	}
	view.Frame()
	if err := view.Click(tr("Back to file list")); err != nil {
		t.Fatal(err)
	}
	if err := view.RightClick("docs"); err != nil {
		t.Fatal(err)
	}
	if err := view.ChooseMenuItem(tr("Create file")); err != nil {
		t.Fatal(err)
	}
	view.Type("guide.txt")
	if err := view.Click(tr("Create")); err != nil {
		t.Fatal(err)
	}
	waitFor(func() bool { return p.newFile == nil && p.loading["docs"] == 0 })
	for _, rel := range []string{"notes.md", "docs/guide.txt"} {
		data, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil || len(data) != 0 {
			t.Fatalf("%s should exist as an empty file: %q, %v", rel, data, err)
		}
	}
	if rows := p.dirs["docs"]; !p.expanded["docs"] || len(rows) != 1 || rows[0].Rel != "docs/guide.txt" {
		t.Fatalf("new file missing from the expanded folder: %+v", rows)
	}
}

func TestFilesPanelTogglesFolderExpandAndCollapse(t *testing.T) {
	host := &panelFilesTestHost{dispatched: make(chan func(), 16)}
	root := t.TempDir()
	host.state.Cwd = root
	if err := os.MkdirAll(filepath.Join(root, "docs", "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs", "guide.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs", "nested", "deep.txt"), []byte("deep"), 0o644); err != nil {
		t.Fatal(err)
	}
	app := &App{C: host}
	panel := app.Panel()
	app.openSurface(panel, SurfaceFiles)
	p := panel.Project
	waitFor := func(ready func() bool) {
		t.Helper()
		timeout := time.NewTimer(5 * time.Second)
		defer timeout.Stop()
		for !ready() {
			select {
			case f := <-host.dispatched:
				f()
			case <-timeout.C:
				t.Fatal("file panel operation did not finish")
			}
		}
	}
	waitFor(func() bool { return p.loading[""] == 0 })
	view := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { app.filesView(p) })
	}, 430, 420)

	if view.HasText("guide.txt") {
		t.Fatal("folder children should be hidden before expanding")
	}

	// First click expands docs.
	if err := view.Click("docs"); err != nil {
		t.Fatal(err)
	}
	waitFor(func() bool { return p.loading["docs"] == 0 })
	view.Frame()
	if !p.expanded["docs"] || !view.HasText("guide.txt") || !view.HasText("nested") {
		t.Fatal("clicking folder did not expand its children")
	}

	// Expand nested folder as well.
	if err := view.Click("nested"); err != nil {
		t.Fatal(err)
	}
	waitFor(func() bool { return p.loading["docs/nested"] == 0 })
	view.Frame()
	if !p.expanded["docs/nested"] || !view.HasText("deep.txt") {
		t.Fatal("clicking nested folder did not expand its children")
	}

	// Second click on docs collapses it and hides all descendants immediately.
	if err := view.Click("docs"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if p.expanded["docs"] {
		t.Fatal("clicking expanded folder should mark it collapsed")
	}
	if view.HasText("guide.txt") || view.HasText("nested") || view.HasText("deep.txt") {
		t.Fatal("clicking expanded folder did not collapse its children in the view")
	}

	// Clicking docs again re-expands immediately using cached entries (and preserves nested open state).
	if err := view.Click("docs"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if !p.expanded["docs"] || !view.HasText("guide.txt") || !view.HasText("deep.txt") {
		t.Fatal("re-clicking collapsed folder did not re-expand it")
	}
	waitFor(func() bool { return p.loading["docs"] == 0 })
}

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
