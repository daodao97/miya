package mobile

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/automation"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

type mobileAutomations struct {
	// Briefing is the daily briefing's setting and BriefingTime the time
	// being typed; BriefingRequestedAt throttles loadPhoneBriefing.
	Briefing            *automation.BriefingView
	BriefingTime        string
	BriefingRequestedAt time.Time

	Form             mobileAutomationForm
	List             []automation.View
	Detail           string
	Loaded           bool
	Loading          bool
	RequestedAt      time.Time
	Err              string
	InstructionsOpen bool
	openRuns         map[string]bool
	RunRequest       string
	RunID            string
	RunRequestedAt   time.Time
	runErr           string
	// ReviewBusy marks a review decision on its way; reviewNotes hold what
	// the person types to go with each.
	ReviewBusy  bool
	reviewNotes map[string]*string
}

func (m *App) runPhoneAutomation(id string) {
	a := &m.Autos
	if a.RunRequest != "" || !m.Connected || m.Conn == nil || !m.State.AutomationRun {
		return
	}
	for _, v := range a.List {
		if v.ID == id && v.Running {
			return
		}
	}
	a.RunRequestedAt = time.Now()
	a.RunRequest, a.RunID, a.runErr = fmt.Sprint(a.RunRequestedAt.UnixNano()), id, ""
	request := remote.Request{Op: "automation-run", AutomationID: id, RequestID: a.RunRequest}
	conn, gen := m.Conn, m.Generation
	go func() {
		if err := conn.Send(request); err != nil {
			m.onMain(gen, func() {
				if m.Conn == conn && a.RunRequest == request.RequestID {
					a.RunRequest, a.runErr = "", tr("Failed to send. Refresh to check run status: ")+err.Error()
				}
			})
		}
	}()
}

func (m *App) ReceiveAutomationRun(data json.RawMessage, message string) {
	var result phoneproto.AutomationRunResult
	if json.Unmarshal(data, &result) != nil || result.RequestID == "" || result.RequestID != m.Autos.RunRequest {
		return
	}
	a := &m.Autos
	a.RunRequest, a.runErr = "", message
	if result.List != nil {
		a.List, a.Loaded, a.Err = result.List, true, ""
	}
	a.RequestedAt = time.Time{}
}

func (m *App) interruptAutomationRequest() {
	m.InterruptCollaborationRequests()
	m.InterruptAutomationForm()
	if m.Autos.RunRequest != "" {
		m.Autos.RunRequest, m.Autos.runErr = "", tr("Disconnected. Refresh to check run status.")
	}
	m.Autos.ReviewBusy = false
}

func (m *App) loadPhoneAutomations() {
	if m.Autos.Loading || !m.Connected || m.Conn == nil || !m.State.Automations {
		return
	}
	m.Autos.Loading, m.Autos.RequestedAt = true, time.Now()
	conn, gen := m.Conn, m.Generation
	go func() {
		if err := conn.Send(remote.Request{Op: "automations"}); err != nil {
			m.onMain(gen, func() {
				if m.Conn == conn {
					m.Autos.Loading, m.Autos.Err = false, tr("Failed to load: ")+err.Error()
				}
			})
		}
	}()
}

func (m *App) ReceiveAutomations(data json.RawMessage, message string) {
	m.Autos.Loading = false
	if message != "" {
		m.Autos.Err = message
		return
	}
	var list []automation.View
	if err := json.Unmarshal(data, &list); err != nil {
		m.Autos.Err = tr("Failed to load automation data. Try again.")
		return
	}
	m.Autos.List, m.Autos.Loaded, m.Autos.Err = list, true, ""
}

func (m *App) automationsPage(detail bool) {
	widgets.TimedView(func() { m.revision().Get() }, func(after func(time.Duration)) {

		p, a := m.Pal, &m.Autos
		if a.RunRequest != "" && time.Since(a.RunRequestedAt) > 30*time.Second {
			a.RunRequest, a.runErr = "", tr("Request timed out. Refresh to check run status.")
			a.RequestedAt = time.Time{}
		}
		if m.Router().Path() != "/thread" && !m.Router().Transitioning() && m.Open != 0 {
			m.leave()
		}
		if a.Loading && time.Since(a.RequestedAt) > 10*time.Second {
			a.Loading, a.Err = false, tr("Read timed out. Try again.")
			a.RequestedAt = time.Now()
		}
		if time.Since(a.RequestedAt) >= 5*time.Second {
			m.loadPhoneAutomations()
		}
		if m.Connected && m.State.Automations {
			// TODO(mygo 1.0): after(d) asked for a frame later; after(d, fn) runs fn then (returning a cancel func): change state in fn
			after(time.Second)
		}
		path, title, trailingCount := "/automations", tr("Automations"), 2
		if detail {
			path, title, trailingCount = "/automation", tr("Automation details"), 1
		}
		m.navBar(navBarOptions{
			Path:          path,
			Title:         title,
			TrailingCount: trailingCount,
			Trailing: func() {
				m.navAction("refresh", tr("Refresh automations"), "refresh").Disabled(!m.Connected || !m.State.Automations || a.Loading).OnClick(func() {
					defer m.Refresh()
					m.loadPhoneAutomations()
				})
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				m.navAction("create", tr("New automation"), "plus").Disabled(!m.Connected || !m.State.AutomationCreate).OnClick(func() {
					defer m.Refresh()
					if !detail {
						m.OpenAutomationCreate()
					}
				})
			},
		})
		ui.ScrollView().Key("automations-content").Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(16, 16, 28, 16), s.Gap(16)).Children(func() {
				// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				switch {
				case !m.Connected:
					message := tr("Connect to your desktop to view automations.")
					if a.Loaded {
						message = tr("Disconnected. Showing the last synced content.")
					}
					// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(message).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted))
				case !m.State.Automations:
					m.automationPhoneEmpty(tr("Desktop update required"), tr("Update to view automations. If already updated, try again shortly."))
					return
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if a.Err != "" {
					// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(a.Err).Style(s.FontSize(m.Font(14)), s.TextColor(widgets.Danger))
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if !detail && m.Connected && !m.State.AutomationCreate {
					// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(tr("Update the desktop app to create automations on your phone")).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted))
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if !a.Loaded {
					if a.Loading {
						ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
							ui.Spinner()
							// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(tr("Loading…")).Style(s.TextColor(p.muted))
						})
					}
					return
				}
				if detail {
					for _, v := range a.List {
						if v.ID == a.Detail {
							m.automationPhoneDetail(v)
							return
						}
					}
					// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(tr("This automation was deleted")).Style(s.TextColor(p.muted))
					return
				}
				if len(a.List) == 0 {
					message := tr("Tap the top-right button to create a task and schedule.")
					if !m.State.AutomationCreate {
						message = tr("Create one on your desktop or in a conversation.")
					}
					m.automationPhoneEmpty(tr("No automations yet"), message)
					return
				}
				// TODO(mygo 1.0): automationPhoneAttention no longer takes a context: give the key to the element it makes with .Key
				m.automationPhoneAttention(a.List)
				ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
					for _, v := range a.List {
						// TODO(mygo 1.0): automationPhoneRow no longer takes a context: give the key to the element it makes with .Key
						m.automationPhoneRow(v)
					}
				})
				// TODO(mygo 1.0): automationPhoneBriefing no longer takes a context: give the key to the element it makes with .Key
				m.automationPhoneBriefing()
			})
		})
	})
}

func (m *App) automationPhoneEmpty(title, text string) {
	p := m.Pal
	ui.Column().Style(s.Width(s.Fill), s.MinHeight(280), s.Gap(12), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		widgets.Icon("clock", 30, p.muted)
		// TODO(mygo 1.0): .FontSize(m.Font(18)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(title).Style(s.FontSize(m.Font(18)), s.FontWeight(600), s.TextAlign(s.Center))
		// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(text).Style(s.MaxWidth(280), s.FontSize(m.Font(14)), s.TextColor(p.muted), s.TextAlign(s.Center), s.LineHeight(1.5))
	})
}

// automationPhoneRow is one automation as a card: who runs it where, when
// it wakes, and how it last went.
func (m *App) automationPhoneRow(v automation.View) {
	p := m.Pal
	// A card: it shrinks under a finger, and comes, goes and makes room as
	// a table's row.
	// TODO(mygo 1.0): .Background(m.groupedSurface()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	b := m.phoneCard().Style(s.Width(s.Fill), s.Direction(s.Vertical), s.Align(s.Start), s.Padding(16), s.Gap(12), s.Radius(mobileRadiusGroup), s.Background(m.groupedSurface())).Label(v.Name).Style(widgets.RowMotion)
	label, color := tr("Not run yet"), p.muted
	last, has := widgets.LastAutomationRun(v)
	switch {
	case v.Running:
		label, color = tr("Running"), p.link
	case !v.Enabled:
		label = tr("Paused")
	case has:
		label, color = automation.ResultLabel(last.Result), m.automationPhoneRunColor(last.Result)
	}
	b.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): .Background(m.settingsBackground()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			tile := ui.Box().Style(s.Width(40), s.Height(40), s.NoShrink(true), s.Radius(mobileRadiusControl), s.Background(m.settingsBackground()), s.Align(s.Center), s.Justify(s.Center))
			if !v.Enabled {
				// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
				tile.Style(ui.LiveOpacity(0.5))
			}
			tile.Children(func() { widgets.AgentIcon(v.Agent, 21) })
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
				// TODO(mygo 1.0): .FontSize(m.Font(17)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				name := ui.Text(v.Name).Style(s.FontSize(m.Font(17)), s.FontWeight(600), s.MaxLines(2))
				if !v.Enabled {
					// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
					name.Style(s.TextColor(p.muted))
				}
				// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.automationPhoneProject(v)+" · "+appmodel.AgentName(v.Agent)).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted), s.MaxLines(1))
			})
			widgets.Icon("chevron-right", 14, p.muted)
		})
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Start)).Children(func() {
			widgets.Icon("clock", 14, p.muted).Style(s.Margin(3, 0, 0, 0))
			// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(automationPhoneWhen(v)).Style(s.FontSize(m.Font(14)), s.LineHeight(1.4), s.Grow(1), s.MinWidth(0), s.MaxLines(3))
		})
		m.hairline()
		ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
			next := ""
			if v.Enabled {
				next = automationPhoneNext(v)
			}
			// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(next).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted), s.Grow(1), s.MinWidth(0), s.MaxLines(2))
			// TODO(mygo 1.0): .Background(m.settingsBackground()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(s.NoShrink(true), s.Gap(6), s.Padding(4, 10), s.Radius(999), s.Background(m.settingsBackground()), s.Align(s.Center)).Children(func() {
				if v.Running {
					// TODO(mygo 1.0): .FontSize(m.Font(10)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Spinner().Style(s.FontSize(m.Font(10)))
				} else {
					widgets.Dot(color, 7)
				}
				// TODO(mygo 1.0): .FontSize(m.Font(12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(label).Style(s.FontSize(m.Font(12)), s.FontWeight(500), s.TextColor(color), s.SingleLine(true))
			})
		})
	})
	// TODO(mygo 1.0): this handler changes m.Autos.Detail, m.Autos.InstructionsOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	b.OnClick(func() {
		defer m.Refresh()
		m.Autos.Detail, m.Autos.InstructionsOpen = v.ID, false
		m.Router().Push("/automation")
	})
}

func automationPhoneNext(v automation.View) string {
	if !v.Enabled {
		return tr("Paused")
	}
	if v.Next.IsZero() && v.Schedule == "" && len(v.Triggers) > 0 {
		return tr("Waiting for a trigger")
	}
	if v.Next.IsZero() {
		return tr("Next run not scheduled")
	}
	return tr("Next ") + v.Next.Format("01/02 15:04")
}

func (m *App) automationPhoneProject(v automation.View) string {
	for _, p := range m.State.Projects {
		if p.Path == v.Project {
			return p.Name
		}
	}
	return filepath.Base(v.Project)
}

func (m *App) automationPhoneDetail(v automation.View) {

	p := m.Pal
	ui.Column().Style(s.Width(s.Fill), s.Padding(0, 4, 0, 4), s.Gap(6)).Children(func() {
		// TODO(mygo 1.0): .FontSize(m.Font(26)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(v.Name).Style(s.FontSize(m.Font(26)), s.FontWeight(700))
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			widgets.AgentIcon(v.Agent, 16)
			// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(m.automationPhoneProject(v)+" · "+appmodel.AgentName(v.Agent)).Style(s.FontSize(m.Font(14)), s.TextColor(p.muted))
		})
	})
	// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
	m.settingsGroup("", "", func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(14, 16), s.Gap(10)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("Next run")).Style(s.Grow(1), s.FontSize(m.Font(13)), s.TextColor(p.muted))
				status := tr("Enabled")
				if !v.Enabled {
					status = tr("Paused")
				}
				if v.Running {
					status = tr("Running")
					// TODO(mygo 1.0): .FontSize(m.Font(12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Spinner().Style(s.FontSize(m.Font(12)))
				}
				// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(status).Style(s.FontSize(m.Font(13)), s.FontWeight(500), s.TextColor(p.muted))
			})
			if v.Enabled && !v.Next.IsZero() {
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10), s.Align(s.Baseline)).Children(func() {
					// TODO(mygo 1.0): .FontSize(m.Font(32)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(v.Next.Format("15:04")).Style(s.FontSize(m.Font(32)), s.FontWeight(600))
					// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Textf(tr("%d/%d %s"), v.Next.Month(), v.Next.Day(), tr(automation.WeekdayNames[v.Next.Weekday()])).Style(s.FontSize(m.Font(14)), s.TextColor(p.muted))
				})
			}
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				widgets.Icon("clock", 14, p.muted)
				// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(automationPhoneWhen(v)).Style(s.FontSize(m.Font(14)), s.TextColor(p.muted))
			})
			label := tr("Run now")
			if v.Running {
				label = tr("Running")
			} else if m.Autos.RunRequest != "" && m.Autos.RunID == v.ID {
				label = tr("Starting…")
			}
			m.primaryActionButton("run", label, !m.Connected || !m.State.AutomationRun || v.Running || m.Autos.RunRequest != "").OnClick(func() {
				defer m.Refresh()
				m.runPhoneAutomation(v.ID)
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if m.Connected && !m.State.AutomationRun {
				// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("Update the desktop app to run now")).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted))
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if m.Autos.RunID == v.ID && m.Autos.runErr != "" {
				// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.Autos.runErr).Style(s.FontSize(m.Font(13)), s.TextColor(p.danger))
			}
		})
	})
	// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
	m.settingsGroup("", "", func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(14, 16), s.Gap(10)).Children(func() {
			long := len([]rune(v.Instructions)) > 100 || strings.Count(v.Instructions, "\n") > 2
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if long {
				label := tr("Expand instructions")
				if m.Autos.InstructionsOpen {
					label = tr("Collapse instructions")
				}
				// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
				b := m.phoneButton().Style(s.Width(s.Fill), s.Padding(0), s.Background(s.Transparent)).Label(label)
				b.Children(func() {
					// TODO(mygo 1.0): .FontSize(m.Font(16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(tr("Task instructions")).Style(s.Grow(1), s.FontSize(m.Font(16)), s.FontWeight(600))
					// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
					widgets.Turn(widgets.Icon("chevron-down", 14, p.muted).Key("chevron"), m.Autos.InstructionsOpen, 180)
				})
				// TODO(mygo 1.0): this handler changes m.Autos.InstructionsOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				b.OnClick(func() {
					defer m.Refresh()
					m.Autos.InstructionsOpen = !m.Autos.InstructionsOpen
				})
			} else {
				// TODO(mygo 1.0): .FontSize(m.Font(16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("Task instructions")).Style(s.FontSize(m.Font(16)), s.FontWeight(600))
			}
			// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			body := ui.Text(msgfmt.NativeText(v.Instructions)).Style(s.FontSize(m.Font(15)), s.LineHeight(1.55)).Selectable()
			if long && !m.Autos.InstructionsOpen {
				// TODO(mygo 1.0): .MaxLines is an attribute now: put s.MaxLines(…) in the element's Style, given a signal or a function of the state
				body.Style(s.MaxLines(3))
			}
			if v.Check != "" {
				// TODO(mygo 1.0): .Background(m.groupedFieldBackground(true)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(6), s.Radius(mobileRadiusControl), s.Background(m.groupedFieldBackground(true))).Children(func() {
					// TODO(mygo 1.0): .FontSize(m.Font(12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Textf(tr("Completion criteria · Up to %d turns"), v.Rounds).Style(s.FontSize(m.Font(12)), s.TextColor(p.muted))
					// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(v.Check).Style(s.FontSize(m.Font(13)), s.Font(widgets.MonoFont)).Selectable()
				})
			}
		})
	})

	// TODO(mygo 1.0): automationPhoneReviews no longer takes a context: give the key to the element it makes with .Key
	m.automationPhoneReviews(v)
	runsTitle := tr("Run history")
	if len(v.Runs) > 0 {
		runsTitle += " · " + fmt.Sprintf(tr("%d runs"), len(v.Runs))
	}
	// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
	m.settingsGroup(runsTitle, "", func() {
		if len(v.Runs) == 0 {
			ui.Row().Style(s.Width(s.Fill), s.MinHeight(52), s.Padding(12, 16), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("No runs yet")).Style(s.FontSize(m.Font(15)), s.TextColor(p.muted))
			})
			return
		}
		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			for i := len(v.Runs) - 1; i >= 0; i-- {
				// TODO(mygo 1.0): automationPhoneRun no longer takes a context: give the key to the element it makes with .Key
				m.automationPhoneRun(v, v.Runs[i], v.Running && i == len(v.Runs)-1)
				if i > 0 {
					// TODO(mygo 1.0): settingsSeparator no longer takes a context: give the key to the element it makes with .Key
					m.settingsSeparator()
				}
			}
		})
	})
}

func (m *App) automationPhoneRunColor(result string) s.Color {
	switch result {
	case automation.Passed:
		return m.Pal.ok
	case automation.Failed, automation.Interrupted:
		return m.Pal.warn
	default:
		return m.Pal.muted
	}
}

func (m *App) automationPhoneRun(v automation.View, r automation.Run, running bool) {

	p := m.Pal
	key := v.ID + ":" + r.Started.Format(time.RFC3339Nano)
	expanded := m.Autos.openRuns[key]
	summary := r.Summary
	if r.Report != nil {
		summary = textutil.FirstNonEmpty(summary, r.Report.Summary)
	}
	hasDetails := false
	if report := r.Report; report != nil {
		hasDetails = report.Summary != "" && strings.TrimSpace(report.Summary) != strings.TrimSpace(summary) ||
			len(report.Findings)+len(report.Metrics)+len(report.Artifacts) > 0 || report.NeedsUser
	}
	expandable := hasDetails || len([]rune(summary)) > 60 || strings.Contains(summary, "\n")
	// Runs slide as one above them opens or closes its report.
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	ui.Column().Style(s.Width(s.Fill), s.Padding(12, 16), s.Gap(8)).Style(widgets.Follow).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
			meta := r.Started.Format("01/02 15:04")
			if r.Rounds > 1 {
				meta += fmt.Sprintf(tr(" · Turn %d/%d"), max(r.Round, 1), r.Rounds)
			}
			meta += automation.VerdictLabel(r.Verdict) + automation.CoverageLabel(r) + automation.RefusedLabel(r)
			if r.Quiet {
				meta += tr(" · Nothing new, not notified")
			}
			// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(meta).Style(s.Grow(1), s.MinWidth(0), s.FontSize(m.Font(13)), s.TextColor(p.muted))
			label := automation.ResultLabel(r.Result)
			if running {
				label = tr("Running")
				// TODO(mygo 1.0): .FontSize(m.Font(12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Spinner().Style(s.FontSize(m.Font(12)))
			} else {
				// TODO(mygo 1.0): .Background(m.automationPhoneRunColor(r.Result)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(s.Width(5), s.Height(5), s.Radius(2.5), s.Background(m.automationPhoneRunColor(r.Result)))
			}
			// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(label).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted))
		})
		if label := automation.WorktreeLabel(r); label != "" {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
				widgets.Icon("git-branch", 13, p.muted)
				// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(label).Style(s.Grow(1), s.MinWidth(0), s.FontSize(m.Font(13)), s.TextColor(p.muted))
			})
		}
		if summary != "" {
			// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			t := ui.Text(msgfmt.NativeText(summary)).Style(s.FontSize(m.Font(15)), s.LineHeight(1.5)).Selectable()
			if expandable && !expanded {
				// TODO(mygo 1.0): .MaxLines is an attribute now: put s.MaxLines(…) in the element's Style, given a signal or a function of the state
				t.Style(s.MaxLines(2))
			}
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if expanded && r.Report != nil {
			// The report opens down under the summary; what follows it in
			// the run, and the runs after, slide with it.
			report := r.Report
			ui.Column().Key("report").Style(s.Width(s.Fill), s.Gap(10)).Style(widgets.Disclosure).Children(func() {
				if report.Summary != "" && strings.TrimSpace(report.Summary) != strings.TrimSpace(summary) {
					// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(msgfmt.NativeText(report.Summary)).Style(s.FontSize(m.Font(14)), s.LineHeight(1.6)).Selectable()
				}
				for _, finding := range report.Findings {
					ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Start)).Children(func() {
						// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("•").Style(s.FontSize(m.Font(14)), s.TextColor(p.muted))
						// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(msgfmt.NativeText(finding)).Style(s.Grow(1), s.MinWidth(0), s.FontSize(m.Font(14)), s.LineHeight(1.6)).Selectable()
					})
				}
				for _, metric := range report.Metrics {
					// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(msgfmt.NativeText(metric.Text())).Style(s.FontSize(m.Font(14))).Selectable()
				}
				for _, artifact := range report.Artifacts {
					// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(msgfmt.NativeText(artifact)).Style(s.FontSize(m.Font(14)), s.TextColor(p.muted)).Selectable()
				}
				if report.NeedsUser {
					// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(p.warn) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(tr("Needs your attention")).Style(s.FontSize(m.Font(14)), s.TextColor(p.warn))
				}
			})
		}
		ui.Row().Key("run-actions").Style(s.Width(s.Fill), s.Wrap(true), s.Gap(24)).Style(widgets.Follow).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if expandable {
				label := tr("View result")
				if expanded {
					label = tr("Collapse result")
				}
				// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
				b := m.phoneButton().Style(s.Padding(0), s.Gap(6), s.Background(s.Transparent)).Label(label)
				b.Children(func() {
					// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(label).Style(s.FontSize(m.Font(14))).ContentTransition(ui.ContentTransition{})
					// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
					widgets.Turn(widgets.Icon("chevron-down", 12, p.muted).Key("chevron"), expanded, 180)
				})
				// TODO(mygo 1.0): this handler changes m.Autos.openRuns, m.Autos.openRuns[key], which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				b.OnClick(func() {
					defer m.Refresh()
					if m.Autos.openRuns == nil {
						m.Autos.openRuns = map[string]bool{}
					}
					m.Autos.openRuns[key] = !expanded
				})
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if t, ok := m.AutomationRunThread(v, r); ok {
				// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
				b := m.phoneButton().Style(s.Padding(0), s.Gap(6), s.Background(s.Transparent)).Label(tr("Open run conversation"))
				b.Children(func() {
					widgets.Icon("message-circle", 14, p.muted)
					// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(tr("Open conversation")).Style(s.FontSize(m.Font(14)))
				})
				b.OnClick(func() {
					defer m.Refresh()
					m.OpenThread(t)
				})
			} else if r.Thread != 0 || r.ServerID != "" {
				// TODO(mygo 1.0): .FontSize(m.Font(12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("Conversation unavailable")).Style(s.AlignSelf(s.Center), s.FontSize(m.Font(12)), s.TextColor(p.muted))
			}
		})
	})
}

func (m *App) AutomationRunThread(v automation.View, r automation.Run) (model.Thread, bool) {
	workspace := automation.Workspace(v.Project, r)
	for _, p := range m.State.Projects {
		if p.Path != workspace {
			continue
		}
		for _, t := range p.Threads {
			if model.ThreadAgent(t) != textutil.FirstNonEmpty(v.Agent, m.defaultAgent()) {
				continue
			}
			if r.ServerID != "" && t.ServerID == r.ServerID || r.ServerID == "" && r.Thread != 0 && t.ID == r.Thread {
				return t, true
			}
		}
	}
	return model.Thread{}, false
}

// automationPhoneWhen says when an automation wakes: its schedule and
// triggers, as the desktop service describes them.
func automationPhoneWhen(v automation.View) string {
	if v.ScheduleText != "" {
		return v.ScheduleText
	}
	return automation.DescribeCron(v.Schedule)
}

// automationPhoneAttention lists what the automations wait for the person
// about, above the list; each opens its automation.
func (m *App) automationPhoneAttention(list []automation.View) {
	items := automation.NeedsAttention(list)
	if len(items) == 0 {
		return
	}
	p := m.Pal
	// TODO(mygo 1.0): .Background(m.groupedSurface()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	ui.Column().Style(s.Width(s.Fill), s.Padding(14, 16), s.Gap(10), s.Radius(mobileRadiusGroup), s.Background(m.groupedSurface())).Style(widgets.Reveal).Children(func() {
		// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(p.warn) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(tr("Needs you")+" · "+fmt.Sprint(len(items))).Style(s.FontSize(m.Font(13)), s.FontWeight(600), s.TextColor(p.warn))
		for _, it := range items {
			// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
			b := m.phoneButton().Style(s.Width(s.Fill), s.Direction(s.Vertical), s.Align(s.Start), s.Padding(0), s.Gap(2), s.Background(s.Transparent)).Label(it.Name)
			b.Children(func() {
				// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(it.Name+" · "+automation.AttentionLabel(it.Kind)).Style(s.FontSize(m.Font(15)), s.FontWeight(500), s.MaxLines(1))
				if it.Detail != "" {
					// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(it.Detail).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted), s.MaxLines(2))
				}
			})
			// TODO(mygo 1.0): this handler changes m.Autos.Detail, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			b.OnClick(func() {
				defer m.Refresh()
				m.Autos.Detail = it.ID
				m.Router().Push("/automation")
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !it.Run.IsZero() && m.State.AutomationReview {
				// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
				h := m.phoneButton().Style(s.Padding(0), s.Background(s.Transparent)).Label(tr("Mark handled"))
				h.Children(func() {
					// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(p.warn) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(tr("Mark handled")).Style(s.FontSize(m.Font(13)), s.TextColor(p.warn))
				})
				h.OnClick(func() {
					defer m.Refresh()
					m.sendPhoneHandled(it.ID, it.Run)
				})
			}
		}
	})
}
