package desktopui

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/widgets"
)

const desktopNoticeTTL = 4 * time.Second

// A transient notice shares the title bar, leaving the conversation,
// selection, and composer in place and fully visible.
func (app *App) headerNotice() {
	c := ui.Current()
	if app.Notice == "" {
		app.noticeText = ""
		return
	}
	if app.Notice != app.noticeText {
		app.noticeText = app.Notice
		app.noticeAt = time.Now()
	}
	remaining := desktopNoticeTTL - time.Since(app.noticeAt)
	if remaining <= 0 {
		app.Notice = ""
		app.noticeText = ""
		return
	}
	ui.OnCleanup(c.After(remaining, func() {
		if app.Notice == app.noticeText {
			app.setNotice("")
		}
	}))
	ui.Row().Key("notice:"+app.Notice).Style(s.MaxWidth(s.Percent(48)), s.MinWidth(0), s.Align(s.Center), s.Gap(6), s.Padding(3, 4, 3, 10), s.Radius(9), s.Background(widgets.Subtle), widgets.Reveal).Children(func() {
		ui.Text(app.Notice).Role(ui.RoleStatus).Style(s.FontSize(widgets.TypeMeta), s.TextColor(widgets.Ink), s.MinWidth(0), s.MaxLines(2), s.Ellipsis("…"), s.LineHeight(1.25)).TooltipTruncated()
		dismiss := widgets.Quiet().Key("dismiss-toast").Label(tr("Dismiss")).Tooltip(tr("Dismiss")).Style(
			s.NoShrink(true), s.Width(24), s.Height(24), s.Padding(0), s.Radius(7), s.Justify(s.Center), widgets.HoverColors)
		dismiss.Children(func() { widgets.Icon("x", 13, widgets.Muted) })
		dismiss.OnClick(func() { app.setNotice("") })
	})
}
