package mobile

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/automation"
	"miya/internal/chat/model"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
	"miya/internal/widgets"
)

type mobileAutomationForm struct {
	Request, Project, Agent string
	Draft                   *automation.View
	Enabled                 bool
	Pending, Op             string
	requestedAt             time.Time
	err                     string
	// Keep both the key and payload after an uncertain send, so retrying
	// creates exactly the same automation, including across reconnects.
	CreateKey     string
	CreatePayload json.RawMessage
}

func (m *App) OpenAutomationCreate() {
	f := &m.Autos.Form
	if f.Project == "" {
		*f = mobileAutomationForm{Project: m.selectedProject().Path, Agent: m.composerAgent(), Enabled: true}
	}
	m.Router().Push("/automation/new")
}

func (m *App) sendAutomationForm(op string) {
	f := &m.Autos.Form
	if f.Pending != "" || !m.Connected || m.Conn == nil || !m.State.AutomationCreate {
		return
	}
	r := remote.Request{Op: op, RequestID: automation.NewID() + automation.NewID(), Text: f.Request, Project: f.Project, Agent: f.Agent}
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
			a.ID, a.Project, a.Agent, a.Request, a.Enabled = "", f.Project, f.Agent, strings.TrimSpace(f.Request), f.Enabled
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
	}
}

func (m *App) automationCreatePage(c *ui.Context) {
	f, p := &m.Autos.Form, m.Pal
	if f.Pending != "" {
		limit := 150 * time.Second
		if f.Op == "automation-create" {
			limit = 30 * time.Second
		}
		if time.Since(f.requestedAt) > limit {
			f.Pending, f.err = "", tr("Request timed out. Try again.")
		}
		c.After(time.Second)
	}
	locked := f.Pending != "" || f.CreateKey != ""
	m.navBar(c, navBarOptions{
		Path:  "/automation/new",
		Title: tr("New automation"),
	})
	ui.Scroll(c.Key("automation-form")).FillWidth().Grow(1).MinHeight(0).Children(func() {
		ui.Column(c).FillWidth().Padding(16, 16, 28, 16).Gap(20).Children(func() {
			name := f.Project
			for _, project := range m.State.Projects {
				if project.Path == f.Project {
					name = project.Name
				}
			}
			m.settingsGroup(c.Key("target"), "", "", func() {
				pick := m.settingsButton(c.Key("project"), tr("Automation project")).Gap(12).Disabled(locked)
				pick.Children(func() {
					ui.Text(c, tr("Projects")).FontSize(m.Font(17)).Shrink(0)
					ui.Text(c, name).Grow(1).MinWidth(0).FontSize(m.Font(16)).TextColor(p.muted).TextAlign(ui.End).SingleLine().Ellipsis("…")
					widgets.Icon(c, "chevron-down", 14, p.muted)
				})
				pick.PopoverMenuButton(func(menu *ui.Menu) {
					for _, project := range m.State.Projects {
						if menu.Item(project.Name).Radio(project.Path == f.Project).Chosen() {
							f.Project, f.Draft, f.err = project.Path, nil, ""
						}
					}
				})
				m.settingsSeparator(c)
				agentPick := m.settingsButton(c.Key("agent"), tr("Agent")).Gap(12).Disabled(locked)
				agentPick.Children(func() {
					ui.Text(c, tr("Agent")).FontSize(m.Font(17)).Shrink(0)
					ui.Text(c, appmodel.AgentName(f.Agent)).Grow(1).MinWidth(0).FontSize(m.Font(16)).TextColor(p.muted).TextAlign(ui.End).SingleLine().Ellipsis("…")
					widgets.Icon(c, "chevron-down", 14, p.muted)
				})
				agentPick.PopoverMenuButton(func(menu *ui.Menu) {
					for _, agent := range model.Backends {
						if menu.Item(appmodel.AgentName(agent)).Radio(f.Agent == agent).Chosen() && f.Agent != agent {
							f.Agent, f.Draft, f.err = agent, nil, ""
						}
					}
				})
			})
			m.settingsGroup(c.Key("request-group"), "", tr("Describe what to do and when. Your desktop will run it on schedule after saving."), func() {
				ui.Column(c).FillWidth().Padding(12, 16).Gap(12).Children(func() {
					input := m.mobileTextArea(c, "request", &f.Request, tr("What to do"), tr("For example: Check new issues every weekday at 9 AM and summarize those that need attention"), 3, 6, true).MinHeight(100).Disabled(locked)
					if input.Changed() {
						f.Draft, f.err = nil, ""
					}
					label := tr("Generate settings")
					if f.Pending != "" && f.Op == "automation-draft" {
						label = tr("Generating…")
					}
					if m.secondaryActionButton(c, "draft", label, locked || !m.Connected || !m.State.AutomationCreate || strings.TrimSpace(f.Request) == "").Clicked() {
						m.sendAutomationForm("automation-draft")
					}
				})
			})
			if f.Draft != nil {
				// The settings rise in once generated, and fade as the
				// request changes.
				ui.Column(c.Key("generated")).FillWidth().Gap(20).Transition(widgets.Reveal).Children(func() {
					scheduleHelp := tr("Format: minute hour day month weekday. For example, 0 9 * * 1-5 runs at 9 AM on weekdays.")
					if f.Draft.Schedule != "" {
						scheduleHelp = automation.DescribeCron(f.Draft.Schedule) + tr(" · Desktop local time") + "\n" + scheduleHelp
					}
					m.settingsGroup(c.Key("generated-fields"), tr("Generated settings"), scheduleHelp, func() {
						ui.Column(c).FillWidth().Padding(12, 16).Gap(14).Children(func() {
							if f.Draft.TimeMissing {
								ui.Text(c, tr("No time specified. Using 9:00 AM daily; you can change it below.")).FontSize(m.Font(13)).TextColor(p.warn).LineHeight(1.4)
							}
							m.automationCreateField(c, "name", tr("Name"), &f.Draft.Name, false, locked)
							m.automationCreateField(c, "schedule", tr("Schedule"), &f.Draft.Schedule, false, locked)
							if len(f.Draft.Triggers) > 0 || f.Draft.Policy.Gate != nil {
								ui.Text(c, tr("Wakes: ")+automation.WakeText(f.Draft.Automation, nil)+" · "+automation.PolicyText(f.Draft.Policy)).FontSize(m.Font(13)).TextColor(p.muted).LineHeight(1.5)
							}
							m.automationCreateField(c, "instructions", tr("Task instructions"), &f.Draft.Instructions, true, locked)
							m.automationCreateField(c, "check", tr("Check command (optional)"), &f.Draft.Check, false, locked)
							ui.Column(c).FillWidth().Gap(6).Children(func() {
								ui.Text(c, tr("Maximum turns")).FontSize(m.Font(13)).TextColor(p.muted)
								selectedTurn := max(0, min(4, f.Draft.Rounds-1))
								if idx, changed := m.mobileSegmented(c, "rounds", tr("Maximum turns"), selectedTurn, locked || f.Draft.Check == "", "1", "2", "3", "4", "5"); changed {
									f.Draft.Rounds = idx + 1
								}
							})
						})
					})
					m.settingsGroup(c.Key("generated-options"), "", "", func() {
						m.settingsSwitchRow(c, "enabled", tr("Enable after saving"), &f.Enabled, tr("Enable after saving"), locked)
						m.settingsSeparator(c)
						carry := !f.Draft.NoCarryOver
						if m.settingsSwitchRow(c, "carry", tr("Include previous result"), &carry, tr("Include previous result"), locked) {
							f.Draft.NoCarryOver = !carry
						}
						m.settingsSeparator(c)
						m.settingsSwitchRow(c, "worktree", tr("Run in a separate worktree"), &f.Draft.Worktree, tr("Run in a separate worktree"), locked)
					})
				})
			}
		})
	})
	m.bottomActionBar(c, m.settingsBackground(), func() {
		if !m.Connected {
			ui.Text(c, tr("Connect to your desktop to continue creating")).FontSize(m.Font(13)).TextColor(p.muted)
		} else if !m.State.AutomationCreate {
			ui.Text(c, tr("Update the desktop app to create automations")).FontSize(m.Font(13)).TextColor(p.muted)
		}
		if f.err != "" {
			ui.Text(c.Key("error"), f.err).FontSize(m.Font(13)).TextColor(p.danger).Transition(widgets.Reveal)
		}
		label := tr("Create")
		if f.CreateKey != "" {
			label = tr("Retry creation")
		}
		if f.Pending != "" && f.Op == "automation-create" {
			label = tr("Saving…")
		}
		if m.primaryActionButton(c, "save", label, f.Draft == nil || f.Pending != "" || !m.Connected || !m.State.AutomationCreate).Clicked() {
			m.sendAutomationForm("automation-create")
		}
	})
}

func (m *App) automationCreateField(c *ui.Context, key, label string, value *string, multiline, locked bool) {
	ui.Column(c.Key(key)).FillWidth().Gap(6).Children(func() {
		ui.Text(c, label).FontSize(m.Font(13)).TextColor(m.Pal.muted)
		var input ui.Element
		if multiline {
			input = m.mobileTextArea(c, "input", value, label, "", 3, 8, true).Disabled(locked)
		} else {
			input = m.mobileInput(c, "input", value, label, "", true).Disabled(locked)
		}
		if key == "schedule" && input.Changed() {
			m.Autos.Form.Draft.TimeMissing = false
		}
	})
}
