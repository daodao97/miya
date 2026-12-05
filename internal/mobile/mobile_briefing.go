package mobile

import (
	"encoding/json"
	"time"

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
func (m *App) automationPhoneBriefing(c *ui.Context) {
	a := &m.Autos
	m.loadPhoneBriefing()
	if a.Briefing == nil {
		return
	}
	// The card rises in once the desktop answers, below the automations,
	// sliding as they come and go; its time opens under the switch.
	card := widgets.Reveal
	card.Position = true
	ui.Column(c).FillWidth().Transition(card).Children(func() {
		m.settingsGroup(c.Key("briefing-group"), "", tr("One notice a day with the last 24 hours of runs and what needs you; nothing on a day with nothing to say"), func() {
			on := a.Briefing.Time != ""
			if m.settingsSwitchRow(c, "on", tr("Daily briefing"), &on, tr("Daily briefing"), !m.Connected) {
				at := ""
				if on {
					at = textutil.FirstNonEmpty(a.BriefingTime, "09:00")
				}
				m.setPhoneBriefing(at)
			}
			if on {
				m.settingsSeparator(c)
				ui.Row(c.Key("briefing-time")).FillWidth().Padding(10, 16).Gap(10).AlignItems(ui.Center).Transition(widgets.Disclosure).Children(func() {
					input := m.mobileInput(c, "time", &a.BriefingTime, tr("Briefing time"), "09:00", true).Grow(1).MinWidth(0).ReturnKey(ui.ReturnDone)
					canSave := m.Connected && a.BriefingTime != a.Briefing.Time
					if (m.ApprovalButton(c, "save", tr("Save"), true, !canSave).Clicked() || input.Submitted()) && canSave {
						m.setPhoneBriefing(a.BriefingTime)
					}
				})
			}
		})
	})
}
