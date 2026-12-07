package desktopui

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/widgets"
)

const desktopNoticeTTL = 4 * time.Second

// toastOverlay floats transient desktop notices near the top center so
// status updates and command results remain noticeable without shifting the
// composer layout.
func (app *App) toastOverlay() {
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
	// TODO(mygo 1.0): c.After(d) asked for a frame later; c.After(d, fn) runs fn then (returning a cancel func): change state in fn
	ui.OnCleanup(c.After(remaining, func() {
		if app.Notice == app.noticeText {
			app.setNotice("")
		}
	}))
	ui.Row().Key("toast-overlay").Style(s.Position(s.Absolute), s.Top(60), s.Left(0), s.Right(0), s.Justify(s.Center)).PassThrough(true).Children(func() {
		// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
		ui.Row().Key("toast:"+app.Notice).Style(s.MaxWidth(520), s.Align(s.Center), s.Gap(8), s.Padding(7, 10, 7, 13), s.Radius(20), s.Background(widgets.Panel), s.BorderWidth(1), s.BorderColor(widgets.Border), s.Shadow(s.BoxShadow{X: 0, Y: 6, Blur: 20, Spread: 0, Color: widgets.Shadow})).Style(widgets.Reveal).Children(func() {
			ui.Text(app.Notice).Style(s.FontSize(12), s.TextColor(widgets.Ink), s.MinWidth(0), s.MaxLines(2), s.LineHeight(1.35))
			// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
			dismiss := widgets.Quiet().Key("dismiss-toast").Style(s.Width(22), s.Height(22)).Style(s.PaddingX(0)).Style(s.Radius(11)).Style(s.Justify(s.Center)).
				Label(tr("Dismiss")).Tooltip(tr("Dismiss")).Style(widgets.HoverColors)
			dismiss.Children(func() { widgets.Icon("x", 13, widgets.Muted) })
			dismiss.OnClick(func() {
				defer app.Bump()
				app.Notice = ""
				app.noticeText = ""
			})
		})
	})
}
