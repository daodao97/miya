package mobile

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/automation"
	"miya/internal/remote"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

// sendPhoneReview approves, denies or revokes on the desktop
// (docs/action-review.md); the reply brings the automations back.
func (m *App) sendPhoneReview(review, action, scope, note string) {
	m.sendPhoneAutomation(automation.Request{Review: review, Action: action, Scope: scope, Note: note})
}

// sendPhoneHandled tells the desktop the person dealt with what a run
// asked of them.
func (m *App) sendPhoneHandled(id string, started time.Time) {
	m.sendPhoneAutomation(automation.Request{ID: id, Started: started, Action: "handled"})
}

// sendPhoneAutomation sends one decision on an automation to the desktop
// at a time.
func (m *App) sendPhoneAutomation(req automation.Request) {
	a := &m.Autos
	if a.ReviewBusy || !m.Connected || m.Conn == nil || !m.State.AutomationReview {
		return
	}
	body, _ := json.Marshal(req)
	a.ReviewBusy = true
	conn, gen := m.Conn, m.Generation
	go func() {
		if err := conn.Send(remote.Request{Op: "automation-review", Automation: body}); err != nil {
			m.onMain(gen, func() {
				if m.Conn == conn {
					a.ReviewBusy, a.Err = false, tr("Could not send the decision: ")+err.Error()
				}
			})
		}
	}()
}

// ReceiveAutomationReview takes the desktop's reply to a decision.
func (m *App) ReceiveAutomationReview(data json.RawMessage, message string) {
	a := &m.Autos
	a.ReviewBusy = false
	if message != "" {
		a.Err = message
	}
	var list []automation.View
	if json.Unmarshal(data, &list) == nil && list != nil {
		a.List, a.Loaded = list, true
	}
}

// automationPhoneReviews shows an automation's actions waiting for review,
// to approve or deny, and what the person allowed it, to revoke.
func (m *App) automationPhoneReviews(c *ui.Context, v automation.View) {
	p, a := m.Pal, &m.Autos
	if len(v.Reviews) == 0 && len(v.Grants) == 0 {
		return
	}
	can := m.Connected && m.State.AutomationReview && !a.ReviewBusy
	if a.reviewNotes == nil {
		a.reviewNotes = map[string]*string{}
	}
	for _, r := range v.Reviews {
		note, ok := a.reviewNotes[r.ID]
		if !ok {
			note = new(string)
			a.reviewNotes[r.ID] = note
		}
		ui.Column(c.Key("review:"+r.ID)).FillWidth().Padding(14, 16).Gap(10).Radius(mobileRadiusGroup).Background(m.groupedSurface()).Children(func() {
			ui.Text(c, tr("Waiting for your review")).FontSize(m.Font(16)).FontWeight(600)
			ui.Text(c, r.Action).FontSize(m.Font(14)).Font(widgets.MonoFont).Selectable().Wrap()
			if r.Dir != "" {
				ui.Text(c, fmt.Sprintf(tr("Runs in %s"), r.Dir)).FontSize(m.Font(13)).TextColor(p.muted).Wrap()
			}
			if r.Instructions != "" {
				ui.Text(c, fmt.Sprintf(tr("Its instructions: %s"), textutil.ClipRunes(r.Instructions, 300))).FontSize(m.Font(13)).TextColor(p.muted).Wrap()
			}
			m.mobileInput(c, "note", note, tr("Note to the automation (optional)"), tr("Note to the automation (optional)"), true)
			ui.Row(c).FillWidth().Gap(10).Children(func() {
				if m.ApprovalButton(c, "deny", tr("Deny"), false, !can).Grow(1).Clicked() {
					m.sendPhoneReview(r.ID, "deny", "", *note)
				}
				if m.ApprovalButton(c, "once", tr("Approve once"), true, !can).Grow(1).Clicked() {
					m.sendPhoneReview(r.ID, "approve", automation.ScopeOnce, *note)
				}
			})
			if r.Key != "" && r.Key != r.Action {
				if m.secondaryActionButton(c, "kind", fmt.Sprintf(tr("Approve all %s for 7 days"), r.Key), !can).Clicked() {
					m.sendPhoneReview(r.ID, "approve", automation.ScopeKind, *note)
				}
				if r.Project != "" && m.secondaryActionButton(c, "project", fmt.Sprintf(tr("Approve all %s in this project for 7 days"), r.Key), !can).Clicked() {
					m.sendPhoneReview(r.ID, "approve", automation.ScopeProject, *note)
				}
			}
		})
	}
	if len(v.Grants) == 0 {
		return
	}
	m.settingsGroup(c.Key("grants"), tr("Allowed actions"), "", func() {
		for i, g := range v.Grants {
			if i > 0 {
				m.settingsSeparator(c.Key(i))
			}
			text := fmt.Sprintf(tr("Allowed %s until %s"), g.Key, automation.FormatTime(g.Expires))
			if g.Scope == automation.ScopeOnce {
				text = fmt.Sprintf(tr("Allowed once until %s: %s"), automation.FormatTime(g.Expires), g.Action)
			}
			if g.Scope == automation.ScopeProject {
				text = fmt.Sprintf(tr("Allowed %s in %s until %s"), g.Key, g.Project, automation.FormatTime(g.Expires))
			}
			ui.Row(c.Key("grant:" + g.Review)).FillWidth().Padding(12, 16).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, text).Grow(1).MinWidth(0).FontSize(m.Font(14)).Wrap()
				revoke := m.phoneButton(c.Key("revoke")).PaddingX(10).Justify(ui.Center).Label(tr("Revoke")).Disabled(!can)
				revokeColor := p.danger
				if !can {
					revokeColor = p.muted
				}
				revoke.Children(func() {
					ui.Text(c, tr("Revoke")).FontSize(m.Font(15)).FontWeight(500).TextColor(revokeColor)
				})
				if revoke.Clicked() {
					m.sendPhoneReview(g.Review, "revoke", "", "")
				}
			})
		}
	})
}
