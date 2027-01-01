package desktopui

import (
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	"miya/internal/widgets"
)

// queueView keeps queued controls mounted while the current reply streams.
func (app *App) queueView(threadID int, group bool) {
	current := func() model.Thread {
		app.track()
		return app.C.Current()
	}
	queue := ui.NewMemoFunc(func() []model.QueuedMessage {
		return current().Queue
	}, func(a, b []model.QueuedMessage) bool {
		return slices.EqualFunc(a, b, func(a, b model.QueuedMessage) bool {
			return a.ID == b.ID && a.Text == b.Text && slices.Equal(a.Attachments, b.Attachments)
		})
	})
	paused := ui.NewMemo(func() bool {
		t := current()
		return !t.Busy && (t.StopRequested || t.QueueHeld)
	})
	canSteer := ui.NewMemo(func() bool {
		t := current()
		return !group && t.AgentDevice.ID == "" && t.Busy && !t.Loading && !app.threadAwaitsUser(t)
	})
	ui.Show(func() bool { return len(queue.Get()) > 0 }, func() {
		ui.Column().Key("queue").Style(s.Gap(4), s.Padding(8, 10), s.Background(widgets.Subtle), s.BorderWidth(1), s.BorderColor(widgets.Line), s.Radius(12), widgets.Reveal).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				widgets.Icon("clock", 13, widgets.Muted)
				ui.Text(func() string {
					count := len(queue.Get())
					if paused.Get() {
						return fmt.Sprintf(tr("%d queued · Sending paused"), count)
					}
					if group || current().QueueSeparate {
						return fmt.Sprintf(tr("%d queued · One per turn"), count)
					}
					return fmt.Sprintf(tr("%d queued · Sent together when the current turn ends"), count)
				}).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12), s.TextColor(widgets.Muted))
				ui.Show(func() bool {
					st := app.C.State()
					return !group && len(queue.Get()) > 1 && (st.Remote == nil || st.TurnControls)
				}, func() {
					label := func() string {
						if current().QueueSeparate {
							return tr("Combine")
						}
						return tr("Split turns")
					}
					widgets.Quiet().Key("queue-mode").Label(label).Style(s.Height(24), widgets.HoverColors).Children(func() { ui.Text(label) }).OnClick(func() {
						t := current()
						if t.ID == threadID && len(t.Queue) > 1 {
							app.C.SetQueueSeparate(threadID, t.Queue[0].ID, !t.QueueSeparate)
						}
					})
				})
				ui.Show(paused, func() {
					widgets.Quiet().Key("resume-queue").Style(s.Height(24)).Children(func() { ui.Text(tr("Continue sending")) }).OnClick(func() { app.C.ResumeQueue(threadID) })
				})
			})
			type queueRow struct {
				model.QueuedMessage
				number int
			}
			ui.ForStore(func() []queueRow {
				messages := queue.Get()
				rows := make([]queueRow, len(messages))
				for i, q := range messages {
					rows[i] = queueRow{q, i + 1}
				}
				return rows
			}, func(q queueRow) int { return q.ID }, func(row *ui.Store[queueRow]) {
				id := row.Peek().ID
				ui.Row().Style(s.Align(s.Center), s.Gap(6), widgets.RowMotion).Children(func() {
					ui.Text(func() string { return fmt.Sprintf("%d.", row.Get().number) }).Style(s.FontSize(12), s.TextColor(widgets.Muted))
					ui.Text(func() string {
						q := row.Get()
						text := strings.Join(strings.Fields(appmodel.ThreadContextDisplay(q.Text)), " ")
						if n := len(q.Attachments); n > 0 {
							text += fmt.Sprintf(" · 📎 %d", n)
						}
						return text
					}).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"), s.FontSize(12))
					ui.Show(canSteer, func() {
						now := widgets.Quiet().Key("steer").Style(s.Width(24), s.Height(24), s.PaddingX(4), s.Justify(s.Center)).Label(tr("Steer now")).Tooltip(tr("Insert message into the current turn"))
						now.Children(func() { widgets.Icon("arrow-up", 13, widgets.Muted) })
						now.OnClick(func() { app.C.SteerQueued(threadID, id) })
					})
					edit := widgets.Quiet().Key("edit").Style(s.Width(24), s.Height(24), s.PaddingX(4), s.Justify(s.Center)).Label(tr("Edit queued message")).Tooltip(tr("Move to input to edit"))
					edit.Children(func() { widgets.Icon("edit", 13, widgets.Muted) })
					edit.OnClick(func() { app.editQueued(threadID, row.Peek().QueuedMessage) })
					remove := widgets.Quiet().Key("remove").Style(s.Width(24), s.Height(24), s.PaddingX(4), s.Justify(s.Center)).Label(tr("Delete queued message")).Tooltip(tr("Delete"))
					remove.Children(func() { widgets.Icon("x", 13, widgets.Muted) })
					remove.OnClick(func() { app.C.RemoveQueued(threadID, id) })
				})
			})
		})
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
