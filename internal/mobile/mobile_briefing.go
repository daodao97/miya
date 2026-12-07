package mobile

import (
	"encoding/json"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/automation"
	"miya/internal/remote"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

// loadPhoneBriefing asks the desktop for the daily briefing's setting, at
// most every five seconds; setPhoneBriefing changes it. The reply lands in
// m.Autos.Briefing.
func (m *App) loadPhoneBriefing() {
	a := &m.Autos
	if !m.Connected || m.Conn == nil || !m.State.AutomationBriefing || time.Since(a.BriefingRequestedAt) < 5*time.Second {
		return
	}
	a.BriefingRequestedAt = time.Now()
	conn := m.Conn
	go func() { _ = conn.Send(remote.Request{Op: "automation-briefing"}) }()
}

func (m *App) setPhoneBriefing(at string) {
	if !m.Connected || m.Conn == nil || !m.State.AutomationBriefing {
		return
	}
	body, _ := json.Marshal(automation.Request{Action: "set", Data: at})
	conn := m.Conn
	go func() { _ = conn.Send(remote.Request{Op: "automation-briefing", Automation: body}) }()
}

// ReceiveBriefing takes the desktop's reply about the daily briefing.
func (m *App) ReceiveBriefing(data json.RawMessage, message string) {
	if message != "" {
		m.Autos.Err = message
		return
	}
	var v automation.BriefingView
	if json.Unmarshal(data, &v) == nil {
		m.Autos.Briefing, m.Autos.BriefingTime = &v, v.Time
	}
}

// automationPhoneBriefing turns the daily briefing on or off and sets its
// time, under the list of automations.
func (m *App) automationPhoneBriefing() {
	a := &m.Autos
	m.loadPhoneBriefing()
	if a.Briefing == nil {
		return
	}
	// The card rises in once the desktop answers, below the automations,
	// sliding as they come and go; its time opens under the switch.
	card := widgets.Reveal
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	ui.Column().Style(s.Width(s.Fill)).Style(card).Children(func() {
		// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
		m.settingsGroup("", tr("One notice a day with the last 24 hours of runs and what needs you; nothing on a day with nothing to say"), func() {
			on := a.Briefing.Time != ""
			m.settingsSwitchRow("on", tr("Daily briefing"), &on, tr("Daily briefing"), !m.Connected, func() {
				at := ""
				if on {
					at = textutil.FirstNonEmpty(a.BriefingTime, "09:00")
				}
				m.setPhoneBriefing(at)
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if on {
				m.settingsSeparator()
				ui.Row().Key("briefing-time").Style(s.Width(s.Fill), s.Padding(10, 16), s.Gap(10), s.Align(s.Center)).Style(widgets.Disclosure).Children(func() {
					input := m.mobileInput("time", &a.BriefingTime, tr("Briefing time"), "09:00", true).ReturnKey(ui.ReturnDone)
					input.Style(s.Grow(1), s.MinWidth(0))
					canSave := m.Connected && a.BriefingTime != a.Briefing.Time
					// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
					// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
					{
						onActivate := func() {
							if canSave {
								m.setPhoneBriefing(a.BriefingTime)
							}
						}
						m.ApprovalButton("save", tr("Save"), true, !canSave).OnClick(onActivate)
						input.OnSubmit(onActivate)
					}
				})
			}
		})
	})
}
