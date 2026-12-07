package desktopui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/service/workspaces"
	"miya/internal/widgets"
)

func (app *App) workspaceSelector() {
	c := ui.Current()
	m := app.EnsureDesktopWorkspaces()
	current, _ := m.Store.Find(m.shownID(app))
	name := current.Name
	if current.ID == workspaces.Local {
		name = tr("Local")
	}
	// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
	button := widgets.Quiet(c.Key("workspace-switcher")).Height(34).MaxWidth(136).MinWidth(0).PaddingX(8).Gap(6).Radius(6).Label(tr("Switch workspace")).Tooltip(tr("Switch workspace · ") + name)
	button.Children(func() {
		symbol := "device-desktop"
		if current.ID != workspaces.Local {
			symbol = "server"
		}
		widgets.Icon(symbol, 15, widgets.Muted)
		// The local workspace is identified by its icon alone; the menu and
		// tooltip still name it.
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if current.ID != workspaces.Local {
			ui.Text(name).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12), s.SingleLine(true), s.Ellipsis("…"))
		}
		widgets.Icon("chevron-down", 11, widgets.Faint)
	})
	button.PopoverMenuButton(func(menu *ui.Menu) {
		for _, item := range m.Store.Items {
			label := item.Name
			if item.ID == workspaces.Local {
				label = tr("Local")
			}
			menu.Item(label).Radio(item.ID == current.ID).OnClick(func() {
				m.ChooseWorkspace(app, item)
			})
		}
		menu.Separator()
		if current.ID != workspaces.Local {
			client := app.C.State().Remote
			menu.Item(tr("Remote desktop")).Disabled(!client.Connected() || client.Wire() == nil).OnClick(func() {
				m.openPeerDesktop(app)
			})
			menu.Separator()
		}
		// TODO(mygo 1.0): this handler changes m.from, m.Open, m.name, m.link, m.editID, m.Err, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		menu.Item(tr("Add remote workspace…")).Disabled(m.loadErr != nil).OnClick(func() {
			m.CancelConnection()
			m.from = app
			m.Open, m.name, m.link, m.editID, m.Err = true, "", "", "", ""
		})
		// Any saved remote workspace can be renamed without switching to it.
		if len(m.Store.Items) > 1 {
			menu.Submenu(tr("Rename workspace"), func(sub *ui.Menu) {
				for _, item := range m.Store.Items {
					// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
					if item.ID != workspaces.Local && sub.Item(item.Name).Chosen() {
						m.CancelConnection()
						m.from = app
						m.Open, m.name, m.editID, m.Err = true, item.Name, item.ID, ""
					}
				}
			})
		}
	})
}

func (app *App) workspaceConnectionStatus() {
	c := ui.Current()
	m := app.EnsureDesktopWorkspaces()
	if m.dialogHost() != app {
		return
	}
	if !(m.Busy && !m.Open) && !(m.Err != "" && !m.Open) {
		return
	}
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	ui.Column().Style(s.Width(s.Fill), s.Gap(6), s.Padding(6, 0, 0, 0)).Transition(widgets.Reveal).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if m.Busy && !m.Open {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Spinner().Style(s.FontSize(12))
				ui.Text(tr("Connecting to ")+m.pending.Name+"…").Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"), s.FontSize(11), s.TextColor(widgets.Muted))
				// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
				if widgets.ToolButton(c.Key("cancel-workspace"), "x", tr("Cancel connection")).Clicked() {
					m.CancelConnection()
				}
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if m.Err != "" && !m.Open {
			ui.Text(m.Err).Style(s.FontSize(11), s.TextColor(widgets.Danger), s.MaxLines(3))
		}
	})
}

func (m *DesktopWorkspaces) dialog() {
	c := ui.Current()
	wasOpen := m.Open
	// TODO(mygo 1.0): ui.DialogBase takes a signal in 1.0, not a pointer: keep m.Open in a *ui.Signal and pass it
	ui.DialogBase(&m.Open, func(backdrop, box ui.Element) {
		widgets.DialogMotion(backdrop, box)
		backdrop.Background(s.RGBA(0, 0, 0, 0.30))
		box.Width(480).MaxWidthPercent(90).Padding(24).Gap(16).Background(widgets.Panel).Border(1, widgets.Border).Radius(14).TextColor(widgets.Ink)
		title := tr("Add remote workspace")
		if m.editID != "" {
			title = tr("Rename workspace")
		}
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
			ui.Text(title).Style(s.Grow(1), s.FontSize(18), s.FontWeight(600))
			// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
			if widgets.ToolButton(c.Key("close-workspace"), "x", tr("Close workspace dialog")).Clicked() {
				m.CancelConnection()
				m.Open = false
			}
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if m.editID == "" {
			ui.Text(tr("Once connected, this server's projects and conversations appear in the sidebar.")).Style(s.FontSize(12), s.TextColor(widgets.Muted), s.LineHeight(1.5))
		}
		ui.Field(tr("Workspace name"), func() {
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.name in a *ui.Signal and pass it
			ui.TextInput(&m.name).Placeholder(tr("For example, prod-us")).Key("workspace-name").Label(tr("Workspace name")).Style(s.Width(s.Fill)).AutoFocus()
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if m.editID == "" {
			ui.Field(tr("Connection code"), func() {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.link in a *ui.Signal and pass it
				ui.TextInput(&m.link).Placeholder("miya://connect?…").Key("workspace-link").Label(tr("Connection code")).Style(s.Width(s.Fill), s.FontSize(12))
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if m.Err != "" {
			ui.Text(m.Err).Style(s.FontSize(12), s.TextColor(widgets.Danger), s.LineHeight(1.5))
		}
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
			// TODO(mygo 1.0): this handler changes m.Open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(tr("Cancel")).Key("workspace-cancel").OnClick(func() {
				m.CancelConnection()
				m.Open = false
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if m.editID != "" {
				ui.PrimaryButton(tr("Save")).Key("workspace-rename").Disabled(strings.TrimSpace(m.name) == "").OnClick(func() {
					m.renameWorkspace()
				})
			} else {
				label := tr("Add and connect")
				if m.Busy {
					label = tr("Connecting…")
				}
				// TODO(mygo 1.0): this handler changes m.Err, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.PrimaryButton(label).Key("workspace-connect").Disabled(m.Busy || strings.TrimSpace(m.link) == "").OnClick(func() {
					next := m.Store.Clone()
					item, err := next.Remember(m.link, m.name)
					if err != nil {
						m.Err = err.Error()
					} else {
						m.ChooseWorkspace(m.dialogHost(), item)
					}
				})
			}
		})
	}).Key("workspace-dialog")

	if wasOpen && !m.Open && m.Busy {
		m.CancelConnection()
	}
}

func (m *DesktopWorkspaces) renameWorkspace() {
	next := m.Store.Clone()
	for i := range next.Items {
		if next.Items[i].ID == m.editID {
			next.Items[i].Name = strings.TrimSpace(m.name)
		}
	}
	if err := next.Save(); err != nil {
		m.Err = err.Error()
		return
	}
	m.Store, m.Open, m.Err = next, false, ""
}
