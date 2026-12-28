package desktopui

import (
	"context"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	svcproto "miya/internal/service/protocol"
	"miya/internal/service/workspaces"
	"miya/internal/widgets"
)

type agentDeviceMenu struct {
	open    bool
	device  model.AgentDevice
	cancel  context.CancelFunc
	options []svcproto.AgentOption
	problem string
	lookup  func(context.Context, string) ([]svcproto.AgentOption, error)
}

func (m *agentDeviceMenu) close() {
	if m.cancel != nil {
		m.cancel()
	}
	*m = agentDeviceMenu{lookup: m.lookup}
}

// Keep the current selection intact until the user chooses a specific
// account. Closing the picker or changing computers discards late replies.
func (app *App) loadAgentDevice(item workspaces.Workspace) {
	m := &app.agentDevice
	m.close()
	m.open = true
	m.device = model.AgentDevice{ID: item.ID, Name: item.Name}
	if item.Link == "" {
		m.problem = tr("The agent computer is no longer paired. Check your workspaces.")
		app.Bump()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	load := m.lookup
	if load == nil {
		load = workspaces.AgentCatalog
	}
	app.Bump()
	go func() {
		options, err := load(ctx, item.Link)
		app.C.Dispatch(func() {
			if ctx.Err() != nil {
				return
			}
			cancel()
			m.cancel = nil
			switch {
			case err != nil:
				m.problem = workspaces.AgentConnectionMessage(err)
			case len(options) == 0:
				m.problem = tr("Sign in to Codex, Claude Code or Pi on this computer first.")
			case app.C.Current().ID != 0:
				d := app.C.CurrentAgentDevice()
				m.problem = tr("This account is unavailable on the paired computer")
				for _, o := range options {
					if d.ID == item.ID && o.Agent == app.C.CurrentAgent() && o.ProfileID == d.ProfileID {
						app.C.SelectPairedAgent(d, o)
						m.close()
						break
					}
				}
			default:
				m.options = options
			}
			app.Bump()
		})
	}()
}

func (app *App) pairedAgentLabel(d model.AgentDevice) {
	label := model.AgentName(app.C.CurrentAgent())
	if d.ProfileName != "" {
		label += " · " + d.ProfileName
	}
	ui.Row().Key("paired-agent").Style(s.Gap(6), s.Align(s.Center), s.MinWidth(0), s.MaxWidth(220), s.PaddingX(5)).Children(func() {
		widgets.AgentIcon(app.C.CurrentAgent(), 18)
		ui.Text(label).Style(s.FontSize(13), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
	})
}

func (app *App) agentDevicePicker(home bool) {
	// Sessions keep their original names. Track the current local alias
	// separately so a rename neither resets the composer nor edits history.
	ui.DynamicOn(func() workspaces.Workspace {
		app.revSignal().Get()
		d := app.C.CurrentAgentDevice()
		if d.ID == "" {
			return workspaces.Workspace{ID: workspaces.Local}
		}
		if app.WorkspaceHub != nil {
			if item, ok := app.WorkspaceHub.Store.Find(d.ID); ok {
				return item
			}
		}
		return workspaces.Workspace{ID: d.ID, Name: d.Name}
	}, func(device workspaces.Workspace) { app.renderAgentDevicePicker(home, device) })
}

func (app *App) renderAgentDevicePicker(home bool, computer workspaces.Workspace) {
	m := &app.agentDevice
	d := app.C.CurrentAgentDevice()
	deviceName := workspaceLabel(computer)
	open := app.boundBool(func() bool { return m.open }, func(v bool) {
		if !v {
			m.close()
		} else {
			m.open = true
		}
	})
	ui.OnCleanup(m.close)
	label := tr("Agent computer")
	button := widgets.Quiet().Key("agent-device").Label(label).Tooltip(label+" · "+deviceName).
		Style(s.Gap(6), s.MinWidth(0), s.MaxWidth(276), s.Height(30), s.PaddingX(8), s.Radius(8), widgets.HoverColors)
	button.Children(func() {
		text := deviceName
		if home {
			widgets.Icon(workspaceIcon(computer), 15, widgets.Muted)
			text = tr("Run agent on ") + deviceName
		} else {
			widgets.AgentIcon(app.C.CurrentAgent(), 18)
			text = model.AgentName(app.C.CurrentAgent()) + " · " + deviceName
		}
		ui.Text(text).Style(s.FontSize(13), s.TextColor(widgets.Muted), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
		widgets.Turn(widgets.Icon("chevron-down", 12, widgets.Faint), m.open, 180)
	})
	button.OnClick(func() {
		defer app.Bump()
		open.Set(!open.Peek())
	})
	placement := ui.Placement{Side: ui.SideBottom, Offset: 5, Align: s.Center}
	if !home {
		placement.Side = ui.SideTop
		placement.Align = s.Start
	}
	ui.PopoverBase(button, open, func(panel ui.Element) {
		widgets.PopupPanel(panel, 310)
		panel.Key("agent-device-menu").Style(s.Gap(4), s.Padding(7), widgets.PopoverMotion)
		ui.Dynamic(func() {
			app.track()
			title := label
			if m.device.ID != "" {
				title = m.device.Name
			}
			if !home {
				title = deviceName
			}
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4), s.Padding(3, 7)).Children(func() {
				if home && m.device.ID != "" {
					widgets.ToolButton("arrow-left", tr("Back")).Key("device-back").OnClick(func() {
						m.close()
						m.open = true
						app.Bump()
					})
				}
				ui.Text(title).Style(widgets.EyebrowLabel(11), s.TextColor(widgets.Muted), s.FontWeight(600), s.Grow(1), s.SingleLine(true), s.Ellipsis("…"))
			})
			if !home && d.ProfileName != "" {
				ui.Text(d.ProfileName).Style(s.FontSize(13), s.PaddingX(8), s.SingleLine(true), s.Ellipsis("…"))
			}
			if home && m.device.ID == "" {
				app.agentDeviceList(d, open)
				return
			}
			ui.Text(tr("The agent receives your messages, files it reads and command output. Writes and commands require approval on the project computer.")).
				Style(s.Padding(4, 8, 8, 8), s.TextColor(widgets.Muted), s.FontSize(widgets.TypeMeta), widgets.ProseBody(1.5))
			if m.cancel != nil {
				ui.Row().Style(s.Align(s.Center), s.Padding(8), s.Gap(8)).Children(func() {
					ui.Spinner().Style(s.FontSize(12))
					widgets.MutedText(tr("Loading agents…"))
				})
				return
			}
			if m.problem != "" {
				ui.Text(m.problem).Style(s.Padding(4, 8), s.TextColor(widgets.Danger), s.FontSize(12), s.LineHeight(1.5))
			}
			if !home || m.problem != "" {
				if app.C.RemoteHost() || app.WorkspaceHub == nil {
					return
				}
				id, action := d.ID, tr("Refresh models")
				if m.problem != "" {
					id, action = m.device.ID, tr("Retry")
				}
				item, _ := app.WorkspaceHub.Store.Find(id)
				widgets.Quiet().Key("agent-refresh").Style(s.Width(s.Fill)).Disabled(item.Link == "").Children(func() { ui.Text(action) }).OnClick(func() { app.loadAgentDevice(item) })
				return
			}
			ui.ScrollView().Key("agent-options").Style(s.Width(s.Fill), s.MaxHeight(222)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					for _, o := range m.options {
						title := model.AgentName(o.Agent)
						if o.ProfileName != "" {
							title += " · " + o.ProfileName
						}
						checked := d.ID == m.device.ID && d.ProfileID == o.ProfileID
						device := m.device
						agentDeviceItem(o.ProfileID, title, checked, func() { widgets.AgentIcon(o.Agent, 16) }, false, func() {
							m.close()
							open.Set(false)
							app.C.SelectPairedAgent(device, o)
							app.focusComposer = true
							app.Bump()
						})
					}
				})
			})
		})
	}, placement)
}

func (app *App) agentDeviceList(d model.AgentDevice, open *ui.Signal[bool]) {
	ui.ScrollView().Key("agent-computers").Style(s.Width(s.Fill), s.MaxHeight(235)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
			for _, item := range app.WorkspaceHub.Store.Items {
				local := item.ID == workspaces.Local
				selected := d.ID == item.ID || local && d.ID == ""
				agentDeviceItem(item.ID, workspaceLabel(item), selected, func() { widgets.Icon(workspaceIcon(item), 16, widgets.Muted) }, !local, func() {
					if !local {
						app.loadAgentDevice(item)
						return
					}
					app.agentDevice.close()
					open.Set(false)
					app.C.SelectPairedAgent(model.AgentDevice{}, svcproto.AgentOption{})
					app.Bump()
				})
			}
		})
	})
	ui.Box().Style(s.Height(1), s.Width(s.Fill), s.Background(widgets.Line))
	widgets.Quiet().Key("manage-agent-computers").Label(tr("Manage paired computers…")).Style(s.Width(s.Fill)).Children(func() {
		widgets.Icon("settings", 16, widgets.Muted)
		ui.Text(tr("Manage paired computers…")).Style(s.FontSize(widgets.TypeUI))
	}).OnClick(func() {
		open.Set(false)
		app.manageComputers(d.ID)
	})
}

func agentDeviceItem(key, title string, selected bool, icon func(), more bool, click func()) {
	b := widgets.Quiet().Key("device-"+key).Label(title).Style(s.Width(s.Fill), s.Height(34), s.Gap(8), widgets.HoverColors)
	if selected {
		b.Style(s.Background(widgets.SelectedBg))
	}
	b.Children(func() {
		icon()
		ui.Text(title).Style(s.FontSize(13), s.MinWidth(0), s.Grow(1), s.SingleLine(true), s.Ellipsis("…"))
		if selected {
			widgets.Icon("check", 14, widgets.Accent)
		}
		if more {
			widgets.Icon("chevron-right", 12, widgets.Faint)
		}
	})
	b.OnClick(click)
}
