package desktopui

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	"miya/internal/widgets"
)

// queueView lists the messages waiting for the running turn to end.
func (app *App) queueView(t model.Thread) {

	if len(t.Queue) == 0 {
		return
	}
	paused := !t.Busy && t.StopRequested
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	ui.Column().Key("queue").Style(s.Gap(4), s.Padding(8, 10), s.Background(widgets.Subtle), s.BorderWidth(1), s.BorderColor(widgets.Line), s.Radius(12)).Style(widgets.Reveal).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			widgets.Icon("clock", 13, widgets.Muted)
			title := fmt.Sprintf(tr("%d queued · Sent together when the current turn ends"), len(t.Queue))
			if paused {
				title = fmt.Sprintf(tr("%d queued · Sending paused"), len(t.Queue))
			}
			widgets.MutedText(title).Style(s.Grow(1)).Style(s.MinWidth(0))
			if paused {
				// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
				widgets.Quiet().Key("resume-queue").Style(s.Height(24)).Children(func() { ui.Text(tr("Continue sending")) }).OnClick(func() { app.C.ResumeQueue(t.ID) })
			}
		})
		for i, q := range t.Queue {
			// Messages queued grow in and those sent or removed collapse.
			ui.Row().Key(q.ID).Style(s.Align(s.Center), s.Gap(6)).Style(widgets.RowMotion).Children(func() {
				ui.Textf("%d.", i+1).Style(s.FontSize(12), s.TextColor(widgets.Muted))
				text := strings.Join(strings.Fields(appmodel.ThreadContextDisplay(q.Text)), " ")
				if n := len(q.Attachments); n > 0 {
					text += fmt.Sprintf(" · 📎 %d", n)
				}
				ui.Text(text).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"), s.FontSize(12))
				if t.Busy && !t.Loading {
					now := widgets.Quiet().Key("steer").Style(s.Width(24), s.Height(24)).Style(s.PaddingX(4)).Style(s.Justify(s.Center)).Label(tr("Steer now")).Tooltip(tr("Insert message into the current turn"))
					now.Children(func() { widgets.Icon("arrow-up", 13, widgets.Muted) })
					now.OnClick(func() { app.C.SteerQueued(t.ID, q.ID) })
				}
				edit := widgets.Quiet().Key("edit").Style(s.Width(24), s.Height(24)).Style(s.PaddingX(4)).Style(s.Justify(s.Center)).Label(tr("Edit queued message")).Tooltip(tr("Move to input to edit"))
				edit.Children(func() { widgets.Icon("edit", 13, widgets.Muted) })
				edit.OnClick(func() { app.editQueued(t.ID, q) })
				x := widgets.Quiet().Key("remove").Style(s.Width(24), s.Height(24)).Style(s.PaddingX(4)).Style(s.Justify(s.Center)).Label(tr("Delete queued message")).Tooltip(tr("Delete"))
				x.Children(func() { widgets.Icon("x", 13, widgets.Muted) })
				x.OnClick(func() { app.C.RemoveQueued(t.ID, q.ID) })
			})
		}
	})
}

// editQueued takes a message out of the queue and back into the composer,
// before what is already being written there.
func (app *App) editQueued(threadID int, q model.QueuedMessage) {
	cc := app.C
	cc.RemoveQueued(threadID, q.ID)
	text, _ := model.SplitReferenceContext(q.Text)
	if draft := strings.TrimSpace(cc.State().Draft()); draft != "" {
		text += "\n" + draft
	}
	cc.RememberDraft(text)
	cc.AddAttachments(q.Attachments)
}
