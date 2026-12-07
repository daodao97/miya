package mobile

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/remote"
	"miya/internal/widgets"
)

func (m *App) queueAction(op string, id int) {
	if m.Conn == nil {
		m.SendErr = m.disconnectedSendError()
		return
	}
	r := m.ThreadRequest(op, m.Open)
	r.QueuedID = id
	m.sendPhoneAction(r)
}

func (m *App) sendPhoneAction(r remote.Request) {
	conn, gen := m.Conn, m.Generation
	if conn == nil {
		m.SendErr = m.disconnectedSendError()
		return
	}
	go func() {
		if err := conn.Send(r); err != nil {
			m.onMain(gen, func() { m.SendErr = tr("Action failed: ") + err.Error() })
		}
	}()
}

func (m *App) queueView() {
	t := m.Viewer.Current()
	if len(t.Queue) == 0 {
		return
	}
	p := m.Pal
	// The queue rises into place over the composer as a message waits;
	// its messages come and go as table rows, the count rolling.
	// TODO(mygo 1.0): .Background(p.surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(p.sep) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(…), s.BorderColor(…), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	queue := ui.Column().Key("queue").Style(s.Width(s.Fill), s.Background(p.surface), s.BorderWidth(0.5), s.BorderColor(p.sep), s.Radius(mobileRadiusCard), s.Padding(10, 12), s.Gap(6)).Transition(widgets.Reveal)
	// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
	count := ui.Local(queue, "count", func() int { return len(t.Queue) })
	down := len(t.Queue) < *count
	*count = len(t.Queue)
	queue.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf(tr("%d messages queued"), len(t.Queue)).Style(s.FontSize(m.Font(13)), s.FontWeight(500), s.TextColor(p.muted), s.Grow(1)).ContentTransition(ui.ContentTransition{Numeric: true, Down: down})
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			if !t.Busy && t.StopRequested && m.pill("resume", tr("Continue sending"), false).Clicked() {
				m.queueAction("drain-queue", 0)
			}
		})
		ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(150)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for _, q := range t.Queue {
					ui.Row().Key(q.ID).Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center)).Transition(widgets.RowMotion).Children(func() {
						text := strings.Join(strings.Fields(appmodel.ThreadContextDisplay(q.Text)), " ")
						if len(q.Attachments) > 0 {
							text += fmt.Sprintf(tr(" · %d attachments"), len(q.Attachments))
						}
						// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(text).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"), s.FontSize(m.Font(14)))
						if t.Busy {
							// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
							b := m.phoneButton().Style(s.Width(44), s.Height(44), s.Padding(0), s.Radius(22), s.Justify(s.Center)).Label(tr("Steer queued message now"))
							b.Children(func() { widgets.Icon("arrow-up", 17, p.link) })
							b.OnClick(func() {
								m.queueAction("steer-queued", q.ID)
							})
						}
						// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
						b := m.phoneButton().Style(s.Width(44), s.Height(44), s.Padding(0), s.Radius(22), s.Justify(s.Center)).Label(tr("Delete queued message"))
						b.Children(func() { widgets.Icon("x", 17, p.muted) })
						b.OnClick(func() {
							m.queueAction("dequeue", q.ID)
						})
					})
				}
			})
		})
	})
}
