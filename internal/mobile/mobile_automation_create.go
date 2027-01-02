package mobile

import (
	"encoding/json"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/agent/profile"
	"miya/internal/appmodel"
	"miya/internal/automation"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

type mobileAutomationForm struct {
	Request, Project, Agent, ProfileID string
	Draft                              *automation.View
	Enabled                            bool
	Pending, Op                        string
	requestedAt                        time.Time
	err                                string
	// Keep both the key and payload after an uncertain send, so retrying
	// creates exactly the same automation, including across reconnects.
	CreateKey     string
	CreatePayload json.RawMessage
}

func (m *App) OpenAutomationCreate() {
	f := &m.Autos.Form
	if f.Project == "" {
		ag := m.composerAgent()
		pid := ""
		if len(m.State.Profiles) > 0 && ag != "" {
			pid = m.composerProfileID(ag)
		}
		*f = mobileAutomationForm{Project: m.selectedProject().Path, Agent: ag, ProfileID: pid, Enabled: true}
	}
	m.Router().Push("/automation/new")
}

// OpenAutomationDraftFromWorkItem pre-fills a new mobile automation draft from
// an accepted work item with Enabled=false so the person explicitly reviews
// and enables it before saving.
func (m *App) OpenAutomationDraftFromWorkItem(it appmodel.WorkItem) {
	ag := m.composerAgent()
	pid := ""
	if len(m.State.Profiles) > 0 && ag != "" {
		pid = m.composerProfileID(ag)
	}
	project := m.selectedProject().Path
	if it.WorkspacePath != "" && m.isAuthorizedPhoneProject(it.WorkspacePath) {
		project = it.WorkspacePath
	}
	m.Autos.Form = mobileAutomationForm{
		Request:   widgets.AutomationDraftPromptFromWorkItem(it),
		Project:   project,
		Agent:     ag,
		ProfileID: pid,
		Enabled:   false,
	}
	m.Router().Push("/automation/new")
	m.Refresh()
}

func (m *App) sendAutomationForm(op string) {
	f := &m.Autos.Form
	if f.Pending != "" || !m.Connected || m.Conn == nil || !m.State.AutomationCreate {
		return
	}
	r := remote.Request{Op: op, RequestID: automation.NewID() + automation.NewID(), Text: f.Request, Project: f.Project, Agent: f.Agent, ProfileID: f.ProfileID}
	switch op {
	case "automation-draft":
		if strings.TrimSpace(f.Request) == "" || f.CreateKey != "" {
			return
		}
		f.Draft = nil
	case "automation-create":
		if f.Draft == nil {
			return
		}
		if f.CreateKey == "" {
			a := f.Draft.Automation
			a.ID, a.Project, a.Agent, a.ProfileID, a.Request, a.Enabled = "", f.Project, f.Agent, f.ProfileID, strings.TrimSpace(f.Request), f.Enabled
			if err := a.Normalize(); err != nil {
				f.err = err.Error()
				return
			}
			f.CreateKey = r.RequestID
			f.CreatePayload, _ = json.Marshal(a)
		}
		r.RequestID, r.Automation = f.CreateKey, f.CreatePayload
	default:
		return
	}
	f.Pending, f.Op, f.err, f.requestedAt = r.RequestID, op, "", time.Now()
	conn, gen := m.Conn, m.Generation
	go func() {
		if err := conn.Send(r); err != nil {
			m.onMain(gen, func() {
				if m.Conn == conn && f.Pending == r.RequestID {
					f.Pending, f.err = "", tr("Failed to send. Try again: ")+err.Error()
				}
			})
		}
	}()
}

func (m *App) ReceiveAutomationForm(op string, raw json.RawMessage, message string) {
	f := &m.Autos.Form
	var result phoneproto.AutomationFormResult
	if json.Unmarshal(raw, &result) != nil || result.RequestID == "" || result.RequestID != f.Pending || op != f.Op {
		return
	}
	defer m.Refresh()
	f.Pending, f.err = "", message
	if message != "" {
		if op == "automation-create" {
			f.CreateKey, f.CreatePayload = "", nil
		}
		return
	}
	if result.View == nil || result.View.ID == "" {
		f.err = tr("Failed to load automation data. Try again.")
		return
	}
	if op == "automation-draft" {
		f.Draft = result.View
		return
	}
	v := *result.View
	replaced := false
	for i := range m.Autos.List {
		if m.Autos.List[i].ID == v.ID {
			m.Autos.List[i], replaced = v, true
		}
	}
	if !replaced {
		m.Autos.List = append(m.Autos.List, v)
	}
	m.Autos.Loaded, m.Autos.Err, m.Autos.RequestedAt = true, "", time.Time{}
	*f = mobileAutomationForm{}
	if m.Router().Path() == "/automation/new" {
		m.Autos.Detail = v.ID
		m.Router().Back()
		m.Router().Push("/automation")
	}
}

func (m *App) InterruptAutomationForm() {
	f := &m.Autos.Form
	if f.Pending != "" {
		f.Pending, f.err = "", tr("Disconnected. Reconnect to try again.")
		m.Refresh()
	}
}

func (m *App) automationCreatePage() {
	f, p := &m.Autos.Form, m.Pal
	m.navBar(navBarOptions{
		Path:  "/automation/new",
		Title: tr("New automation"),
	})
	// Clearing a generated preview while typing must leave the focused
	// request editor mounted until its text and selection have committed.
	discarded := ui.NewSignal[uint64](0)
	previewRevision := func() uint64 { return m.revision().Get() + discarded.Get() }
	mobilePageBody("automation-form", 20, func() {
		widgets.TimedView(func() { m.revision().Get() }, func(after func(time.Duration)) {
			if f.Pending != "" {
				limit := 150 * time.Second
				if f.Op == "automation-create" {
					limit = 30 * time.Second
				}
				if wait := time.Until(f.requestedAt.Add(limit)); wait > 0 {
					after(wait)
				} else {
					f.Pending, f.err = "", tr("Request timed out. Try again.")
					m.Refresh()
				}
			}
			locked := f.Pending != "" || f.CreateKey != ""
			name := f.Project
			for _, project := range m.State.Projects {
				if project.Path == f.Project {
					name = project.Name
				}
			}
			m.settingsGroup("", "", func() {
				pick := m.settingsValueRow(tr("Automation project"), tr("Projects"), name, "chevron-down").Disabled(locked)
				pick.PopoverMenuButton(func(menu *ui.Menu) {
					for _, project := range m.State.Projects {
						menu.Item(project.Name).Radio(project.Path == f.Project).OnClick(func() {
							defer m.Refresh()
							f.Project, f.Draft, f.err = project.Path, nil, ""
						})
					}
				})
				m.settingsSeparator()
				agentName := tr("Sign in to an agent")
				if f.Agent != "" {
					agentName = appmodel.AgentName(f.Agent)
				}
				agentPick := m.settingsValueRow(tr("Agent"), tr("Agent"), agentName, "chevron-down").Disabled(locked)
				agentPick.PopoverMenuButton(func(menu *ui.Menu) {
					for _, agent := range m.availableAgentIDs() {
						menu.Item(appmodel.AgentName(agent)).Radio(f.Agent == agent).OnClick(func() {
							defer m.Refresh()
							if f.Agent != agent {
								pid := ""
								if len(m.State.Profiles) > 0 {
									pid = m.defaultProfileID(agent)
								}
								f.Agent, f.ProfileID, f.err = agent, pid, ""
								if f.Draft != nil {
									f.Draft.Agent, f.Draft.ProfileID = agent, pid
								}
							}
						})
					}
				})
				if usable := m.usableProfiles(f.Agent); len(usable) > 1 || (f.ProfileID != "" && f.ProfileID != profile.LegacyID(f.Agent)) {
					effective := strings.TrimSpace(f.ProfileID)
					if effective == "" {
						effective = m.defaultProfileID(f.Agent)
					}
					m.settingsSeparator()
					profPick := m.settingsValueRow(tr("Profile"), tr("Profile"), textutil.FirstNonEmpty(m.profileLabel(effective), tr("Default")), "chevron-down").Disabled(locked)
					profPick.PopoverMenuButton(func(menu *ui.Menu) {
						for _, v := range usable {
							menu.Item(textutil.FirstNonEmpty(v.Name, v.ID)).Radio(effective == v.ID).OnClick(func() {
								defer m.Refresh()
								f.ProfileID, f.err = v.ID, ""
								if f.Draft != nil {
									f.Draft.ProfileID = v.ID
								}
							})
						}
					})
				}
			})
			m.settingsGroup("", tr("Describe what to do and when. Your desktop will run it on schedule after saving."), func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(12, 16), s.Gap(12)).Children(func() {
					request := widgets.ValueSignal(&f.Request)
					m.mobileTextAreaSignal("request", request, tr("What to do"), tr("For example: Check new issues every weekday at 9 AM and summarize those that need attention"), 3, 6, true).Style(s.MinHeight(100)).Disabled(locked).OnChange(func() {
						if f.Draft != nil || f.err != "" {
							f.Draft, f.err = nil, ""
							discarded.Update(func(n uint64) uint64 { return n + 1 })
						}
					})
					label := tr("Generate settings")
					if f.Pending != "" && f.Op == "automation-draft" {
						label = tr("Generating…")
					}
					m.secondaryActionButton("draft", label, func() bool {
						return locked || !m.Connected || !m.State.AutomationCreate || f.Agent == "" || strings.TrimSpace(request.Get()) == ""
					}).OnClick(func() {
						defer m.Refresh()
						m.sendAutomationForm("automation-draft")
					})
				})
			})
		})

		// Only a new draft should replay the entrance animation. Refreshing
		// the controls inside it must not move the fields under the finger.
		ui.DynamicOn(func() *automation.View {
			previewRevision()
			return f.Draft
		}, func(draft *automation.View) {
			if draft == nil {
				return
			}
			ui.Column().Key("generated").Style(s.Width(s.Fill), s.Gap(20)).Style(widgets.Reveal).Children(func() {
				ui.DynamicOn(m.revision().Get, func(uint64) {
					m.automationDraftSettings(draft)
				})
			})
		})
	})
	ui.DynamicOn(previewRevision, func(uint64) {
		m.bottomActionBar(m.settingsBackground(), func() {
			if !m.Connected {
				ui.Text(tr("Connect to your desktop to continue creating")).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted))
			} else if !m.State.AutomationCreate {
				ui.Text(tr("Update the desktop app to create automations")).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted))
			}
			if f.err != "" {
				ui.Text(f.err).Key("error").Style(s.FontSize(m.Font(13)), s.TextColor(p.danger)).Style(widgets.Reveal)
			}
			label := tr("Create")
			if f.CreateKey != "" {
				label = tr("Retry creation")
			}
			if f.Pending != "" && f.Op == "automation-create" {
				label = tr("Saving…")
			}
			m.primaryActionButton("save", label, f.Draft == nil || f.Pending != "" || !m.Connected || !m.State.AutomationCreate).OnClick(func() {
				defer m.Refresh()
				m.sendAutomationForm("automation-create")
			})
		})
	})
}

func (m *App) automationDraftSettings(draft *automation.View) {
	f, p := &m.Autos.Form, m.Pal
	locked := f.Pending != "" || f.CreateKey != ""
	schedule := widgets.ValueSignal(&draft.Schedule)
	check := widgets.ValueSignal(&draft.Check)
	m.settingsGroupWithFooter(tr("Generated settings"), func() string {
		help := tr("Format: minute hour day month weekday. For example, 0 9 * * 1-5 runs at 9 AM on weekdays.")
		if text := strings.TrimSpace(schedule.Get()); text != "" {
			return automation.DescribeCron(text) + tr(" · Desktop local time") + "\n" + help
		}
		return help
	}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(12, 16), s.Gap(14)).Children(func() {
			ui.Show(func() bool { schedule.Get(); return draft.TimeMissing }, func() {
				ui.Text(tr("No time specified. Using 9:00 AM daily; you can change it below.")).Style(s.FontSize(m.Font(13)), s.TextColor(p.warn), s.LineHeight(1.4))
			})
			m.automationCreateField("name", tr("Name"), widgets.ValueSignal(&draft.Name), false, locked)
			m.automationCreateField("schedule", tr("Schedule"), schedule, false, locked)
			if len(draft.Triggers) > 0 || draft.Policy.Gate != nil {
				ui.Text(tr("Wakes: ")+automation.WakeText(draft.Automation, nil)+" · "+automation.PolicyText(draft.Policy)).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted), s.LineHeight(1.5))
			}
			m.automationCreateField("instructions", tr("Task instructions"), widgets.ValueSignal(&draft.Instructions), true, locked)
			m.automationCreateField("check", tr("Check command (optional)"), check, false, locked)
			ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				ui.Text(tr("Maximum turns")).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted))
				selectedTurn := max(0, min(4, draft.Rounds-1))
				m.mobileSegmented("rounds", tr("Maximum turns"), selectedTurn, func() bool { return locked || strings.TrimSpace(check.Get()) == "" }, func(idx int) {
					draft.Rounds = idx + 1
				}, "1", "2", "3", "4", "5")
			})
		})
	})
	m.settingsGroup("", "", func() {
		m.settingsSwitchRow("enabled", tr("Enable after saving"), &f.Enabled, tr("Enable after saving"), locked)
		m.settingsSeparator()
		carry := !draft.NoCarryOver
		m.settingsSwitchRow("carry", tr("Include previous result"), &carry, tr("Include previous result"), locked, func() {
			draft.NoCarryOver = !carry
		})
		m.settingsSeparator()
		m.settingsSwitchRow("worktree", tr("Run in a separate worktree"), &draft.Worktree, tr("Run in a separate worktree"), locked)
	})
}

func (m *App) automationCreateField(key, label string, value *ui.Signal[string], multiline, locked bool) {
	ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
		ui.Text(label).Style(s.FontSize(m.Font(13)), s.TextColor(m.Pal.muted))
		var input ui.Element
		if multiline {
			input = m.mobileTextAreaSignal("input", value, label, "", 3, 8, true).Element.Disabled(locked)
		} else {
			input = m.mobileInputSignal("input", value, label, "", true).Disabled(locked)
		}
		input.OnChange(func() {
			if key == "schedule" {
				m.Autos.Form.Draft.TimeMissing = false
			}
		})
	})
}
