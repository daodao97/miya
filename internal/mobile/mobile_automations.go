package mobile

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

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
	Webhook *automation.WebhookView
	// Briefing is the daily briefing's setting and BriefingTime the time
	// being typed; BriefingRequestedAt throttles loadPhoneBriefing.
	Briefing            *automation.BriefingView
	BriefingTime        string
	BriefingRequestedAt time.Time
	// WebhookRequestedAt throttles loadPhoneWebhook.
	WebhookRequestedAt time.Time
	webhookCopiedAt    time.Time
	Form               mobileAutomationForm
	List               []automation.View
	Detail             string
	Loaded             bool
	Loading            bool
	RequestedAt        time.Time
	Err                string
	InstructionsOpen   bool
	openRuns           map[string]bool
	RunRequest         string
	RunID              string
	RunRequestedAt     time.Time
	runErr             string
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

func (m *App) automationsPage(c *ui.Context, detail bool) {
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
		c.After(time.Second)
	}
	path, title, trailingCount := "/automations", tr("Automations"), 2
	if detail {
		path, title, trailingCount = "/automation", tr("Automation details"), 1
	}
	m.navBar(c, navBarOptions{
		Path:          path,
		Title:         title,
		TrailingCount: trailingCount,
		Trailing: func() {
			if m.navAction(c, "refresh", tr("Refresh automations"), "refresh").Disabled(!m.Connected || !m.State.Automations || a.Loading).Clicked() {
				m.loadPhoneAutomations()
			}
			if !detail && m.navAction(c, "create", tr("New automation"), "plus").Disabled(!m.Connected || !m.State.AutomationCreate).Clicked() {
				m.OpenAutomationCreate()
			}
		},
	})
	ui.Scroll(c.Key("automations-content")).FillWidth().Grow(1).MinHeight(0).Children(func() {
		ui.Column(c).FillWidth().Padding(16, 16, 28, 16).Gap(16).Children(func() {
			switch {
			case !m.Connected:
				message := tr("Connect to your desktop to view automations.")
				if a.Loaded {
					message = tr("Disconnected. Showing the last synced content.")
				}
				ui.Text(c, message).FontSize(m.Font(13)).TextColor(p.muted)
			case !m.State.Automations:
				m.automationPhoneEmpty(c, tr("Desktop update required"), tr("Update to view automations. If already updated, try again shortly."))
				return
			}
			if a.Err != "" {
				ui.Text(c, a.Err).FontSize(m.Font(14)).TextColor(widgets.Danger)
			}
			if !detail && m.Connected && !m.State.AutomationCreate {
				ui.Text(c, tr("Update the desktop app to create automations on your phone")).FontSize(m.Font(13)).TextColor(p.muted)
			}
			if !a.Loaded {
				if a.Loading {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Spinner(c)
						ui.Text(c, tr("Loading…")).TextColor(p.muted)
					})
				}
				return
			}
			if detail {
				for _, v := range a.List {
					if v.ID == a.Detail {
						m.automationPhoneDetail(c, v)
						return
					}
				}
				ui.Text(c, tr("This automation was deleted")).TextColor(p.muted)
				return
			}
			if len(a.List) == 0 {
				message := tr("Tap the top-right button to create a task and schedule.")
				if !m.State.AutomationCreate {
					message = tr("Create one on your desktop or in a conversation.")
				}
				m.automationPhoneEmpty(c, tr("No automations yet"), message)
				return
			}
			m.automationPhoneAttention(c.Key("attention"), a.List)
			ui.Column(c).FillWidth().Gap(12).Children(func() {
				for _, v := range a.List {
					m.automationPhoneRow(c.Key(v.ID), v)
				}
			})
			m.automationPhoneBriefing(c.Key("briefing"))
		})
	})
}

func (m *App) automationPhoneEmpty(c *ui.Context, title, text string) {
	p := m.Pal
	ui.Column(c).FillWidth().MinHeight(280).Gap(12).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
		widgets.Icon(c, "clock", 30, p.muted)
		ui.Text(c, title).FontSize(m.Font(18)).FontWeight(600).TextAlign(ui.Center)
		ui.Text(c, text).MaxWidth(280).FontSize(m.Font(14)).TextColor(p.muted).TextAlign(ui.Center).LineHeight(1.5)
	})
}

// automationPhoneRow is one automation as a card: who runs it where, when
// it wakes, and how it last went.
func (m *App) automationPhoneRow(c *ui.Context, v automation.View) {
	p := m.Pal
	// A card: it shrinks under a finger, and comes, goes and makes room as
	// a table's row.
	b := m.phoneCard(c).FillWidth().Column().AlignItems(ui.Start).Padding(16).Gap(12).Radius(mobileRadiusGroup).Background(m.groupedSurface()).Label(v.Name).Transition(widgets.RowMotion)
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
		ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
			tile := ui.Box(c).Size(40, 40).Shrink(0).Radius(mobileRadiusControl).Background(m.settingsBackground()).AlignItems(ui.Center).Justify(ui.Center)
			if !v.Enabled {
				tile.Opacity(0.5)
			}
			tile.Children(func() { widgets.AgentIcon(c, v.Agent, 21) })
			ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
				name := ui.Text(c, v.Name).FontSize(m.Font(17)).FontWeight(600).MaxLines(2)
				if !v.Enabled {
					name.TextColor(p.muted)
				}
				ui.Text(c, m.automationPhoneProject(v)+" · "+appmodel.AgentName(v.Agent)).FontSize(m.Font(13)).TextColor(p.muted).MaxLines(1)
			})
			widgets.Icon(c, "chevron-right", 14, p.muted)
		})
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Start).Children(func() {
			widgets.Icon(c, "clock", 14, p.muted).Margin(3, 0, 0, 0)
			ui.Text(c, automationPhoneWhen(v)).FontSize(m.Font(14)).LineHeight(1.4).Grow(1).MinWidth(0).MaxLines(3)
		})
		m.hairline(c)
		ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
			next := ""
			if v.Enabled {
				next = automationPhoneNext(v)
			}
			ui.Text(c, next).FontSize(m.Font(13)).TextColor(p.muted).Grow(1).MinWidth(0).MaxLines(2)
			ui.Row(c).Shrink(0).Gap(6).Padding(4, 10).Radius(999).Background(m.settingsBackground()).AlignItems(ui.Center).Children(func() {
				if v.Running {
					ui.Spinner(c).FontSize(m.Font(10))
				} else {
					widgets.Dot(c, color, 7)
				}
				ui.Text(c, label).FontSize(m.Font(12)).FontWeight(500).TextColor(color).SingleLine()
			})
		})
	})
	if b.Clicked() {
		m.Autos.Detail, m.Autos.InstructionsOpen = v.ID, false
		m.Router().Push("/automation")
	}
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

func (m *App) automationPhoneDetail(c *ui.Context, v automation.View) {
	p := m.Pal
	ui.Column(c).FillWidth().PaddingX(4).Gap(6).Children(func() {
		ui.Text(c, v.Name).FontSize(m.Font(26)).FontWeight(700)
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			widgets.AgentIcon(c, v.Agent, 16)
			ui.Text(c, m.automationPhoneProject(v)+" · "+appmodel.AgentName(v.Agent)).FontSize(m.Font(14)).TextColor(p.muted)
		})
	})
	m.settingsGroup(c.Key("schedule"), "", "", func() {
		ui.Column(c).FillWidth().Padding(14, 16).Gap(10).Children(func() {
			ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
				ui.Text(c, tr("Next run")).Grow(1).FontSize(m.Font(13)).TextColor(p.muted)
				status := tr("Enabled")
				if !v.Enabled {
					status = tr("Paused")
				}
				if v.Running {
					status = tr("Running")
					ui.Spinner(c).FontSize(m.Font(12))
				}
				ui.Text(c, status).FontSize(m.Font(13)).FontWeight(500).TextColor(p.muted)
			})
			if v.Enabled && !v.Next.IsZero() {
				ui.Row(c).FillWidth().Wrap().Gap(10).AlignItems(ui.Baseline).Children(func() {
					ui.Text(c, v.Next.Format("15:04")).FontSize(m.Font(32)).FontWeight(600)
					ui.Text(c, fmt.Sprintf(tr("%d/%d %s"), v.Next.Month(), v.Next.Day(), tr(automation.WeekdayNames[v.Next.Weekday()]))).FontSize(m.Font(14)).TextColor(p.muted)
				})
			}
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				widgets.Icon(c, "clock", 14, p.muted)
				ui.Text(c, automationPhoneWhen(v)).FontSize(m.Font(14)).TextColor(p.muted).Wrap()
			})
			label := tr("Run now")
			if v.Running {
				label = tr("Running")
			} else if m.Autos.RunRequest != "" && m.Autos.RunID == v.ID {
				label = tr("Starting…")
			}
			if m.primaryActionButton(c, "run", label, !m.Connected || !m.State.AutomationRun || v.Running || m.Autos.RunRequest != "").Clicked() {
				m.runPhoneAutomation(v.ID)
			}
			if m.Connected && !m.State.AutomationRun {
				ui.Text(c, tr("Update the desktop app to run now")).FontSize(m.Font(13)).TextColor(p.muted)
			}
			if m.Autos.RunID == v.ID && m.Autos.runErr != "" {
				ui.Text(c, m.Autos.runErr).FontSize(m.Font(13)).TextColor(p.danger)
			}
		})
	})
	m.settingsGroup(c.Key("instructions-group"), "", "", func() {
		ui.Column(c).FillWidth().Padding(14, 16).Gap(10).Children(func() {
			long := len([]rune(v.Instructions)) > 100 || strings.Count(v.Instructions, "\n") > 2
			if long {
				label := tr("Expand instructions")
				if m.Autos.InstructionsOpen {
					label = tr("Collapse instructions")
				}
				b := m.phoneButton(c.Key("instructions")).FillWidth().Padding(0).Background(ui.Transparent).Label(label)
				b.Children(func() {
					ui.Text(c, tr("Task instructions")).Grow(1).FontSize(m.Font(16)).FontWeight(600)
					widgets.Turn(widgets.Icon(c.Key("chevron"), "chevron-down", 14, p.muted), m.Autos.InstructionsOpen, 180)
				})
				if b.Clicked() {
					m.Autos.InstructionsOpen = !m.Autos.InstructionsOpen
				}
			} else {
				ui.Text(c, tr("Task instructions")).FontSize(m.Font(16)).FontWeight(600)
			}
			body := ui.Text(c, msgfmt.NativeText(v.Instructions)).FontSize(m.Font(15)).LineHeight(1.55).Selectable()
			if long && !m.Autos.InstructionsOpen {
				body.MaxLines(3)
			}
			if v.Check != "" {
				ui.Column(c).FillWidth().Padding(12).Gap(6).Radius(mobileRadiusControl).Background(m.groupedFieldBackground(true)).Children(func() {
					ui.Text(c, fmt.Sprintf(tr("Completion criteria · Up to %d turns"), v.Rounds)).FontSize(m.Font(12)).TextColor(p.muted)
					ui.Text(c, v.Check).FontSize(m.Font(13)).Font(widgets.MonoFont).Selectable()
				})
			}
		})
	})

	m.automationPhoneReviews(c.Key("reviews"), v)
	runsTitle := tr("Run history")
	if len(v.Runs) > 0 {
		runsTitle += " · " + fmt.Sprintf(tr("%d runs"), len(v.Runs))
	}
	m.settingsGroup(c.Key("runs-group"), runsTitle, "", func() {
		if len(v.Runs) == 0 {
			ui.Row(c).FillWidth().MinHeight(52).Padding(12, 16).AlignItems(ui.Center).Children(func() {
				ui.Text(c, tr("No runs yet")).FontSize(m.Font(15)).TextColor(p.muted)
			})
			return
		}
		ui.Column(c).FillWidth().Children(func() {
			for i := len(v.Runs) - 1; i >= 0; i-- {
				m.automationPhoneRun(c.Key(i), v, v.Runs[i], v.Running && i == len(v.Runs)-1)
				if i > 0 {
					m.settingsSeparator(c.Key(i))
				}
			}
		})
	})
}

func (m *App) automationPhoneRunColor(result string) ui.Color {
	switch result {
	case automation.Passed:
		return m.Pal.ok
	case automation.Failed, automation.Interrupted:
		return m.Pal.warn
	default:
		return m.Pal.muted
	}
}

func (m *App) automationPhoneRun(c *ui.Context, v automation.View, r automation.Run, running bool) {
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
	ui.Column(c).FillWidth().Padding(12, 16).Gap(8).Transition(widgets.Follow).Children(func() {
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			meta := r.Started.Format("01/02 15:04")
			if r.Rounds > 1 {
				meta += fmt.Sprintf(tr(" · Turn %d/%d"), max(r.Round, 1), r.Rounds)
			}
			meta += automation.VerdictLabel(r.Verdict) + automation.CoverageLabel(r) + automation.RefusedLabel(r)
			if r.Quiet {
				meta += tr(" · Nothing new, not notified")
			}
			ui.Text(c, meta).Grow(1).MinWidth(0).FontSize(m.Font(13)).TextColor(p.muted)
			label := automation.ResultLabel(r.Result)
			if running {
				label = tr("Running")
				ui.Spinner(c).FontSize(m.Font(12))
			} else {
				ui.Box(c).Size(5, 5).Radius(2.5).Background(m.automationPhoneRunColor(r.Result))
			}
			ui.Text(c, label).FontSize(m.Font(13)).TextColor(p.muted)
		})
		if label := automation.WorktreeLabel(r); label != "" {
			ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
				widgets.Icon(c, "git-branch", 13, p.muted)
				ui.Text(c, label).Grow(1).MinWidth(0).FontSize(m.Font(13)).TextColor(p.muted)
			})
		}
		if summary != "" {
			t := ui.Text(c, msgfmt.NativeText(summary)).FontSize(m.Font(15)).LineHeight(1.5).Selectable()
			if expandable && !expanded {
				t.MaxLines(2)
			}
		}
		if expanded && r.Report != nil {
			// The report opens down under the summary; what follows it in
			// the run, and the runs after, slide with it.
			report := r.Report
			ui.Column(c.Key("report")).FillWidth().Gap(10).Transition(widgets.Disclosure).Children(func() {
				if report.Summary != "" && strings.TrimSpace(report.Summary) != strings.TrimSpace(summary) {
					ui.Text(c, msgfmt.NativeText(report.Summary)).FontSize(m.Font(14)).LineHeight(1.6).Selectable()
				}
				for _, finding := range report.Findings {
					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Start).Children(func() {
						ui.Text(c, "•").FontSize(m.Font(14)).TextColor(p.muted)
						ui.Text(c, msgfmt.NativeText(finding)).Grow(1).MinWidth(0).FontSize(m.Font(14)).LineHeight(1.6).Selectable()
					})
				}
				for _, metric := range report.Metrics {
					ui.Text(c, msgfmt.NativeText(metric.Text())).FontSize(m.Font(14)).Selectable()
				}
				for _, artifact := range report.Artifacts {
					ui.Text(c, msgfmt.NativeText(artifact)).FontSize(m.Font(14)).TextColor(p.muted).Selectable()
				}
				if report.NeedsUser {
					ui.Text(c, tr("Needs your attention")).FontSize(m.Font(14)).TextColor(p.warn)
				}
			})
		}
		ui.Row(c.Key("run-actions")).FillWidth().Wrap().Gap(24).Transition(widgets.Follow).Children(func() {
			if expandable {
				label := tr("View result")
				if expanded {
					label = tr("Collapse result")
				}
				b := m.phoneButton(c.Key("result")).Padding(0).Gap(6).Background(ui.Transparent).Label(label)
				b.Children(func() {
					ui.Text(c, label).FontSize(m.Font(14)).ContentTransition(ui.ContentTransition{})
					widgets.Turn(widgets.Icon(c.Key("chevron"), "chevron-down", 12, p.muted), expanded, 180)
				})
				if b.Clicked() {
					if m.Autos.openRuns == nil {
						m.Autos.openRuns = map[string]bool{}
					}
					m.Autos.openRuns[key] = !expanded
				}
			}
			if t, ok := m.AutomationRunThread(v, r); ok {
				b := m.phoneButton(c.Key("conversation")).Padding(0).Gap(6).Background(ui.Transparent).Label(tr("Open run conversation"))
				b.Children(func() {
					widgets.Icon(c, "message-circle", 14, p.muted)
					ui.Text(c, tr("Open conversation")).FontSize(m.Font(14))
				})
				if b.Clicked() {
					m.OpenThread(t)
				}
			} else if r.Thread != 0 || r.ServerID != "" {
				ui.Text(c, tr("Conversation unavailable")).AlignSelf(ui.Center).FontSize(m.Font(12)).TextColor(p.muted)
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
func (m *App) automationPhoneAttention(c *ui.Context, list []automation.View) {
	items := automation.NeedsAttention(list)
	if len(items) == 0 {
		return
	}
	p := m.Pal
	ui.Column(c).FillWidth().Padding(14, 16).Gap(10).Radius(mobileRadiusGroup).Background(m.groupedSurface()).Transition(widgets.Reveal).Children(func() {
		ui.Text(c, tr("Needs you")+" · "+fmt.Sprint(len(items))).FontSize(m.Font(13)).FontWeight(600).TextColor(p.warn)
		for i, it := range items {
			b := m.phoneButton(c.Key(fmt.Sprint(i, it.ID, it.Kind))).FillWidth().Column().AlignItems(ui.Start).Padding(0).Gap(2).Background(ui.Transparent).Label(it.Name)
			b.Children(func() {
				ui.Text(c, it.Name+" · "+automation.AttentionLabel(it.Kind)).FontSize(m.Font(15)).FontWeight(500).MaxLines(1)
				if it.Detail != "" {
					ui.Text(c, it.Detail).FontSize(m.Font(13)).TextColor(p.muted).MaxLines(2)
				}
			})
			if b.Clicked() {
				m.Autos.Detail = it.ID
				m.Router().Push("/automation")
			}
			if !it.Run.IsZero() && m.State.AutomationReview {
				h := m.phoneButton(c.Key(fmt.Sprint("handled", i, it.ID))).Padding(0).Background(ui.Transparent).Label(tr("Mark handled"))
				h.Children(func() {
					ui.Text(c, tr("Mark handled")).FontSize(m.Font(13)).TextColor(p.warn)
				})
				if h.Clicked() {
					m.sendPhoneHandled(it.ID, it.Run)
				}
			}
		}
	})
}
