package desktopui

import (
	"path"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	projectfiles "miya/internal/project/files"
	"miya/internal/uiruntime"
	"miya/internal/widgets"
)

type newFileDraft struct {
	dir, name, err string
	busy           bool
}

func (p *panelProject) startNewFile(dir string) {
	if p.Cwd == "" || (p.newFile != nil && (p.newFile.busy || p.newFile.dir == dir)) {
		return
	}
	p.newFile = &newFileDraft{dir: dir}
	p.update()
}

func (p *panelProject) newFileButton(dir string) {
	widgets.ToolButton("file-plus", tr("Create file")).Style(s.Height(26)).
		Disabled(p.Cwd == "" || (p.newFile != nil && p.newFile.busy)).OnClick(func() {
		p.startNewFile(dir)
	})
}

func (app *App) newFileView(p *panelProject) {

	draft := p.newFile
	dir := draft.dir
	if dir == "" {
		dir = p.Cwd
	}
	// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For

	ui.Column().Style(s.Padding(8, 10), s.Gap(4), s.BorderColor(widgets.Line), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
			widgets.Icon("folder", 14, widgets.Muted)
			ui.Text(dir).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"), s.FontSize(12), s.TextColor(widgets.Muted)).Tooltip(dir)
		})
		ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep draft.name in a *ui.Signal and pass it
			name := ui.NewSignal(draft.name)
			in := ui.TextInput(name).Placeholder(tr("File name")).ReadOnly(draft.busy)
			in.Key("name").Label(tr("File name")).Style(s.Grow(1), s.MinWidth(0)).AutoFocus()
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			in.OnChange(func() {
				draft.name = name.Peek()
				draft.err = ""
			})
			cancel := widgets.ToolButton("x", tr("Cancel")).Key("cancel").Disabled(draft.busy)
			// TODO(mygo 1.0): an element's shortcuts are .OnShortcut(mods, key, fn) in 1.0, or .OnKey(func(ev ui.KeyEvent) bool { … }) returning whether it took the key; window-wide, ui.Shortcut(mods, key, fn)
			{
				onActivate := func() {
					if !draft.busy {
						p.newFile = nil
						p.update()
						return
					}
				}
				cancel.OnClick(onActivate)
				in.OnShortcut(0, ui.KeyEscape, onActivate)
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if draft.busy {
				ui.Spinner().Key("creating")
				return
			}
			create := widgets.ToolButton("check", tr("Create")).Key("create").Disabled(func() bool { return strings.TrimSpace(name.Get()) == "" })
			// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
			{
				onActivate := func() {
					app.createFile(p, draft)
				}
				create.OnClick(onActivate)
				in.OnSubmit(onActivate)
			}
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if draft.err != "" {
			ui.Text(draft.err).Style(s.FontSize(12), s.TextColor(widgets.Danger))
		}
	})
}

func (app *App) createFile(p *panelProject, draft *newFileDraft) {
	name := strings.TrimSpace(draft.name)
	if draft.busy || name == "" {
		return
	}
	draft.busy, draft.err = true, ""
	root, dir := p.Cwd, draft.dir
	panel, files := app.panel, app.C.WorkspaceFiles()
	uiruntime.GoAsync(func() {
		err := files.CreateFile(root, dir, name)
		app.C.Dispatch(func() {
			draft.busy = false
			defer p.update()
			if err != nil {
				draft.err = err.Error()
				return
			}
			p.newFile = nil
			p.update()
			if app.panel != panel {
				return
			}
			if dir != "" {
				p.expanded[dir] = true
			}
			app.reloadDir(p, dir, files)
			if panel.Project != p || app.C.State().Cwd != root {
				return
			}
			if panel.find(surfaceDiff) != nil {
				app.refreshDiff(p)
			} else {
				app.forceRefreshRepoStatus(root)
			}
			rel := path.Join(dir, name)
			if panel.Visible && panel.Active >= 0 && panel.Active < len(panel.Surfaces) &&
				panel.Surfaces[panel.Active].Kind == SurfaceFiles && p.Selected == "" &&
				projectfiles.ImageFileKind(rel) != "bitmap" {
				app.openFile(p, rel)
				p.Editors[rel].Preview = false
			}
		})
	})
}
