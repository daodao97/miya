package desktopui

import (
	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	conversation "miya/internal/chat/view"
	"miya/internal/uiruntime"
)

// Selecting a completed conversation explicitly acknowledges it once its
// history arrives. Results already open also become read when displayed below.
func (app *App) RequestDesktopRead(t model.Thread) {
	app.desktopReadIntent = appmodel.DesktopRead{}
	if !app.C.DesktopThreadUnread(t) || t.Busy && !t.Loading {
		return
	}
	key := appmodel.DesktopUnreadKey(t)
	app.desktopReadIntent = appmodel.DesktopRead{Key: key, Version: app.C.State().DesktopUnread[key]}
}

func (app *App) MarkVisibleThreadRead() {
	w := uiruntime.CurrentWindow()
	if w == nil || !w.IsFocused() || w.IsMinimized() {
		return
	}
	app.MarkRequestedThreadRead()
	app.MarkDisplayedThreadRead()
}

// Record the completion version that actually made it into the painted list.
// A reactive layout can observe a new revision before its first paint.
func (app *App) recordDesktopReadFrame(ctx *ui.Context, thread model.Thread, list *conversation.ListHandle) {
	if thread.Busy || thread.Loading || !thread.HistoryLoaded || !list.AtEnd() || !app.C.DesktopThreadUnread(thread) {
		return
	}
	key := appmodel.DesktopUnreadKey(thread)
	version := app.C.State().DesktopUnread[key]
	read := appmodel.DesktopRead{Key: key, Version: version}
	if app.desktopReadPainted != read && app.Groups.CompletedAt == version && len(app.Groups.Groups) > 0 {
		app.desktopReadPainted = read
		ctx.After(0, app.MarkVisibleThreadRead)
	}
}

func (app *App) MarkDisplayedThreadRead() {
	if app.Mobile || !app.inConversation() || app.ProjectDialog || app.Switcher.Open || app.ShortcutsOpen || app.CommandPalette.Open {
		return
	}
	t := app.C.Current()
	if t.Busy || t.Loading || !t.HistoryLoaded || !app.C.DesktopThreadUnread(t) {
		return
	}
	g := &app.Groups
	if g.Thread != t.ID || g.Busy || g.Revision != app.C.State().Revision() || g.Count != len(t.Messages) || len(g.Groups) == 0 {
		return
	}
	key := appmodel.DesktopUnreadKey(t)
	version := app.C.State().DesktopUnread[key]
	if g.CompletedAt != version || app.desktopReadPainted != (appmodel.DesktopRead{Key: key, Version: version}) {
		return // a newer completion has not been displayed yet
	}
	list := app.Lists[t.ID]
	if list == nil || !list.AtEnd() {
		return
	}
	if !app.C.MirroredHistory(t.ID) {
		return
	}
	app.C.ReadDesktopThread(t)
}

func (app *App) MarkRequestedThreadRead() {
	if !app.inConversation() || app.desktopReadIntent.Key == "" {
		return
	}
	t := app.C.Current()
	read := app.desktopReadIntent
	if appmodel.DesktopUnreadKey(t) != read.Key || t.Busy || t.Loading || !t.HistoryLoaded {
		return
	}
	if !app.C.MirroredHistory(t.ID) {
		return
	}
	app.desktopReadIntent = appmodel.DesktopRead{}
	// A new turn may have completed while the chosen history was loading.
	if app.C.State().DesktopUnread[read.Key] == read.Version {
		app.C.ReadDesktopThread(t)
	}
}
