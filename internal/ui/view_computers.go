package desktopui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	"miya/internal/service/workspaces"
	"miya/internal/widgets"
)

func (m *DesktopWorkspaces) computersDialog(app *App) {
	open := app.boundBool(func() bool { return m.computers != nil && m.computers.app == app }, func(on bool) {
		if p := m.computers; !on && p != nil && p.app == app {
			p.close()
		}
	})
	ui.DialogBase(open, func(backdrop, box ui.Element) {
		p := m.computers
		if p == nil || p.app != app {
			return
		}
		widgets.DialogMotion(backdrop, box)
		backdrop.Style(s.Background(widgets.Side.Alpha(0.76)))
		box.Key("paired-computers").Label(tr("Paired computers")).Style(
			s.Width(540), s.Height(306), s.MaxWidth(s.Percent(94)), s.MaxHeight(s.Percent(92)),
			s.Gap(0), s.Padding(0), s.Background(widgets.Canvas), s.BorderWidth(1), s.BorderColor(widgets.Border),
			s.Radius(13), s.Overflow(s.Clip), s.TextColor(widgets.Ink), s.Shadow(s.BoxShadow{Y: 10, Blur: 28, Color: widgets.Shadow}))
		ui.Watch(p.selected.Get, func(id, prev string) {
			p.show("")
			p.check(id)
		})
		ui.OnCleanup(func() {
			if p.cancel != nil {
				p.cancel()
			}
		})
		ui.Row().Style(s.Width(s.Fill), s.Height(47), s.NoShrink(true), s.Padding(0, 9, 0, 18), s.Align(s.Center), s.Gap(14)).Children(func() {
			ui.Text(tr("Paired computers")).Style(s.Grow(1), s.FontSize(17), s.FontWeight(600))
			widgets.Quiet().Key("computer-add").Label(tr("Add computer")).Disabled(func() bool { return p.page.Get() == "add" || p.selected.Get() == "" }).Style(s.PaddingX(4)).Children(func() {
				widgets.Icon("plus", 19, widgets.Muted)
				ui.Text(tr("Add computer")).Style(s.FontSize(15))
			}).OnClick(func() { p.show("add") })
			widgets.ToolButton("x", tr("Close paired computers")).Key("close-computers").OnClick(func() { open.Set(false) })
		})
		computerRule()
		ui.Row().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Gap(0)).Children(func() {
			ui.ScrollView().Key("paired-computer-list").Style(s.Width(183), s.Height(s.Fill), s.Background(widgets.Side), s.NoShrink(true)).Children(func() {
				ui.Dynamic(func() {
					p.revision.Get()
					ui.RadioGroup(func() {
						for _, item := range m.Store.Items {
							if item.ID == workspaces.Local {
								continue
							}
							ui.RadioBase(p.selected, item.ID).Key("computer-"+item.ID).Label(item.Name).
								Style(s.Width(s.Fill), s.Height(34), s.Radius(7), s.Align(s.Center), s.PaddingX(12), s.Gap(12), s.Cursor(s.CursorPointer),
									s.Hover(s.Background(widgets.Hover)), s.Checked(s.Background(widgets.Side.Mix(widgets.Accent, 0.14))), s.Pressed(s.Background(widgets.Pressed))).
								Children(func() {
									widgets.Icon(workspaceIcon(item), 22, widgets.Ink.Mix(widgets.Muted, 0.45))
									ui.Text(item.Name).Style(s.FontSize(15), s.MinWidth(0), s.Grow(1), s.SingleLine(true), s.Ellipsis("…")).TooltipTruncated()
								})
						}
					}).Label(tr("Paired computers")).Style(s.Width(s.Fill), s.Padding(11, 6), s.Gap(0))
					if firstComputer(m.Store) == "" {
						ui.Text(tr("No paired computers")).Style(s.PaddingX(14), s.FontSize(13), s.TextColor(widgets.Muted))
					}
				})
			})
			ui.Box().Style(s.Width(1), s.Height(s.Fill), s.Background(widgets.Line))
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Padding(13, 16, 13, 16), s.Gap(10)).Children(func() {
				ui.Dynamic(func() {
					p.revision.Get()
					item, ok := m.Store.Find(p.selected.Get())
					switch page := p.page.Get(); {
					case !ok || page == "add":
						p.addForm(!ok)
					case page == "remove":
						p.removeForm(item)
					case page == "rename":
						p.renameForm(item)
					default:
						p.details(item)
					}
				})
			})
		})
	})
}

func computerRule() {
	ui.Box().Style(s.Width(s.Fill), s.Height(1), s.NoShrink(true), s.Background(widgets.Line))
}

func computerTitle(name string) {
	ui.Text(name).Style(s.FontSize(20), s.FontWeight(600), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…")).TooltipTruncated()
}

func (p *computerManager) details(item workspaces.Workspace) {
	ui.Row().Style(s.Width(s.Fill), s.Height(30), s.Align(s.Center), s.Gap(8)).Children(func() {
		computerTitle(item.Name)
		widgets.ToolButton("pencil", tr("Rename computer")).Key("computer-rename").Style(s.NoShrink(true)).OnClick(func() { p.show("rename") })
	})
	ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Gap(0), s.Padding(1, 3)).Children(func() {
		ui.Dynamic(func() { computerStatus(item, p.result.Get()) })
	})
	computerRule()
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
		widgets.Quiet().Key("computer-remove").Label(tr("Remove pairing…")).Style(s.PaddingX(3), s.Height(28)).Children(func() {
			ui.Text(tr("Remove pairing…")).Style(s.FontSize(14), s.TextColor(widgets.Danger))
		}).OnClick(func() { p.show("remove") })
		widgets.Quiet().Label(tr("Check connection")).Disabled(func() bool { return p.result.Get() == nil }).Key("computer-check").
			Style(s.Height(28), s.PaddingX(13), s.BorderWidth(1), s.BorderColor(widgets.Border), s.Disabled(s.Opacity(0.6))).
			Children(func() { ui.Text(tr("Check connection")).Style(s.FontSize(14)) }).OnClick(func() { p.check(item.ID) })
	})
}

func computerStatus(item workspaces.Workspace, result *workspaces.ComputerCheck) {
	workspace, agents, service := tr("Checking…"), tr("Checking…"), tr("Checking…")
	ready := false
	if result != nil {
		workspace, agents, service = tr("Unavailable"), tr("Unavailable"), tr("Cannot connect")
		ready = (result.WorkspaceOK || result.CatalogOK) && !result.NeedsUpdate
		if ready {
			service = tr("Service ready")
		}
		if result.WorkspaceOK {
			workspace = tr("Connectable")
		}
		if result.NeedsUpdate {
			service = tr("Update required")
		}
		if result.CatalogOK {
			names := make([]string, 0, len(result.Agents))
			for _, agent := range result.Agents {
				if model.RegisteredBackend(agent) {
					names = append(names, model.AgentName(agent))
				}
			}
			agents = tr("No available agents")
			if len(names) > 0 {
				agents = strings.Join(names, tr(", "))
			}
		}
	}
	if item.AgentOnly() || (result != nil && result.AgentOnly) {
		workspace = tr("Agents only")
	}
	// Let the widest translated label size the whole column.
	ui.Row().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
		ui.Column().Style(s.MinWidth(100), s.NoShrink(true), s.Gap(0)).Children(func() {
			for _, label := range []string{tr("Workspace"), tr("Available agents"), tr("Background service")} {
				ui.Row().Style(s.Height(34), s.Align(s.Center)).Children(func() {
					ui.Text(label).Style(s.TextColor(widgets.Muted), s.FontSize(14), s.SingleLine(true))
				})
			}
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(0)).Children(func() {
			for _, value := range []string{workspace, agents} {
				ui.Row().Style(s.Width(s.Fill), s.Height(34), s.Align(s.Center)).Children(func() {
					ui.Text(value).Style(s.FontSize(14), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…")).TooltipTruncated()
				})
			}
			ui.Row().Style(s.Height(34), s.Align(s.Center)).Children(func() { connectionStatus(ready, service) })
		})
	})
}

func (p *computerManager) formFooter(empty bool, action func()) {
	ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.Dynamic(func() {
			if problem := p.problem.Get(); problem != "" {
				ui.Text(problem).Style(s.TextColor(widgets.Danger), s.FontSize(12), s.LineHeight(1.4))
			}
		})
	})
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.End), s.Gap(8)).Children(func() {
		ui.Button(tr("Cancel")).Key("computer-cancel").OnClick(func() {
			if empty {
				p.close()
			} else {
				p.show("")
			}
		})
		action()
	})
}

func (p *computerManager) addForm(empty bool) {
	ui.Text(tr("Paste a code to pair without switching workspaces.")).Style(s.TextColor(widgets.Muted), s.FontSize(13), s.LineHeight(1.4))
	name, link := ui.NewSignal(""), ui.NewSignal("")
	computerFields(tr("Computer name"), name, link)
	p.formFooter(empty, func() {
		ui.PrimaryButton(tr("Pair computer")).Key("computer-save").Disabled(func() bool { return strings.TrimSpace(link.Get()) == "" }).OnClick(func() {
			p.add(link.Peek(), name.Peek())
		})
	})
}

func (p *computerManager) renameForm(item workspaces.Workspace) {
	name := ui.NewSignal(item.Name)
	save := func() { p.rename(item.ID, name.Peek()) }
	ui.Text(tr("Rename computer")).Style(s.FontSize(17), s.FontWeight(600))
	ui.Field(tr("Computer name"), func() {
		input := ui.TextInput(name)
		input.Key("computer-name").Label(tr("Computer name")).Style(s.Width(s.Fill)).AutoFocus()
		input.OnSubmit(save)
	})
	ui.Text(tr("This name appears only on this computer.")).Style(s.TextColor(widgets.Muted), s.FontSize(12))
	p.formFooter(false, func() {
		ui.PrimaryButton(tr("Save")).Key("computer-save").Disabled(func() bool { return strings.TrimSpace(name.Get()) == "" }).OnClick(save)
	})
}

func (p *computerManager) removeForm(item workspaces.Workspace) {
	computerTitle(item.Name)
	ui.Text(tr("Remove this pairing?")).Style(s.FontSize(15), s.FontWeight(600))
	ui.Text(tr("This computer will forget the connection code. Remote files and chats will stay intact. Other devices will stay paired.")).Style(s.FontSize(13), s.LineHeight(1.5), s.TextColor(widgets.Muted))
	p.formFooter(false, func() {
		ui.Button(tr("Remove pairing")).Key("computer-confirm-remove").Style(s.TextColor(widgets.Danger)).OnClick(func() { p.remove(item.ID) })
	})
}
