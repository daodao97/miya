package mobile

import (
	"encoding/json"
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/automation"
	"miya/internal/remote"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

// sendPhoneReview approves, denies or revokes on the desktop;
// the reply brings the automations back.
func (m *App) sendPhoneReview(review, action, scope, note string) {
	m.sendPhoneAutomation(automation.Request{Review: review, Action: action, Scope: scope, Note: note})
}

// sendPhoneHandled tells the desktop the person dealt with what a run
// asked of them.
func (m *App) sendPhoneHandled(id string, started time.Time) {
	m.sendPhoneAutomation(automation.Request{ID: id, Started: started, Action: "handled"})
}

// sendPhoneAcceptReport records or undoes human acceptance for one exact report
// version. Acceptance only updates the record and never authorizes external
// actions or worktree merges.
func (m *App) sendPhoneAcceptReport(id string, started time.Time, version string, accept bool) {
	action := "accept-report"
	if !accept {
		action = "undo-accept-report"
	}
	m.sendPhoneAutomation(automation.Request{ID: id, Started: started, Version: version, Action: action})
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
func (m *App) automationPhoneReviews(v automation.View) {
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
		ui.Column().Key("review:"+r.ID).Style(s.Width(s.Fill), s.Padding(14, 16), s.Gap(10), s.Radius(mobileRadiusGroup), s.Background(m.groupedSurface())).Children(func() {
			ui.Text(tr("Waiting for your review")).Style(s.FontSize(m.Font(16)), s.FontWeight(600))
			ui.Text(r.Action).Style(s.FontSize(m.Font(14)), s.Font(widgets.MonoFont)).Selectable()
			if r.Dir != "" {
				ui.Textf(tr("Runs in %s"), r.Dir).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted))
			}
			if r.Instructions != "" {
				ui.Textf(tr("Its instructions: %s"), textutil.ClipRunes(r.Instructions, 300)).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted))
			}
			m.mobileInput("note", note, tr("Note to the automation (optional)"), tr("Note to the automation (optional)"), true)
			ui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
				m.ApprovalButton("deny", tr("Deny"), false, !can).Style(s.Grow(1)).OnClick(func() {
					defer m.Refresh()
					m.sendPhoneReview(r.ID, "deny", "", *note)
				})
				m.ApprovalButton("once", tr("Approve once"), true, !can).Style(s.Grow(1)).OnClick(func() {
					defer m.Refresh()
					m.sendPhoneReview(r.ID, "approve", automation.ScopeOnce, *note)
				})
			})
			if r.Key != "" && r.Key != r.Action {
				m.secondaryActionButton("kind", fmt.Sprintf(tr("Approve all %s for 7 days"), r.Key), !can).OnClick(func() {
					defer m.Refresh()
					m.sendPhoneReview(r.ID, "approve", automation.ScopeKind, *note)
				})
				m.secondaryActionButton("project", fmt.Sprintf(tr("Approve all %s in this project for 7 days"), r.Key), !can).OnClick(func() {
					defer m.Refresh()
					if r.Project != "" {
						m.sendPhoneReview(r.ID, "approve", automation.ScopeProject, *note)
					}
				})
			}
		})
	}
	if len(v.Grants) == 0 {
		return
	}
	m.settingsGroup(tr("Allowed actions"), "", func() {
		for i, g := range v.Grants {
			if i > 0 {
				m.settingsSeparator()
			}
			text := fmt.Sprintf(tr("Allowed %s until %s"), g.Key, automation.FormatTime(g.Expires))
			if g.Scope == automation.ScopeOnce {
				text = fmt.Sprintf(tr("Allowed once until %s: %s"), automation.FormatTime(g.Expires), g.Action)
			}
			if g.Scope == automation.ScopeProject {
				text = fmt.Sprintf(tr("Allowed %s in %s until %s"), g.Key, g.Project, automation.FormatTime(g.Expires))
			}
			ui.Row().Key("grant:"+g.Review).Style(s.Width(s.Fill), s.Padding(12, 16), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(text).Style(s.Grow(1), s.MinWidth(0), s.FontSize(m.Font(14)))
				revoke := m.phoneButton().Style(s.Padding(0, 10, 0, 10), s.Justify(s.Center)).Label(tr("Revoke")).Disabled(!can)
				revokeColor := p.danger
				if !can {
					revokeColor = p.muted
				}
				revoke.Children(func() {
					ui.Text(tr("Revoke")).Style(s.FontSize(m.Font(15)), s.FontWeight(500), s.TextColor(revokeColor))
				})
				revoke.OnClick(func() {
					defer m.Refresh()
					m.sendPhoneReview(g.Review, "revoke", "", "")
				})
			})
		}
	})
}
