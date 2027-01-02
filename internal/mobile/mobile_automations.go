package mobile

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	mobileui "github.com/egoist/mygo/ui/mobile"

	"miya/internal/appmodel"
	"miya/internal/automation"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	dg "miya/internal/delegation"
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
	RevisionSeen     uint64
	Err              string
	Note             string
	ActionBusy       bool
	followKey        string
	followDraft      string
	followReqID      string
	recheckKey       string
	recheckPreset    string
	recheckNote      string
	recheckReqID     string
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
	defer m.Refresh()
	a := &m.Autos
	a.RunRequest, a.runErr = "", message
	if result.List != nil {
		a.List, a.Loaded, a.Err = result.List, true, ""
	}
	a.RequestedAt = time.Time{}
}

func (m *App) interruptAutomationRequest() {
	m.InterruptCollaborationRequests()
	if m.Autos.RunRequest != "" {
		m.Autos.RunRequest, m.Autos.runErr = "", tr("Disconnected. Refresh to check run status.")
	}
	m.Autos.ReviewBusy = false
	m.InterruptAutomationForm()
}

func (m *App) loadPhoneAutomations() {
	if m.Autos.Loading || !m.Connected || m.Conn == nil || !m.State.Automations {
		return
	}
	m.Autos.Loading, m.Autos.RequestedAt = true, time.Now()
	m.Autos.RevisionSeen = m.State.AutomationRevision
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
	defer m.Refresh()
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
	path, title, trailingCount := "/automations", tr("Automations"), 2
	if detail {
		path, title, trailingCount = "/automation", tr("Automation details"), 1
	}
	p, a := m.Pal, &m.Autos
	refreshDisabled := ui.NewSignal(true)
	m.navBar(navBarOptions{
		Path:          path,
		Title:         title,
		TrailingCount: trailingCount,
		Trailing: func() {
			m.navAction("refresh", tr("Refresh automations"), "refresh").Disabled(refreshDisabled.Get).OnClick(func() {
				defer m.Refresh()
				m.loadPhoneAutomations()
			})
			if !detail {
				m.navAction("create", tr("New automation"), "plus").Disabled(func() bool {
					m.revision().Get()
					return !m.Connected || !m.State.AutomationCreate
				}).OnClick(func() {
					defer m.Refresh()
					m.OpenAutomationCreate()
				})
			}
		},
	})
	m.timedPageBody("automations-content", 16, func(after func(time.Duration)) {
		if m.Router().Path() == path {
			if a.RunRequest != "" && time.Since(a.RunRequestedAt) > 30*time.Second {
				a.RunRequest, a.runErr = "", tr("Request timed out. Refresh to check run status.")
				a.RequestedAt = time.Time{}
			}
			if !m.Router().Transitioning() && m.Open != 0 {
				m.leave()
			}
			if a.Loading && time.Since(a.RequestedAt) > 10*time.Second {
				a.Loading, a.Err = false, tr("Read timed out. Try again.")
				a.RequestedAt = time.Now()
			}
			if time.Since(a.RequestedAt) >= 5*time.Second || (m.State.AutomationRevision > 0 && m.State.AutomationRevision != a.RevisionSeen) {
				m.loadPhoneAutomations()
			}
			if m.Connected && m.State.Automations {
				after(time.Second)
			}
		}
		refreshDisabled.Set(!m.Connected || !m.State.Automations || a.Loading)
		switch {
		case !m.Connected:
			message := tr("Connect to your desktop to view automations.")
			if a.Loaded {
				message = tr("Disconnected. Showing the last synced content.")
			}
			ui.Text(message).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted))
		case !m.State.Automations:
			m.automationPhoneEmpty(tr("Desktop update required"), tr("Update to view automations. If already updated, try again shortly."))
			return
		}
		if a.Err != "" {
			ui.Text(a.Err).Style(s.FontSize(m.Font(14)), s.TextColor(widgets.Danger))
		}
		if a.Note != "" {
			ui.Text(a.Note).Style(s.FontSize(m.Font(13)), s.TextColor(p.ok))
		}
		if !detail && m.Connected && !m.State.AutomationCreate {
			ui.Text(tr("Update the desktop app to create automations on your phone")).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted))
		}
		if !a.Loaded {
			if a.Loading {
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Spinner()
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
			ui.Text(tr("This automation was deleted")).Style(s.TextColor(p.muted))
			return
		}
		if len(a.List) == 0 {
			if m.Connected && m.State.AutomationCreate {
				m.automationPhoneEmpty(tr("No automations yet"), tr("Describe what to do and when. Your desktop will run it on schedule after saving."))
				m.primaryActionButton("new-automation", tr("New automation"), false).OnClick(func() {
					m.OpenAutomationCreate()
					m.Refresh()
				})
			} else {
				m.automationPhoneEmpty(tr("No automations yet"), tr("Create one on your desktop or in a conversation."))
			}
			return
		}
		m.automationPhoneAttention(a.List)
		ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
			for _, v := range a.List {
				m.automationPhoneRow(v)
			}
		})
		m.automationPhoneBriefing()
	})
}

func (m *App) automationPhoneEmpty(title, text string) {
	p := m.Pal
	ui.Column().Style(s.Width(s.Fill), s.MinHeight(280), s.Gap(12), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		widgets.Icon("clock", 30, p.muted)
		ui.Text(title).Style(s.FontSize(m.Font(18)), s.FontWeight(600), s.TextAlign(s.Center))
		ui.Text(text).Style(s.MaxWidth(280), s.FontSize(m.Font(14)), s.TextColor(p.muted), s.TextAlign(s.Center), s.LineHeight(1.5))
	})
}

// automationPhoneRow is one automation as a card: who runs it where, when
// it wakes, and how it last went.
func (m *App) automationPhoneRow(v automation.View) {
	p := m.Pal
	drawCard := func() {
		// A card: it shrinks under a finger, and comes, goes and makes room as
		// a table's row.
		b := m.phoneCard().Style(s.Width(s.Fill), s.Direction(s.Vertical), s.Align(s.Start), s.Padding(16), s.Gap(12), s.Radius(mobileRadiusGroup), s.Background(m.groupedSurface())).Label(v.Name).Style(widgets.RowMotion)
		label, color := tr("Not run yet"), p.muted
		last, has := widgets.LastAutomationRun(v)
		switch {
		case v.Running:
			label, color = tr("Running"), widgets.LinkInk
		case !v.Enabled:
			label = tr("Paused")
		case has:
			label, color = automation.ResultLabel(last.Result), m.automationPhoneRunColor(last.Result)
		}
		b.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Align(s.Center)).Children(func() {
				tile := ui.Box().Style(s.Width(40), s.Height(40), s.NoShrink(true), s.Radius(mobileRadiusControl), s.Background(m.settingsBackground()), s.Align(s.Center), s.Justify(s.Center))
				if !v.Enabled {
					tile.Style(ui.LiveOpacity(0.5))
				}
				tile.Children(func() { widgets.AgentIcon(v.Agent, 21) })
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
					name := ui.Text(v.Name).Style(s.FontSize(m.Font(17)), s.FontWeight(600), s.MaxLines(3), s.Ellipsis("…"))
					if !v.Enabled {
						name.Style(s.TextColor(p.muted))
					}
					ui.Text(m.automationPhoneProject(v)+" · "+appmodel.AgentName(v.Agent)).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted), s.MaxLines(2), s.Ellipsis("…"))
				})
				widgets.Icon("chevron-right", 14, p.muted)
			})
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Start)).Children(func() {
				widgets.Icon("clock", 14, p.muted).Style(s.Margin(3, 0, 0, 0))
				when := ui.Text(automationPhoneWhen(v)).Style(s.FontSize(m.Font(14)), s.LineHeight(1.4), s.Grow(1), s.MinWidth(0), s.MaxLines(3), widgets.TabularNums)
				if !v.Enabled {
					when.Style(s.TextColor(p.muted))
				}
			})
			m.hairline()
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true), s.Align(s.Center)).Children(func() {
				if v.Enabled {
					ui.Text(automationPhoneNext(v)).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted), s.Grow(1), s.Basis(s.Auto), s.MinWidth(0), widgets.TabularNums)
				} else {
					ui.Spacer()
				}
				ui.Row().Style(s.MaxWidth(s.Percent(100)), s.Gap(6), s.Padding(4, 10), s.Radius(12), s.Background(m.settingsBackground()), s.Align(s.Center)).Children(func() {
					if v.Running {
						widgets.RunningDot(12, m.Pal.link).Key("running").Label(tr("Running"))
					} else {
						widgets.Dot(color, 7)
					}
					ui.Text(label).Style(s.MinWidth(0), s.FontSize(m.Font(12)), s.FontWeight(500), s.TextColor(color))
				})
			})
		})
		b.OnClick(func() {
			defer m.Refresh()
			m.Autos.Detail, m.Autos.InstructionsOpen = v.ID, false
			m.Router().Push("/automation")
		})
	}
	if m.Connected && m.State.AutomationRun && !v.Running {
		id := v.ID
		ui.Box().Key("auto-swipe:" + id).Style(s.Width(s.Fill), s.Radius(mobileRadiusGroup), s.Overflow(s.Clip)).Children(func() {
			mobileui.SwipeRow(nil, mobileui.SwipeOptions{
				Trailing: []mobileui.SwipeAction{{
					Label: tr("Run now"),
					Color: p.link,
					OnTap: func() {
						mobileFeedback(mygo.Haptics.Light)
						m.runPhoneAutomation(id)
						m.Refresh()
					},
				}},
			}, drawCard)
		})
		return
	}
	drawCard()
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
		ui.Text(v.Name).Style(widgets.DisplayTitle(m.Font(26)), s.Balance(false))
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			widgets.AgentIcon(v.Agent, 16)
			ui.Text(m.automationPhoneProject(v)+" · "+appmodel.AgentName(v.Agent)).Style(s.FontSize(m.Font(14)), s.TextColor(p.muted))
		})
	})
	m.settingsGroup("", "", func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(14, 16), s.Gap(10)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Align(s.Center)).Children(func() {
				ui.Text(tr("Next run")).Style(s.Grow(1), s.FontSize(m.Font(13)), s.TextColor(p.muted))
				status := tr("Enabled")
				if !v.Enabled {
					status = tr("Paused")
				}
				if v.Running {
					status = tr("Running")
					widgets.RunningDot(14, m.Pal.link).Key("running").Label(tr("Running"))
				}
				ui.Text(status).Style(s.FontSize(m.Font(13)), s.FontWeight(500), s.TextColor(p.muted))
			})
			if v.Enabled && !v.Next.IsZero() {
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10), s.Align(s.Baseline)).Children(func() {
					ui.Text(v.Next.Format("15:04")).Style(s.FontSize(m.Font(32)), s.FontWeight(600), widgets.TabularNums)
					ui.Textf(tr("%d/%d %s"), v.Next.Month(), v.Next.Day(), tr(automation.WeekdayNames[v.Next.Weekday()])).Style(s.FontSize(m.Font(14)), s.TextColor(p.muted), widgets.TabularNums)
				})
			}
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				widgets.Icon("clock", 14, p.muted)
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
			if m.Connected && !m.State.AutomationRun {
				ui.Text(tr("Update the desktop app to run now")).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted))
			}
			if m.Autos.RunID == v.ID && m.Autos.runErr != "" {
				ui.Text(m.Autos.runErr).Style(s.FontSize(m.Font(13)), s.TextColor(p.danger))
			}
		})
	})
	m.settingsGroup("", "", func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(14, 16), s.Gap(10)).Children(func() {
			long := len([]rune(v.Instructions)) > 100 || strings.Count(v.Instructions, "\n") > 2
			if long {
				label := tr("Expand instructions")
				if m.Autos.InstructionsOpen {
					label = tr("Collapse instructions")
				}
				b := m.phoneButton().Style(s.Width(s.Fill), s.Padding(0), s.Background(s.Transparent)).Label(label)
				b.Children(func() {
					ui.Text(tr("Task instructions")).Style(s.Grow(1), s.FontSize(m.Font(16)), s.FontWeight(600))
					widgets.Turn(widgets.Icon("chevron-down", 14, p.muted).Key("chevron"), m.Autos.InstructionsOpen, 180)
				})
				b.OnClick(func() {
					defer m.Refresh()
					m.Autos.InstructionsOpen = !m.Autos.InstructionsOpen
				})
			} else {
				ui.Text(tr("Task instructions")).Style(s.FontSize(m.Font(16)), s.FontWeight(600))
			}
			body := ui.Text(msgfmt.NativeText(v.Instructions)).Style(s.FontSize(m.Font(16)), widgets.ProseBody(1.5)).Selectable()
			if long && !m.Autos.InstructionsOpen {
				body.Style(s.MaxLines(3))
			}
			if v.Check != "" {
				ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(6), s.Radius(mobileRadiusControl), s.Background(m.groupedFieldBackground(true))).Children(func() {
					ui.Textf(tr("Completion criteria · Up to %d turns"), v.Rounds).Style(s.FontSize(m.Font(12)), s.TextColor(p.muted), widgets.TabularNums)
					ui.Text(v.Check).Style(s.FontSize(m.Font(13)), s.Font(widgets.MonoFont)).Selectable()
				})
			}
		})
	})

	m.automationPhoneReviews(v)
	runsTitle := tr("Run history")
	if len(v.Runs) > 0 {
		runsTitle += " · " + fmt.Sprintf(tr("%d runs"), len(v.Runs))
	}
	m.settingsGroup(runsTitle, "", func() {
		if len(v.Runs) == 0 {
			ui.Row().Style(s.Width(s.Fill), s.MinHeight(52), s.Padding(12, 16), s.Align(s.Center)).Children(func() {
				ui.Text(tr("No runs yet")).Style(s.FontSize(m.Font(15)), s.TextColor(p.muted))
			})
			return
		}
		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			for i := len(v.Runs) - 1; i >= 0; i-- {
				m.automationPhoneRun(v, v.Runs[i], i, v.Running && i == len(v.Runs)-1)
				if i > 0 {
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

func (m *App) automationPhoneRun(v automation.View, r automation.Run, runIdx int, running bool) {

	p := m.Pal
	a := &m.Autos
	runNano := r.Started.UnixNano()
	key := v.ID + ":" + r.Started.Format(time.RFC3339Nano)
	expanded := m.Autos.openRuns[key]
	summary := r.Summary
	if r.Report != nil {
		summary = textutil.FirstNonEmpty(summary, r.Report.Summary)
	}
	hasDetails := false
	if report := r.Report; report != nil {
		hasDetails = report.Summary != "" && strings.TrimSpace(report.Summary) != strings.TrimSpace(summary) ||
			len(report.Findings)+len(report.Metrics)+len(report.Artifacts) > 0 || report.NeedsUser ||
			(r.Result == automation.Passed && !r.Finished.IsZero())
	}
	expandable := hasDetails || len([]rune(summary)) > 60 || strings.Contains(summary, "\n")
	// Runs slide as one above them opens or closes its report.
	ui.Column().Style(s.Width(s.Fill), s.Padding(12, 16), s.Gap(8)).Style(widgets.Follow).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
			meta := r.Started.Format("01/02 15:04")
			if r.Rounds > 1 {
				meta += fmt.Sprintf(tr(" · Turn %d/%d"), max(r.Round, 1), r.Rounds)
			}
			meta += automation.VerdictLabel(r.Verdict) + automation.CoverageLabel(r) + automation.RefusedLabel(r)
			if !r.AcceptedAt.IsZero() {
				meta += " · " + tr("Accepted manually")
			}
			if r.Quiet {
				meta += tr(" · Nothing new, not notified")
			}
			ui.Text(meta).Style(s.Grow(1), s.MinWidth(0), s.FontSize(m.Font(13)), s.TextColor(p.muted), widgets.TabularNums)
			label := automation.ResultLabel(r.Result)
			if running {
				label = tr("Running")
				widgets.RunningDot(12, m.Pal.link).Key("running").Label(tr("Running"))
			} else {
				ui.Box().Style(s.Width(5), s.Height(5), s.Radius(2.5), s.Background(m.automationPhoneRunColor(r.Result)))
			}
			ui.Text(label).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted))
		})
		if label := automation.WorktreeLabel(r); label != "" {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
				widgets.Icon("git-branch", 13, p.muted)
				ui.Text(label).Style(s.Grow(1), s.MinWidth(0), s.FontSize(m.Font(13)), s.TextColor(p.muted))
			})
		}
		if summary != "" {
			t := ui.Text(msgfmt.NativeText(summary)).Style(s.FontSize(m.Font(15)), s.LineHeight(1.5)).Selectable()
			if expandable && !expanded {
				t.Style(s.MaxLines(2))
			}
		}
		if expanded && r.Report != nil {
			// The report opens down under the summary; what follows it in
			// the run, and the runs after, slide with it.
			report := r.Report
			cap := m.State.Collaboration
			canFollowUp := m.Connected && cap != nil && slices.Contains(cap.Operations, "follow_up_task") && (r.Thread != 0 || r.ServerID != "")
			canSchedule := m.Connected && cap != nil && slices.Contains(cap.Operations, "schedule_follow_up") && (r.Thread != 0 || r.ServerID != "")
			canCancel := m.Connected && cap != nil && slices.Contains(cap.Operations, "cancel_follow_up")
			ui.Column().Key("report").Style(s.Width(s.Fill), s.Gap(10)).Style(widgets.Disclosure).Children(func() {
				// Explicit verification evidence, separate from manual acceptance.
				verifyParts := []string{automation.VerificationText(r, v.Check)}
				if r.Recheck == automation.RecheckPassed {
					verifyParts = append(verifyParts, tr("Clean-checkout recheck passed"))
				} else if r.Recheck == automation.RecheckFailed {
					verifyParts = append(verifyParts, tr("Clean-checkout recheck failed"))
				}
				if report.Coverage != nil {
					verifyParts = append(verifyParts, tr("Reported coverage: ")+report.Coverage.Text())
				}
				ui.Text(strings.Join(verifyParts, " · ")).Style(s.Width(s.Fill), s.FontSize(m.Font(13)), s.TextColor(p.muted), widgets.TabularNums)

				if report.Summary != "" && strings.TrimSpace(report.Summary) != strings.TrimSpace(summary) {
					ui.Text(msgfmt.NativeText(report.Summary)).Style(s.FontSize(m.Font(14)), s.LineHeight(1.6)).Selectable()
				}
				if report.UserAction != "" {
					ui.Text(msgfmt.NativeText(report.UserAction)).Style(s.FontSize(m.Font(14)), s.FontWeight(500), s.TextColor(p.warn)).Selectable()
				} else if report.NeedsUser {
					ui.Text(tr("Needs your attention")).Style(s.FontSize(m.Font(14)), s.TextColor(p.warn))
				}
				for _, finding := range report.Findings {
					ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Start)).Children(func() {
						ui.Text("•").Style(s.FontSize(m.Font(14)), s.TextColor(p.muted))
						ui.Text(msgfmt.NativeText(finding)).Style(s.Grow(1), s.MinWidth(0), s.FontSize(m.Font(14)), s.LineHeight(1.6)).Selectable()
					})
				}
				// Comparable metric deltas (ratio in percentage points, never fabricated).
				if comps := automation.CompareRunMetrics(v.Runs, runIdx); len(comps) > 0 {
					ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
						for i, mc := range comps {
							ui.Column().Key(fmt.Sprintf("m:%d", i)).Style(s.Padding(8, 10), s.Gap(2), s.Radius(mobileRadiusControl), s.Background(m.settingsBackground())).Children(func() {
								nameLine := mc.Metric.Name
								if mc.Metric.Scope != "" {
									nameLine += " · " + mc.Metric.Scope
								}
								ui.Text(nameLine).Style(s.FontSize(m.Font(12)), s.TextColor(p.muted))
								ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
									ui.Text(string(mc.Metric.Value)+mc.Metric.Unit).Style(s.FontSize(m.Font(15)), s.FontWeight(600), widgets.TabularNums)
									if mc.Comparable && mc.DeltaText != "" {
										ui.Text(mc.DeltaText).Style(s.FontSize(m.Font(12)), s.FontWeight(500), s.TextColor(widgets.LinkInk), widgets.TabularNums)
									}
								})
								if !mc.Comparable {
									if reason := automation.MetricIncomparableLabel(mc.Reason); reason != "" {
										ui.Text(reason).Style(s.FontSize(m.Font(11)), s.TextColor(p.muted))
									}
								}
							})
						}
					})
				}

				// Direct deliverables (validated project files & Git diff).
				wsPath := automation.Workspace(v.Project, r)
				liveOnly := r.Worktree == nil || r.WorktreeState != automation.WorktreeKept
				runArts := v.RunArtifacts[runNano]
				canGit := m.Connected && m.isAuthorizedPhoneProject(wsPath)
				if canGit || len(runArts) > 0 || len(report.Artifacts) > 0 {
					ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
						if liveOnly && (canGit || len(runArts) > 0) {
							ui.Text(tr("Current workspace · files may have changed since this run")).Style(s.FontSize(m.Font(12)), s.TextColor(p.muted))
						}
						ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
							if canGit {
								gb := m.phoneButton().Style(s.MinHeight(44), s.Padding(0, 12), s.Gap(6), s.Radius(mobileRadiusControl), s.Background(m.settingsBackground())).Label(tr("View Git diff"))
								gb.Children(func() {
									widgets.Icon("file-diff", 14, p.muted)
									ui.Text(tr("View Git diff")).Style(s.FontSize(m.Font(14)), s.FontWeight(500))
								})
								gb.OnClick(func() {
									m.openProjectGit(wsPath)
								})
							}
							if len(runArts) > 0 {
								for i, art := range runArts {
									art := art
									wArt := appmodel.WorkArtifact{
										Label: art.Label, Raw: art.Raw, RelPath: art.RelPath,
										Project: art.Project, Kind: art.Kind, Status: art.Status, LiveOnly: art.LiveOnly,
									}
									iconName := "file"
									if art.Kind == "image" {
										iconName = "photo"
									} else if art.Kind == "report" {
										iconName = "file-text"
									}
									if art.Status == "ready" {
										ab := m.phoneButton().Key(fmt.Sprintf("art:%d", i)).Style(s.MinHeight(44), s.Padding(0, 12), s.Gap(6), s.Radius(mobileRadiusControl), s.Background(m.settingsBackground())).Label(art.Label)
										ab.Children(func() {
											widgets.Icon(iconName, 14, p.muted)
											ui.Text(art.Label).Style(s.FontSize(m.Font(14)), s.SingleLine(true))
										})
										ab.OnClick(func() {
											if err := m.openWorkArtifact(wArt); err != nil {
												a.Err = err.Error()
												m.Refresh()
											}
										})
									} else {
										statusText := tr("Access denied")
										if art.Status == "missing" {
											statusText = tr("File missing")
										} else if art.Status == "outside" {
											statusText = tr("Outside workspace")
										}
										ui.Text(art.Label+" · "+statusText).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted))
									}
								}
							} else {
								for _, artifact := range report.Artifacts {
									ui.Text(msgfmt.NativeText(artifact)).Style(s.FontSize(m.Font(14)), s.TextColor(p.muted)).Selectable()
								}
							}
						})
					})
				}

				// Active scheduled follow-ups for this run.
				if fus := v.RunFollowUps[runNano]; len(fus) > 0 {
					ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
						for _, fu := range fus {
							fu := fu
							ui.Row().Key("fu:"+fu.ID).Style(s.Width(s.Fill), s.Padding(8, 12), s.Gap(8), s.Align(s.Center), s.Radius(mobileRadiusControl), s.Background(m.settingsBackground())).Children(func() {
								widgets.Icon("clock", 14, p.muted)
								ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
									ui.Text(tr("Check back at")+" "+automation.FormatTime(fu.At)).Style(s.FontSize(m.Font(13)), s.FontWeight(500), widgets.TabularNums)
									if fu.Note != "" {
										ui.Text(fu.Note).Style(s.FontSize(m.Font(12)), s.TextColor(p.muted), s.MaxLines(2))
									}
								})
								if canCancel {
									cb := m.phoneButton().Style(s.MinHeight(44), s.Padding(0, 10), s.Background(s.Transparent)).Label(tr("Cancel check-in")).Disabled(a.ActionBusy)
									cb.Children(func() {
										ui.Text(tr("Cancel check-in")).Style(s.FontSize(m.Font(13)), s.TextColor(p.danger))
									})
									cb.OnClick(func() {
										m.cancelPhoneAutomationFollowUp(fu.ID)
									})
								}
							})
						}
					})
				}

				// Direct follow-up & Check back later controls.
				if canFollowUp || canSchedule {
					ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
						if canFollowUp {
							openFollow := a.followKey == key
							lbl := tr("Request changes")
							if openFollow {
								lbl = tr("Cancel")
							}
							fb := m.phoneButton().Key("m-follow-btn").Style(s.MinHeight(44), s.Padding(0, 12), s.Gap(6), s.Radius(mobileRadiusControl), s.Background(m.settingsBackground())).Label(lbl).Disabled(a.ActionBusy)
							fb.Children(func() {
								widgets.Icon("message-circle", 14, p.muted)
								ui.Text(lbl).Style(s.FontSize(m.Font(14)), s.FontWeight(500))
							})
							fb.OnClick(func() {
								defer m.Refresh()
								if openFollow {
									a.followKey, a.followReqID = "", ""
								} else {
									a.followKey, a.followDraft, a.followReqID, a.recheckKey = key, "", textutil.NewID(), ""
								}
							})
						}
						if canSchedule {
							openRecheck := a.recheckKey == key
							lbl := tr("Check back later")
							if openRecheck {
								lbl = tr("Close")
							}
							rb := m.phoneButton().Key("m-recheck-btn").Style(s.MinHeight(44), s.Padding(0, 12), s.Gap(6), s.Radius(mobileRadiusControl), s.Background(m.settingsBackground())).Label(lbl).Disabled(a.ActionBusy)
							rb.Children(func() {
								widgets.Icon("clock", 14, p.muted)
								ui.Text(lbl).Style(s.FontSize(m.Font(14)), s.FontWeight(500))
							})
							rb.OnClick(func() {
								defer m.Refresh()
								if openRecheck {
									a.recheckKey, a.recheckReqID = "", ""
								} else {
									a.recheckKey, a.recheckNote, a.recheckReqID, a.followKey = key, "", textutil.NewID(), ""
									if a.recheckPreset == "" {
										a.recheckPreset = dg.FollowUpPreset30Min
									}
								}
							})
						}
					})
				}

				if canFollowUp && a.followKey == key {
					draftSig := ui.NewSignal(a.followDraft)
					submit := func() {
						msg := strings.TrimSpace(draftSig.Peek())
						if msg != "" && !a.ActionBusy {
							a.followDraft = msg
							m.sendPhoneAutomationFollowUp(v.ID, r.Started, msg, a.followReqID)
						}
					}
					ui.Row().Key("m-auto-follow").Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
						in := ui.TextInput(draftSig).Placeholder(tr("Ask a follow-up or request changes…"))
						in.OnChange(func() { a.followDraft = draftSig.Peek(); a.followReqID = textutil.NewID() })
						in.OnSubmit(submit)
						in.Key("m-auto-follow-input").Label(tr("Request changes")).Style(s.Grow(1), s.MinWidth(0), s.MinHeight(44), s.FontSize(m.Font(15)))
						m.primaryActionButton("m-auto-follow-send", tr("Send"), a.ActionBusy).Style(s.Width(76)).OnClick(submit)
					})
				}

				if canSchedule && a.recheckKey == key {
					noteSig := ui.NewSignal(a.recheckNote)
					presets := []struct{ key, label string }{
						{dg.FollowUpPreset30Min, tr("30 min")},
						{dg.FollowUpPreset2Hours, tr("2 hours")},
						{dg.FollowUpPresetTomorrowMorning, tr("Tomorrow morning")},
					}
					submitRecheck := func() {
						if !a.ActionBusy {
							a.recheckNote = strings.TrimSpace(noteSig.Peek())
							preset := textutil.FirstNonEmpty(a.recheckPreset, dg.FollowUpPreset30Min)
							m.schedulePhoneAutomationFollowUp(v.ID, r.Started, preset, a.recheckNote, a.recheckReqID)
						}
					}
					ui.Column().Key("m-auto-recheck").Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
							for _, pr := range presets {
								pr := pr
								active := a.recheckPreset == pr.key
								bg := m.settingsBackground()
								fg := p.ink
								if active {
									bg, fg = widgets.ActionFill, widgets.OnAction
								}
								pb := m.phoneButton().Key("m-preset:"+pr.key).Style(s.MinHeight(44), s.Padding(0, 12), s.Radius(mobileRadiusControl), s.Background(bg)).Label(pr.label).Disabled(a.ActionBusy)
								pb.Children(func() {
									ui.Text(pr.label).Style(s.FontSize(m.Font(14)), s.FontWeight(500), s.TextColor(fg))
								})
								pb.OnClick(func() {
									a.recheckPreset = pr.key
									a.recheckReqID = textutil.NewID()
									m.Refresh()
								})
							}
						})
						ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
							in := ui.TextInput(noteSig).Placeholder(tr("Optional check-in note…"))
							in.OnChange(func() { a.recheckNote = noteSig.Peek(); a.recheckReqID = textutil.NewID() })
							in.OnSubmit(submitRecheck)
							in.Key("m-auto-recheck-input").Label(tr("Check-in note")).Style(s.Grow(1), s.MinWidth(0), s.MinHeight(44), s.FontSize(m.Font(15)))
							m.primaryActionButton("m-auto-recheck-save", tr("Schedule"), a.ActionBusy).Style(s.Width(96)).OnClick(submitRecheck)
						})
					})
				}

				// Independent manual acceptance (never implies approval, merge, or publish).
				if r.Result == automation.Passed && !r.Finished.IsZero() {
					accept := r.AcceptedAt.IsZero()
					statusText := tr("Awaiting acceptance")
					btnLabel := tr("Accept report")
					if !accept {
						statusText = tr("Accepted manually") + " · " + r.AcceptedAt.Local().Format("2006-01-02 15:04")
						btnLabel = tr("Undo acceptance")
					}
					canAccept := m.Connected && m.State.AutomationReview && !a.ReviewBusy
					ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
						ui.Text(statusText).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted), widgets.TabularNums)
						if accept {
							m.primaryActionButton("accept-report", btnLabel, !canAccept).OnClick(func() {
								defer m.Refresh()
								m.sendPhoneAcceptReport(v.ID, r.Started, r.ReportVersion(), true)
							})
						} else {
							m.secondaryActionButton("undo-accept-report", btnLabel, !canAccept).OnClick(func() {
								defer m.Refresh()
								m.sendPhoneAcceptReport(v.ID, r.Started, r.ReportVersion(), false)
							})
						}
						ui.Text(tr("Acceptance records your review only; it does not merge, discard, publish, or authorize actions.")).Style(s.FontSize(m.Font(12)), s.TextColor(p.muted), s.LineHeight(1.35))
					})
				}
			})
		}
		ui.Row().Key("run-actions").Style(s.Width(s.Fill), s.Wrap(true), s.Gap(24)).Style(widgets.Follow).Children(func() {
			if expandable {
				label := tr("View result")
				if expanded {
					label = tr("Collapse result")
				}
				b := m.phoneButton().Style(s.Padding(0), s.Gap(6), s.Background(s.Transparent)).Label(label)
				b.Children(func() {
					ui.Text(label).Style(s.FontSize(m.Font(14))).ContentTransition(ui.ContentTransition{})
					widgets.Turn(widgets.Icon("chevron-down", 12, p.muted).Key("chevron"), expanded, 180)
				})
				b.OnClick(func() {
					defer m.Refresh()
					if m.Autos.openRuns == nil {
						m.Autos.openRuns = map[string]bool{}
					}
					m.Autos.openRuns[key] = !expanded
				})
			}
			if t, ok := m.AutomationRunThread(v, r); ok {
				b := m.phoneButton().Style(s.Padding(0), s.Gap(6), s.Background(s.Transparent)).Label(tr("Open run conversation"))
				b.Children(func() {
					widgets.Icon("message-circle", 14, p.muted)
					ui.Text(tr("Open conversation")).Style(s.FontSize(m.Font(14)))
				})
				b.OnClick(func() {
					defer m.Refresh()
					m.OpenThread(t)
				})
			} else if r.Thread != 0 || r.ServerID != "" {
				ui.Text(tr("Conversation unavailable")).Style(s.AlignSelf(s.Center), s.FontSize(m.Font(12)), s.TextColor(p.muted))
			}
		})
	})
}

func (m *App) sendPhoneAutomationFollowUp(autoID string, started time.Time, message, reqID string) {
	a := &m.Autos
	if a.ActionBusy {
		return
	}
	if reqID == "" {
		reqID = textutil.NewID()
	}
	a.ActionBusy, a.Err, a.Note = true, "", ""
	m.collaborationCall(appmodel.CollaborationRequest{
		Operation: "follow_up_task",
		Arguments: widgets.CollaborationArgsJSON(appmodel.TaskFollowUp{
			Source:     m.State.ReferenceSource,
			RequestID:  reqID,
			Automation: autoID,
			RunStarted: started,
			Message:    message,
		}),
	}, func(_ json.RawMessage, err error) {
		a.ActionBusy = false
		if err != nil {
			a.Err = err.Error()
		} else {
			a.followKey, a.followDraft, a.followReqID = "", "", ""
			a.Note = tr("Sent follow-up")
		}
		m.Refresh()
	})
}

func (m *App) schedulePhoneAutomationFollowUp(autoID string, started time.Time, preset, note, reqID string) {
	a := &m.Autos
	if a.ActionBusy {
		return
	}
	if reqID == "" {
		reqID = textutil.NewID()
	}
	a.ActionBusy, a.Err, a.Note = true, "", ""
	m.collaborationCall(appmodel.CollaborationRequest{
		Operation: "schedule_follow_up",
		Arguments: widgets.CollaborationArgsJSON(appmodel.WorkFollowUpSchedule{
			Source:     m.State.ReferenceSource,
			RequestID:  reqID,
			Automation: autoID,
			RunStarted: started,
			Preset:     preset,
			Note:       note,
		}),
	}, func(_ json.RawMessage, err error) {
		a.ActionBusy = false
		if err != nil {
			a.Err = err.Error()
		} else {
			a.recheckKey, a.recheckNote, a.recheckReqID = "", "", ""
			a.Note = tr("Scheduled later check-in")
			m.loadPhoneAutomations()
		}
		m.Refresh()
	})
}

func (m *App) cancelPhoneAutomationFollowUp(deliveryID string) {
	a := &m.Autos
	if a.ActionBusy || deliveryID == "" {
		return
	}
	a.ActionBusy, a.Err, a.Note = true, "", ""
	m.collaborationCall(appmodel.CollaborationRequest{
		Operation: "cancel_follow_up",
		Arguments: widgets.CollaborationArgsJSON(appmodel.WorkFollowUpCancel{
			Source:     m.State.ReferenceSource,
			DeliveryID: deliveryID,
		}),
	}, func(_ json.RawMessage, err error) {
		a.ActionBusy = false
		if err != nil {
			a.Err = err.Error()
		} else {
			a.Note = tr("Cancelled check-in")
			m.loadPhoneAutomations()
		}
		m.Refresh()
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
	ui.Column().Style(s.Width(s.Fill), s.Padding(14, 16), s.Gap(10), s.Radius(mobileRadiusGroup), s.Background(m.groupedSurface())).Style(widgets.Reveal).Children(func() {
		ui.Text(tr("Needs you")+" · "+fmt.Sprint(len(items))).Style(s.FontSize(m.Font(13)), s.FontWeight(600), s.TextColor(p.warn))
		for _, it := range items {
			b := m.phoneButton().Style(s.Width(s.Fill), s.Direction(s.Vertical), s.Align(s.Start), s.Padding(0), s.Gap(2), s.Background(s.Transparent)).Label(it.Name)
			b.Children(func() {
				ui.Text(it.Name+" · "+automation.AttentionLabel(it.Kind)).Style(s.FontSize(m.Font(15)), s.FontWeight(500), s.MaxLines(1))
				if it.Detail != "" {
					ui.Text(it.Detail).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted), s.MaxLines(2))
				}
			})
			b.OnClick(func() {
				defer m.Refresh()
				m.Autos.Detail = it.ID
				m.Router().Push("/automation")
			})
			if !it.Run.IsZero() && m.State.AutomationReview {
				h := m.phoneButton().Style(s.Padding(0), s.Background(s.Transparent)).Label(tr("Mark handled"))
				h.Children(func() {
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
