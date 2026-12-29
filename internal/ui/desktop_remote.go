package desktopui

import (
	"path/filepath"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	svcproto "miya/internal/service/protocol"
)

func (app *App) browseServerProject(path string) {
	if app.projectBrowseLoading {
		return
	}
	app.projectBrowse, app.projectBrowseLoading, app.ProjectError = true, true, ""
	cl := app.C.State().Remote
	go func() {
		var dirs []svcproto.HostEntry
		err := cl.Call("host", svcproto.HostRequest{Action: "browse", Path: path}, &dirs)
		app.C.Dispatch(func() {
			app.projectBrowseLoading = false
			if err != nil {
				app.ProjectError = err.Error()
				return
			}
			app.projectDirectories = dirs
		})
	}()
}

func (app *App) serverProjectFolders() {
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(tr("Server folders")).Style(s.FontSize(12), s.Grow(1))
		ui.Button(tr("Parent folder")).Key("server-parent").Disabled(app.projectBrowseLoading).OnClick(func() {
			defer app.Bump()
			app.ProjectPath = filepath.Dir(app.ProjectPath)
			app.browseServerProject(app.ProjectPath)
		})
	})
	if app.projectBrowseLoading {
		ui.Spinner()
		return
	}
	ui.ScrollView().Key("server-folders").Style(s.Width(s.Fill), s.MaxHeight(180)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			for _, dir := range app.projectDirectories {
				ui.Button(dir.Name).Key(dir.Path).Style(s.Width(s.Fill)).OnClick(func() {
					defer app.Bump()
					app.ProjectPath = dir.Path
					app.browseServerProject(dir.Path)
				})
			}
		})
	})
}
