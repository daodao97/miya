package desktopui

import (
	"miya/internal/chat/model"
	"miya/internal/widgets"
)

func (app *App) taskStatus(t model.Thread) {
	widgets.TaskStatusBar(t, app.C.TaskWaitingApproval(t), widgets.TaskPalette{Surface: widgets.Panel, Border: widgets.Line, Ink: widgets.Ink, Muted: widgets.Muted}, func(id, action string) {
		app.Notice = app.C.TaskAction(t.ID, id, action)
	})
}
