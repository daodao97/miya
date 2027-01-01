package desktopui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/remote"
	"miya/internal/service/workspaces"
	"miya/internal/widgets"
)

func workspaceLabel(item workspaces.Workspace) string {
	if item.ID == workspaces.Local {
		return tr("This computer")
	}
	return item.Name
}

// Pairings have no hardware metadata. Recognize common laptop names for the
// glyph only. The stored ID is always the identity of the computer.
func workspaceIcon(item workspaces.Workspace) string {
	if item.ID == workspaces.Local {
		return "device-desktop"
	}
	for _, part := range strings.FieldsFunc(strings.ToLower(item.Name), func(r rune) bool {
		return r == '-' || r == '_' || r == '.' || r == ' '
	}) {
		switch part {
		case "mbp", "mba", "macbook", "macbookpro", "macbookair", "laptop", "notebook":
			return "device-laptop"
		}
	}
	return "server-single"
}

func (app *App) workspaceSelector() {
	m := app.EnsureDesktopWorkspaces()
	ui.DynamicOn(func() workspaces.Workspace {
		app.revSignal().Get()
		current, _ := m.Store.Find(m.shownID(app))
		return current
	}, func(current workspaces.Workspace) {
		name := workspaceLabel(current)
		button := widgets.Quiet().Key("workspace-switcher").Label(tr("Switch workspace")).Tooltip(tr("Switch workspace · ")+name).
			Style(s.Height(34), s.MaxWidth(192), s.MinWidth(0), s.PaddingX(8), s.Gap(6), s.Radius(6), widgets.HoverColors)
		button.Children(func() {
			widgets.Icon(workspaceIcon(current), 16, widgets.Muted)
			ui.Text(name).Style(s.MinWidth(0), s.FontSize(widgets.TypeMeta), s.FontWeight(500), s.TextColor(widgets.Muted), s.SingleLine(true), s.Ellipsis("…"))
			widgets.Icon("chevron-down", 12, widgets.Faint)
		})
		menu := button.MenuBase(ui.NewSignal(false))
		menu.Popup(func(panel ui.Element) {
			workspacePanel(panel.Key("workspace-menu"), 232)
			ui.Text(tr("Workspace")).Style(widgets.EyebrowLabel(widgets.TypeCaption), s.FontWeight(600), s.TextColor(widgets.Muted), s.Padding(4, 8, 5, 8))
			ui.ScrollView().Key("workspace-list").Style(s.Width(s.Fill), s.MaxHeight(252)).Children(func() {
				ui.Column().Style(s.Width(s.Fill)).Children(func() {
					for _, item := range m.Store.Items {
						if !item.AgentOnly() {
							app.workspaceRow(menu, item, current.ID == item.ID)
						}
					}
				})
			})
			menu.Separator().Style(s.Height(1), s.Width(s.Fill), s.Background(widgets.Line), s.Margin(4, 0))
			if current.ID != workspaces.Local {
				client := app.C.State().Remote
				workspaceAction(menu, "device-desktop", tr("Remote desktop")).Disabled(!client.Connected() || client.Wire() == nil).OnClick(func() {
					m.openPeerDesktop(app)
				})
			}
			if len(m.Store.Items) == 1 {
				workspaceAction(menu, "plus", tr("Add remote workspace…")).Disabled(m.loadErr != nil).OnClick(func() {
					m.openAddWorkspace(app)
				})
			}
			workspaceAction(menu, "settings", tr("Manage paired computers…")).Disabled(m.loadErr != nil).OnClick(func() {
				app.manageComputers(current.ID)
			})
		}, ui.Placement{Side: ui.SideTop, Align: s.Start, Offset: 4})
	})
}

func workspacePanel(panel ui.Element, width float32) {
	widgets.PopupPanel(panel, width)
	panel.Style(s.Margin(0), s.Padding(6), s.Gap(0), s.Radius(10), widgets.PopoverMotion)
}

func workspaceAction(menu *ui.MenuParts, icon, label string) ui.Element {
	return menu.Item().Label(label).Style(s.Width(s.Fill), s.Height(28), s.Align(s.Center), s.PaddingX(8), s.Gap(8), s.Radius(6),
		s.Focused(s.Background(widgets.Hover)), s.Pressed(s.Background(widgets.Pressed)), s.Disabled(s.Opacity(0.45))).Children(func() {
		widgets.Icon(icon, 16, widgets.Muted)
		ui.Text(label).Style(s.FontSize(widgets.TypeUI), s.TextColor(widgets.Ink), s.SingleLine(true))
	})
}

func (app *App) workspaceRow(menu *ui.MenuParts, item workspaces.Workspace, current bool) {
	m := app.WorkspaceHub
	name := workspaceLabel(item)
	choice := menu.Item().Key("workspace-choice-"+item.ID).Role(ui.RoleMenuItemRadio).Checked(current).Label(name).
		Style(s.Width(s.Fill), s.Height(28), s.Align(s.Center), s.PaddingX(8), s.Gap(10), s.Radius(6), s.Focused(s.Background(widgets.Hover)), s.Pressed(s.Background(widgets.Pressed)))
	choice.Children(func() {
		widgets.Icon(workspaceIcon(item), 17, widgets.Muted.Mix(widgets.Ink, 0.36))
		ui.Text(name).Style(s.FontSize(widgets.TypeUI), s.TextColor(widgets.Ink), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…")).TooltipTruncated()
		if current {
			widgets.Icon("check", 16, widgets.Accent).Key("workspace-current")
		}
	})
	choice.OnClick(func() {
		if latest, ok := m.Store.Find(item.ID); ok {
			m.ChooseWorkspace(app, latest)
			app.Bump()
		}
	})
}

func (m *DesktopWorkspaces) openAddWorkspace(app *App) {
	if m.loadErr != nil {
		return
	}
	previous := m.dialogHost()
	m.CancelConnection()
	m.from, m.Open, m.Err = app, true, ""
	if previous != app {
		previous.Bump()
	}
	app.Bump()
}
func (app *App) workspaceConnectionStatus() {
	m := app.WorkspaceHub
	type status struct {
		connecting bool
		message    string
	}
	ui.DynamicOn(func() status {
		app.revSignal().Get()
		if m.dialogHost() != app || m.Open {
			return status{}
		}
		if m.Busy {
			return status{true, tr("Connecting to ") + m.pending.Name + "…"}
		}
		return status{message: m.Err}
	}, func(state status) {
		if state.message == "" {
			return
		}
		ui.Row().Style(s.Width(s.Fill), s.Padding(6, 0, 0, 0), s.Align(s.Center), s.Gap(6), widgets.Reveal).Children(func() {
			if !state.connecting {
				ui.Text(state.message).Style(s.FontSize(widgets.TypeCaption), s.TextColor(widgets.Danger), s.MaxLines(3))
				return
			}
			ui.Spinner().Style(s.FontSize(12))
			ui.Text(state.message).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"), s.FontSize(widgets.TypeCaption), s.TextColor(widgets.Muted))
			widgets.ToolButton("x", tr("Cancel connection")).Key("cancel-workspace").OnClick(func() {
				m.CancelConnection()
				app.Bump()
			})
		})
	})
}

func (m *DesktopWorkspaces) dialog(app *App) {
	open := app.boundBool(func() bool { return m.Open && m.dialogHost() == app }, func(v bool) {
		if m.dialogHost() != app {
			return
		}
		m.Open = v
		if !v {
			if m.Busy {
				m.CancelConnection()
			}
			m.Err = ""
		}
	})
	ui.DialogBase(open, func(backdrop, box ui.Element) {
		widgets.DialogMotion(backdrop, box)
		backdrop.Style(s.Background(s.RGBA(0, 0, 0, 0.30)))
		box.Key("workspace-dialog").Style(s.Width(480), s.MaxWidth(s.Percent(90)), s.Padding(24), s.Gap(16), s.Background(widgets.Panel), s.BorderWidth(1), s.BorderColor(widgets.Border), s.Radius(14), s.TextColor(widgets.Ink))
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
			ui.Text(tr("Add remote workspace")).Style(s.Grow(1), s.FontSize(18), s.FontWeight(600))
			widgets.ToolButton("x", tr("Close workspace dialog")).Key("close-workspace").OnClick(func() { open.Set(false) })
		})
		name, link := ui.NewSignal(""), ui.NewSignal("")
		ui.Text(func() string {
			if remote.IsAgentOnlyLink(link.Get()) {
				return tr("This code pairs an agent computer without switching your workspace.")
			}
			return tr("Once connected, this server's projects and conversations appear in the sidebar.")
		}).Style(s.FontSize(12), s.TextColor(widgets.Muted), s.LineHeight(1.5))
		computerFields(tr("Workspace name"), name, link)
		ui.DynamicOn(func() string { app.revSignal().Get(); return m.Err }, func(message string) {
			if message != "" {
				ui.Text(message).Style(s.FontSize(12), s.TextColor(widgets.Danger), s.LineHeight(1.5))
			}
		})
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			ui.Button(tr("Cancel")).Key("workspace-cancel").OnClick(func() { open.Set(false) })
			ui.PrimaryButton(func() string {
				app.revSignal().Get()
				if m.Busy {
					return tr("Connecting…")
				}
				if remote.IsAgentOnlyLink(link.Get()) {
					return tr("Pair computer")
				}
				return tr("Add and connect")
			}).Key("workspace-connect").Disabled(func() bool {
				app.revSignal().Get()
				return m.Busy || strings.TrimSpace(link.Get()) == ""
			}).OnClick(func() {
				if !m.Open || m.dialogHost() != app {
					return
				}
				defer app.Bump()
				next := m.Store.Clone()
				item, err := next.Remember(link.Peek(), name.Peek())
				if err != nil {
					m.Err = tr("Invalid connection code")
					return
				}
				if item.AgentOnly() {
					if m.Err = m.addComputer(next, item); m.Err == "" {
						open.Set(false)
						app.manageComputers(item.ID)
					}
					return
				}
				m.ChooseWorkspace(app, item)
			})
		})
	})
}

func computerFields(label string, name, link *ui.Signal[string]) (alias, code *ui.TextInputElement) {
	ui.Field(label, func() {
		alias = ui.TextInput(name).Placeholder(tr("For example, prod-us"))
		alias.Key("workspace-name").Label(label).Style(s.Width(s.Fill)).AutoFocus()
	})
	ui.Field(tr("Connection code"), func() {
		code = ui.TextInput(link).Placeholder("miya://connect?…")
		code.Key("workspace-link").Label(tr("Connection code")).Style(s.Width(s.Fill), s.FontSize(widgets.TypeMeta))
	})
	return alias, code
}
