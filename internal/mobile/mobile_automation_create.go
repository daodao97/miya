package mobile

import (
	"encoding/json"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/automation"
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

func (m *App) automationCreatePage() {
	widgets.TimedView(func() { m.revision().Get() }, func(after func(time.Duration)) {

		f, p := &m.Autos.Form, m.Pal
		if f.Pending != "" {
			limit := 150 * time.Second
			if f.Op == "automation-create" {
				limit = 30 * time.Second
			}
			if time.Since(f.requestedAt) > limit {
				f.Pending, f.err = "", tr("Request timed out. Try again.")
			}
			// TODO(mygo 1.0): after(d) asked for a frame later; after(d, fn) runs fn then (returning a cancel func): change state in fn
			after(time.Second)
		}
		locked := f.Pending != "" || f.CreateKey != ""
		m.navBar(navBarOptions{
			Path:  "/automation/new",
			Title: tr("New automation"),
		})
		ui.ScrollView().Key("automation-form").Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(16, 16, 28, 16), s.Gap(20)).Children(func() {
				name := f.Project
				for _, project := range m.State.Projects {
					if project.Path == f.Project {
						name = project.Name
					}
				}
				// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
				m.settingsGroup("", "", func() {
					// TODO(mygo 1.0): settingsButton no longer takes a context: give the key to the element it makes with .Key
					pick := m.settingsButton(tr("Automation project")).Style(s.Gap(12)).Disabled(locked)
					pick.Children(func() {
						// TODO(mygo 1.0): .FontSize(m.Font(17)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(tr("Projects")).Style(s.FontSize(m.Font(17)), s.NoShrink(true))
						// TODO(mygo 1.0): .FontSize(m.Font(16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(name).Style(s.Grow(1), s.MinWidth(0), s.FontSize(m.Font(16)), s.TextColor(p.muted), s.TextAlign(s.End), s.SingleLine(true), s.Ellipsis("…"))
						widgets.Icon("chevron-down", 14, p.muted)
					})
					pick.PopoverMenuButton(func(menu *ui.Menu) {
						for _, project := range m.State.Projects {
							// TODO(mygo 1.0): this handler changes f.Project, f.Draft, f.err, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
							menu.Item(project.Name).Radio(project.Path == f.Project).OnClick(func() {
								defer m.Refresh()
								f.Project, f.Draft, f.err = project.Path, nil, ""
							})
						}
					})
					m.settingsSeparator()
					// TODO(mygo 1.0): settingsButton no longer takes a context: give the key to the element it makes with .Key
					agentPick := m.settingsButton(tr("Agent")).Style(s.Gap(12)).Disabled(locked)
					agentPick.Children(func() {
						// TODO(mygo 1.0): .FontSize(m.Font(17)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(tr("Agent")).Style(s.FontSize(m.Font(17)), s.NoShrink(true))
						// TODO(mygo 1.0): .FontSize(m.Font(16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(func() string {
							if f.Agent == "" {
								return tr("Sign in to an agent")
							}
							return appmodel.AgentName(f.Agent)
						}).Style(s.Grow(1), s.MinWidth(0), s.FontSize(m.Font(16)), s.TextColor(p.muted), s.TextAlign(s.End), s.SingleLine(true), s.Ellipsis("…"))
						widgets.Icon("chevron-down", 14, p.muted)
					})
					agentPick.PopoverMenuButton(func(menu *ui.Menu) {
						for _, agent := range m.availableAgentIDs() {
							// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
							menu.Item(appmodel.AgentName(agent)).Radio(f.Agent == agent).OnClick(func() {
								defer m.Refresh()
								if f.Agent != agent {
									f.Agent, f.Draft, f.err = agent, nil, ""
								}
							})
						}
					})
				})
				// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
				m.settingsGroup("", tr("Describe what to do and when. Your desktop will run it on schedule after saving."), func() {
					ui.Column().Style(s.Width(s.Fill), s.Padding(12, 16), s.Gap(12)).Children(func() {
						input := m.mobileTextArea("request", &f.Request, tr("What to do"), tr("For example: Check new issues every weekday at 9 AM and summarize those that need attention"), 3, 6, true).Style(s.MinHeight(100)).Disabled(locked)
						// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
						input.OnChange(func() {
							f.Draft, f.err = nil, ""
						})
						label := tr("Generate settings")
						if f.Pending != "" && f.Op == "automation-draft" {
							label = tr("Generating…")
						}
						m.secondaryActionButton("draft", label, locked || !m.Connected || !m.State.AutomationCreate || f.Agent == "" || strings.TrimSpace(f.Request) == "").OnClick(func() {
							defer m.Refresh()
							m.sendAutomationForm("automation-draft")
						})
					})
				})
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if f.Draft != nil {
					// The settings rise in once generated, and fade as the
					// request changes.
					// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
					ui.Column().Key("generated").Style(s.Width(s.Fill), s.Gap(20)).Style(widgets.Reveal).Children(func() {
						scheduleHelp := tr("Format: minute hour day month weekday. For example, 0 9 * * 1-5 runs at 9 AM on weekdays.")
						if f.Draft.Schedule != "" {
							scheduleHelp = automation.DescribeCron(f.Draft.Schedule) + tr(" · Desktop local time") + "\n" + scheduleHelp
						}
						// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
						m.settingsGroup(tr("Generated settings"), scheduleHelp, func() {
							ui.Column().Style(s.Width(s.Fill), s.Padding(12, 16), s.Gap(14)).Children(func() {
								if f.Draft.TimeMissing {
									// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
									// TODO(mygo 1.0): .TextColor(p.warn) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
									ui.Text(tr("No time specified. Using 9:00 AM daily; you can change it below.")).Style(s.FontSize(m.Font(13)), s.TextColor(p.warn), s.LineHeight(1.4))
								}
								m.automationCreateField("name", tr("Name"), &f.Draft.Name, false, locked)
								m.automationCreateField("schedule", tr("Schedule"), &f.Draft.Schedule, false, locked)
								if len(f.Draft.Triggers) > 0 || f.Draft.Policy.Gate != nil {
									// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
									// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
									ui.Text(tr("Wakes: ")+automation.WakeText(f.Draft.Automation, nil)+" · "+automation.PolicyText(f.Draft.Policy)).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted), s.LineHeight(1.5))
								}
								m.automationCreateField("instructions", tr("Task instructions"), &f.Draft.Instructions, true, locked)
								m.automationCreateField("check", tr("Check command (optional)"), &f.Draft.Check, false, locked)
								ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
									// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
									// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
									ui.Text(tr("Maximum turns")).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted))
									selectedTurn := max(0, min(4, f.Draft.Rounds-1))
									m.mobileSegmented("rounds", tr("Maximum turns"), selectedTurn, locked || f.Draft.Check == "", func(idx int) {
										f.Draft.Rounds = idx + 1
									}, "1", "2", "3", "4", "5")
								})
							})
						})
						// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
						m.settingsGroup("", "", func() {
							m.settingsSwitchRow("enabled", tr("Enable after saving"), &f.Enabled, tr("Enable after saving"), locked)
							m.settingsSeparator()
							carry := !f.Draft.NoCarryOver
							m.settingsSwitchRow("carry", tr("Include previous result"), &carry, tr("Include previous result"), locked, func() {
								f.Draft.NoCarryOver = !carry
							})
							m.settingsSeparator()
							m.settingsSwitchRow("worktree", tr("Run in a separate worktree"), &f.Draft.Worktree, tr("Run in a separate worktree"), locked)
						})
					})
				}
			})
		})
		m.bottomActionBar(m.settingsBackground(), func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !m.Connected {
				// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("Connect to your desktop to continue creating")).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted))
			} else if !m.State.AutomationCreate {
				// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("Update the desktop app to create automations")).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted))
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if f.err != "" {
				// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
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

func (m *App) automationCreateField(key, label string, value *string, multiline, locked bool) {
	ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
		// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(m.Pal.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(label).Style(s.FontSize(m.Font(13)), s.TextColor(m.Pal.muted))
		var input ui.Element
		if multiline {
			input = m.mobileTextArea("input", value, label, "", 3, 8, true).Disabled(locked)
		} else {
			input = m.mobileInput("input", value, label, "", true).Disabled(locked)
		}
		input.OnChange(func() {
			if key == "schedule" {
				m.Autos.Form.Draft.TimeMissing = false
			}
		})
	})
}
