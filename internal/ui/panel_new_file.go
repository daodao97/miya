package desktopui

import (
	"path"
	"strings"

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
}

func (p *panelProject) newFileButton(c *ui.Context, dir string) {
	if widgets.ToolButton(c, "file-plus", tr("Create file")).Height(26).
		Disabled(p.Cwd == "" || (p.newFile != nil && p.newFile.busy)).Clicked() {
		p.startNewFile(dir)
	}
}

func (app *App) newFileView(c *ui.Context, p *panelProject) {
	draft := p.newFile
	dir := draft.dir
	if dir == "" {
		dir = p.Cwd
	}
	c = c.Key(draft.dir)
	ui.Column(c).Padding(8, 10).Gap(4).BorderWidth(0, 0, 1, 0).BorderColor(widgets.Line).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
			widgets.Icon(c, "folder", 14, widgets.Muted)
			ui.Text(c, dir).Grow(1).MinWidth(0).SingleLine().Ellipsis("…").Tooltip(dir).FontSize(12).TextColor(widgets.Muted)
		})
		ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
			in := ui.TextInput(c.Key("name"), &draft.name).Label(tr("File name")).Placeholder(tr("File name")).
				Grow(1).MinWidth(0).AutoFocus().ReadOnly(draft.busy)
			if in.Changed() {
				draft.err = ""
			}
			cancel := widgets.ToolButton(c.Key("cancel"), "x", tr("Cancel")).Disabled(draft.busy)
			if !draft.busy && (cancel.Clicked() || in.Shortcut(0, ui.KeyEscape)) {
				p.newFile = nil
				return
			}
			if draft.busy {
				ui.Spinner(c.Key("creating"))
				return
			}
			create := widgets.ToolButton(c.Key("create"), "check", tr("Create")).Disabled(strings.TrimSpace(draft.name) == "")
			if create.Clicked() || in.Submitted() {
				app.createFile(p, draft)
			}
		})
		if draft.err != "" {
			ui.Text(c, draft.err).FontSize(12).TextColor(widgets.Danger)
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
			if err != nil {
				draft.err = err.Error()
				return
			}
			p.newFile = nil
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
