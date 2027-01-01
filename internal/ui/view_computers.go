package desktopui

import (
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	"miya/internal/service/workspaces"
	"miya/internal/widgets"
)

// The in-window version shares its contents with the macOS sheet. Only
// hosts without a native sheet need a backdrop and dialog transition.
func (m *DesktopWorkspaces) computersDialog(app *App) {
	open := app.boundBool(func() bool {
		p := m.computers
		return p != nil && p.app == app && p.closeSheet == nil
	}, func(on bool) {
		if p := m.computers; !on && p != nil && p.app == app && p.closeSheet == nil {
			p.close()
		}
	})
	ui.DialogBase(open, func(backdrop, box ui.Element) {
		p := m.computers
		if p == nil || p.app != app {
			return
		}
		widgets.DialogMotion(backdrop, box)
		backdrop.Style(s.Background(widgets.Shadow))
		box.Key("paired-computers").Label(tr("Paired computers")).Style(
			s.Width(computersWidth), s.Height(computersHeight), s.MaxWidth(s.Percent(94)), s.MaxHeight(s.Percent(92)),
			s.Background(computerSurface()), s.BorderWidth(1), s.BorderColor(widgets.Border),
			s.Radius(14), s.Overflow(s.Clip), s.Shadow(s.BoxShadow{Y: 10, Blur: 28, Color: widgets.Shadow}))
		p.content()
	})
}

func computerSurface() s.Color { return widgets.Panel.Mix(widgets.Ink, 0.035) }

func (p *computerManager) content() {
	ui.Watch(p.selected.Get, func(id, _ string) { p.check(id) })
	ui.OnCleanup(func() {
		if p.cancel != nil {
			p.cancel()
		}
	})
	// Only the selected computer is probed. Keep the list and its scroll
	// position mounted when the probe finishes or the selection changes.
	ui.DynamicOn(func() string {
		if p.selected.Get() == "" {
			return "empty"
		}
		return p.page.Get()
	}, func(page string) {
		ui.Column().Key("computers:"+page).Style(s.Width(s.Fill), s.Height(s.Fill),
			s.Padding(20), s.Gap(14), s.TextColor(widgets.Ink), s.FontSize(widgets.TypeUI), widgets.CrossFade).
			OverlayShortcut(0, ui.KeyEscape, p.back).Children(func() {
			item, _ := p.app.WorkspaceHub.Store.Find(p.selected.Peek())
			switch page {
			case "add", "empty":
				p.addForm(page == "empty")
			case "remove":
				p.removeForm(item)
			case "rename":
				p.renameForm(item)
			default:
				p.overview()
			}
		})
	})
}

func computerTitle(name string) {
	ui.Text(name).Style(s.FontSize(widgets.TypeTitle), s.FontWeight(600), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…")).TooltipTruncated()
}

func (p *computerManager) overview() {
	computerTitle(tr("Paired computers"))
	ui.Row().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Gap(20)).Children(func() {
		p.computerList()
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Padding(3, 0), s.Gap(8)).Children(func() {
			ui.Dynamic(func() {
				p.revision.Get()
				item, ok := p.app.WorkspaceHub.Store.Find(p.selected.Get())
				if !ok {
					return
				}
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(5)).Children(func() {
					computerTitle(item.Name)
					widgets.ToolButton("pencil", tr("Rename computer")).Key("computer-rename").
						Style(s.Width(26), s.Height(26), s.NoShrink(true)).OnClick(func() { p.show("rename") })
				})
				ui.Dynamic(func() { computerStatus(item, p.result.Get()) })
			})
		})
	})
	ui.Shortcut(0, ui.KeyEnter, p.close)
	computerActions(func() {
		computerButton(tr("Check connection"), false).Key("computer-check").
			Disabled(func() bool { return p.result.Get() == nil }).OnClick(func() { p.check(p.selected.Peek()) })
		computerButton(tr("Done"), true).Label(tr("Close paired computers")).Key("close-computers").OnClick(p.close)
	})
}

func (p *computerManager) computerList() {
	c := ui.Current()
	hairline := func() float32 { return 1 / (c.Scale().Get() * c.Zoom()) }
	ui.Column().Style(s.Width(169), s.Height(s.Fill), s.NoShrink(true), s.Radius(9), s.Overflow(s.Clip),
		s.Background(widgets.Canvas), s.BorderColor(widgets.Border), s.BorderWidth(hairline)).Children(func() {
		ui.ScrollView().Key("paired-computer-list").Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Dynamic(func() {
				p.revision.Get()
				ui.RadioGroup(func() {
					for _, item := range p.app.WorkspaceHub.Store.Items {
						if item.ID == workspaces.Local {
							continue
						}
						row := ui.RadioBase(p.selected, item.ID).Key("computer-"+item.ID).Label(item.Name).
							Style(s.Width(s.Fill), s.Height(29), s.Radius(6), s.Align(s.Center), s.PaddingX(8), s.Gap(7),
								s.Hover(s.Background(widgets.Hover)), s.Pressed(s.Background(widgets.Pressed)),
								s.Checked(s.Background(widgets.ActionFill), s.TextColor(widgets.OnAction)))
						if item.ID == p.selected.Peek() {
							row.AutoFocus()
							row.ScrollIntoView(ui.ScrollIntoViewOptions{})
						}
						row.Children(func() {
							ui.Icon(widgets.IconSVG(workspaceIcon(item))).Style(s.FontSize(17), s.NoShrink(true))
							ui.Text(item.Name).Style(s.MinWidth(0), s.Grow(1), s.SingleLine(true), s.Ellipsis("…")).TooltipTruncated()
						})
					}
				}).Label(tr("Paired computers")).Style(s.Width(s.Fill), s.Padding(4), s.Gap(1))
			})
		})
		ui.Box().Style(s.Width(s.Fill), s.Height(hairline), s.Background(widgets.Border))
		ui.Row().Style(s.Width(s.Fill), s.Height(29), s.NoShrink(true), s.Align(s.Center), s.PaddingX(3),
			s.Background(widgets.Subtle)).Children(func() {
			widgets.Quiet().Key("computer-add").Label(tr("Add computer")).Style(s.Height(25), s.PaddingX(6), s.Gap(4)).Children(func() {
				widgets.Icon("plus", 16, widgets.Ink)
				ui.Text(tr("Add computer")).Style(s.FontSize(widgets.TypeMeta))
			}).OnClick(func() { p.show("add") })
			ui.Spacer()
			widgets.Quiet().Key("computer-remove").Label(tr("Remove pairing…")).Tooltip(tr("Remove pairing…")).
				Style(s.Height(25), s.Width(27), s.Padding(0), s.Justify(s.Center)).Children(func() {
				ui.Text("−").Style(s.FontSize(18))
			}).OnClick(func() { p.show("remove") })
		})
	})
}

func computerStatus(item workspaces.Workspace, result *workspaces.ComputerCheck) {
	workspace, agents, service := "—", "—", tr("Checking…")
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
	row := func(label, value string, indicator func()) {
		ui.Row().Style(s.Width(s.Fill), s.Height(27), s.Align(s.Center), s.Gap(10)).Children(func() {
			ui.Text(label).Style(s.TextColor(widgets.Muted), s.NoShrink(true))
			ui.Spacer()
			if indicator != nil {
				indicator()
			}
			ui.Text(value).Style(s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…")).TooltipTruncated()
		})
	}
	row(tr("Workspace"), workspace, nil)
	row(tr("Available agents"), agents, nil)
	row(tr("Background service"), service, func() {
		if result == nil {
			ui.Spinner().Style(s.FontSize(widgets.TypeMeta))
			return
		}
		color := widgets.Muted
		if ready {
			color = widgets.Success
		}
		ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(color), s.NoShrink(true))
	})
}

func computerActions(fn func()) {
	ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Justify(s.End), s.Gap(10)).Children(fn)
}

func computerButton(title string, primary bool) ui.Element {
	size := s.Of(s.MinWidth(76), s.Height(27), s.Radius(14), s.FontSize(widgets.TypeUI), s.Padding(0, 14))
	if primary {
		return ui.PrimaryButton(title).Style(size)
	}
	// Keep the secondary action visible on both sheet materials.
	fill := widgets.Canvas.Mix(widgets.OnAction, 0.16)
	return ui.Button(title).Style(size, s.Background(fill), s.Hover(s.Background(fill.Mix(widgets.Ink, 0.06))),
		s.BorderColor(widgets.Ink.Alpha(0.10)), s.BorderWidth(0.5), s.Pressed(s.Background(widgets.Pressed)),
		s.Shadow(s.BoxShadow{Y: 0.5, Blur: 1, Color: widgets.Shadow.Alpha(0.65)}))
}

func (p *computerManager) formFooter(action func()) {
	ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.Show(func() bool { return p.problem.Get() != "" }, func() {
			ui.Text(p.problem).Role(ui.RoleAlert).Style(s.TextColor(widgets.Danger), s.FontSize(widgets.TypeMeta), s.LineHeight(1.4))
		})
	})
	computerActions(func() {
		cancel := computerButton(tr("Cancel"), false).Key("computer-cancel").OnClick(p.back)
		if p.page.Peek() == "remove" {
			cancel.AutoFocus()
		}
		action()
	})
}

func (p *computerManager) addForm(empty bool) {
	if empty {
		computerTitle(tr("No paired computers"))
	} else {
		computerTitle(tr("Add computer"))
	}
	ui.Text(tr("Paste a code to pair without switching workspaces.")).Style(s.TextColor(widgets.Muted))
	save := func() {
		if strings.TrimSpace(p.link.Peek()) != "" {
			p.add(p.link.Peek(), p.name.Peek())
		}
	}
	ui.Form(func() {
		alias, code := computerFields(tr("Computer name"), p.name, p.link)
		alias.Placeholder(tr("Optional")).OnSubmit(func() { code.Focus() }).Style(s.Background(widgets.Canvas))
		code.OnSubmit(save).Style(s.Background(widgets.Canvas))
	})
	p.formFooter(func() {
		computerButton(tr("Pair computer"), true).Key("computer-save").
			Disabled(func() bool { return strings.TrimSpace(p.link.Get()) == "" }).OnClick(save)
	})
}

func (p *computerManager) renameForm(item workspaces.Workspace) {
	save := func() { p.rename(item.ID, p.name.Peek()) }
	computerTitle(tr("Rename computer"))
	ui.Form(func() {
		ui.Field(tr("Computer name"), func() {
			input := ui.TextInput(p.name)
			input.Key("computer-name").Label(tr("Computer name")).Style(s.Width(s.Fill), s.Background(widgets.Canvas)).AutoFocus()
			input.OnSubmit(save)
			if p.name.Peek() == item.Name {
				input.SetTextSelection(0, utf8.RuneCountInString(item.Name))
			}
		}).Description(tr("This name appears only on this computer."))
	})
	p.formFooter(func() {
		computerButton(tr("Save"), true).Key("computer-save").
			Disabled(func() bool { return strings.TrimSpace(p.name.Get()) == "" }).OnClick(save)
	})
}

func (p *computerManager) removeForm(item workspaces.Workspace) {
	computerTitle(tr("Remove this pairing?"))
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(7)).Children(func() {
		widgets.Icon(workspaceIcon(item), 18, widgets.Muted)
		computerTitle(item.Name)
	})
	ui.Text(tr("This computer will forget the connection code. Remote files and chats will stay intact. Other devices will stay paired.")).Style(s.LineHeight(1.45), s.TextColor(widgets.Muted))
	p.formFooter(func() {
		computerButton(tr("Remove pairing"), false).Key("computer-confirm-remove").Style(s.TextColor(widgets.Danger)).OnClick(func() { p.remove(item.ID) })
	})
}
