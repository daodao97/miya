package mobile

import (
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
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
			m.onMain(gen, func() {
				m.receiveAction(remote.Frame{RequestID: r.RequestID, Error: tr("Action failed: ") + err.Error()})
			})
		}
	}()
}

func (m *App) queueView(busy *ui.Memo[bool], group bool) {
	p := m.Pal
	queue := ui.NewMemoFunc(func() []model.QueuedMessage {
		return m.Viewer.Current().Queue
	}, func(a, b []model.QueuedMessage) bool {
		return slices.EqualFunc(a, b, func(a, b model.QueuedMessage) bool {
			return a.ID == b.ID && a.Text == b.Text && len(a.Attachments) == len(b.Attachments)
		})
	})
	ui.Show(func() bool { return len(queue.Get()) > 0 }, func() {
		ui.Column().Key("queue").Style(s.Width(s.Fill), s.Background(p.surface), s.BorderWidth(0.5), s.BorderColor(p.sep), s.Radius(mobileRadiusCard), s.Padding(10, 12), s.Gap(6), widgets.Reveal).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(func() string {
					if group || m.Viewer.Current().QueueSeparate {
						return fmt.Sprintf(tr("%d queued · One per turn"), len(queue.Get()))
					}
					return fmt.Sprintf(tr("%d messages queued"), len(queue.Get()))
				}).Style(s.FontSize(m.Font(13)), s.FontWeight(500), s.FontFeatures("tnum"), s.TextColor(p.muted), s.Grow(1), s.MinWidth(0)).ContentTransition(ui.ContentTransition{Numeric: true})
				ui.Show(func() bool {
					t := m.Viewer.Current()
					return !t.Busy && (t.StopRequested || t.QueueHeld)
				}, func() {
					m.pill("resume", tr("Continue sending"), false).OnClick(func() {
						defer m.Refresh()
						if t := m.Viewer.Current(); !t.Busy && (t.StopRequested || t.QueueHeld) {
							m.queueAction("drain-queue", 0)
						}
					})
				}, func() {
					ui.Show(func() bool { m.revision().Get(); return !group && len(queue.Get()) > 1 && m.State.TurnControls }, func() {
						ui.DynamicOn(func() bool { return m.Viewer.Current().QueueSeparate }, func(separate bool) {
							label, op := tr("Split turns"), "split-queue"
							if separate {
								label, op = tr("Combine"), "combine-queue"
							}
							m.pill("queue-mode", label, false).OnClick(func() {
								if q := m.Viewer.Current().Queue; len(q) > 1 {
									m.queueAction(op, q[0].ID)
								}
							})
						})
					})
				})
			})
			ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(150)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					ui.For(queue, func(q model.QueuedMessage) int { return q.ID }, func(q model.QueuedMessage) {
						m.queueRow(q, busy, group)
					})
				})
			})
		})
	})
}

func (m *App) queueRow(q model.QueuedMessage, busy *ui.Memo[bool], group bool) {
	p := m.Pal
	ui.Row().Key(q.ID).Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center)).Style(widgets.RowMotion).Children(func() {
		text := strings.Join(strings.Fields(appmodel.ThreadContextDisplay(q.Text)), " ")
		if len(q.Attachments) > 0 {
			text += fmt.Sprintf(tr(" · %d attachments"), len(q.Attachments))
		}
		ui.Text(text).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"), s.FontSize(m.Font(14)))
		ui.Show(func() bool {
			m.revision().Get()
			return !group && busy.Get() && !m.threadAwaitsUser()
		}, func() {
			b := m.phoneButton().Style(s.Width(44), s.Height(44), s.Padding(0), s.Radius(22), s.Justify(s.Center)).Label(tr("Steer queued message now"))
			b.Children(func() { widgets.Icon("arrow-up", 17, p.link) })
			b.OnClick(func() {
				defer m.Refresh()
				m.queueAction("steer-queued", q.ID)
			})
		})
		b := m.phoneButton().Style(s.Width(44), s.Height(44), s.Padding(0), s.Radius(22), s.Justify(s.Center)).Label(tr("Delete queued message"))
		b.Children(func() { widgets.Icon("x", 17, p.muted) })
		b.OnClick(func() {
			defer m.Refresh()
			m.queueAction("dequeue", q.ID)
		})
	})
}
