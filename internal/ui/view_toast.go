package desktopui

import (
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/widgets"
)

const desktopNoticeTTL = 4 * time.Second

// toastOverlay floats transient desktop notices near the top center so
// status updates and command results remain noticeable without shifting the
// composer layout.
func (app *App) toastOverlay(c *ui.Context) {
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
	c.After(remaining)
	ui.Row(c.Key("toast-overlay")).Absolute().Top(60).Left(0).Right(0).Justify(ui.Center).PassThrough().Children(func() {
		ui.Row(c.Key("toast:" + app.Notice)).MaxWidth(520).AlignItems(ui.Center).Gap(8).
			Padding(7, 10, 7, 13).Radius(20).Background(widgets.Panel).Border(1, widgets.Border).
			Shadow(0, 6, 20, 0, widgets.Shadow).Transition(widgets.Reveal).Children(func() {
			ui.Text(c, app.Notice).FontSize(12).TextColor(widgets.Ink).MinWidth(0).MaxLines(2).LineHeight(1.35)
			dismiss := widgets.Quiet(c.Key("dismiss-toast")).Size(22, 22).PaddingX(0).Radius(11).Justify(ui.Center).
				Label(tr("Dismiss")).Tooltip(tr("Dismiss")).Transition(widgets.HoverColors)
			dismiss.Children(func() { widgets.Icon(c, "x", 13, widgets.Muted) })
			if dismiss.Clicked() {
				app.Notice = ""
				app.noticeText = ""
			}
		})
	})
}
