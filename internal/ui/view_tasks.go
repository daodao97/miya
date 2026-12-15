package desktopui

import (
	"miya/internal/chat/model"
	"miya/internal/widgets"
)

func (app *App) taskStatus(threadID int) {
	current := func() (model.Thread, bool) {
		app.track()
		t := app.C.Current()
		return t, app.C.TaskWaitingApproval(t)
	}
	widgets.TaskStatusBar(current, widgets.TaskPalette{Surface: widgets.Panel, Border: widgets.Line, Ink: widgets.Ink, Muted: widgets.Muted}, func(id, action string) {
		app.Notice = app.C.TaskAction(threadID, id, action)
	})
}
