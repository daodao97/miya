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
	queue := ui.Column().Key("queue").Style(s.Width(s.Fill), s.Background(p.surface), s.BorderWidth(0.5), s.BorderColor(p.sep), s.Radius(mobileRadiusCard), s.Padding(10, 12), s.Gap(6)).Style(widgets.Reveal)
	queue.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text(func() string { return fmt.Sprintf(tr("%d messages queued"), len(m.Viewer.Current().Queue)) }).Style(s.FontSize(m.Font(13)), s.FontWeight(500), s.TextColor(p.muted), s.Grow(1)).ContentTransition(ui.ContentTransition{Numeric: true})
			m.pill("resume", tr("Continue sending"), false).OnClick(func() {
				defer m.Refresh()
				if !t.Busy && t.StopRequested {
					m.queueAction("drain-queue", 0)
				}
			})
		})
		ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(150)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				for _, q := range t.Queue {
					ui.Row().Key(q.ID).Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center)).Style(widgets.RowMotion).Children(func() {
						text := strings.Join(strings.Fields(appmodel.ThreadContextDisplay(q.Text)), " ")
						if len(q.Attachments) > 0 {
							text += fmt.Sprintf(tr(" · %d attachments"), len(q.Attachments))
						}
						ui.Text(text).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"), s.FontSize(m.Font(14)))
						if t.Busy {
							b := m.phoneButton().Style(s.Width(44), s.Height(44), s.Padding(0), s.Radius(22), s.Justify(s.Center)).Label(tr("Steer queued message now"))
							b.Children(func() { widgets.Icon("arrow-up", 17, p.link) })
							b.OnClick(func() {
								defer m.Refresh()
								m.queueAction("steer-queued", q.ID)
							})
						}
						b := m.phoneButton().Style(s.Width(44), s.Height(44), s.Padding(0), s.Radius(22), s.Justify(s.Center)).Label(tr("Delete queued message"))
						b.Children(func() { widgets.Icon("x", 17, p.muted) })
						b.OnClick(func() {
							defer m.Refresh()
							m.queueAction("dequeue", q.ID)
						})
					})
				}
			})
		})
	})
}
