package desktopui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/widgets"
)

func (app *App) chatView() {
	cur := app.C.Current()
	if cur.ID == 0 {
		app.home()
	} else {
		app.MessageList(cur)
	}
	app.composerArea()
}

func (app *App) home() {
	c := ui.Current()
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if b, ok := app.C.BotForPath(app.C.State().Cwd); ok {
		var purpose string
		for _, v := range app.C.BotViews() {
			if v.ID == b.ID {
				purpose = v.Purpose
				break
			}
		}
		ui.Column().Style(s.Grow(1), s.MinHeight(100), s.Align(s.Center), s.Justify(s.Center), s.Gap(10), s.Padding(0, 24, 36, 24)).Children(func() {
			widgets.Icon("user-circle", 46, widgets.Muted)
			ui.Text(b.Name).Style(s.FontSize(26), s.FontWeight(600))
			if purpose != "" {
				ui.Text(purpose).Style(s.FontSize(13), s.TextColor(widgets.Muted), s.MaxWidth(480))
			}
			if b.Paused {
				ui.Text(tr("Paused")).Style(s.FontSize(12), s.TextColor(autoWarn))
			}
			// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
			if widgets.Quiet(c.Key("open-bot-detail")).Height(32).PaddingX(12).Gap(6).Children(func() {
				widgets.Icon("file-text", 14, widgets.Muted)
				ui.Text(tr("SOUL.md & MEMORY.md")).Style(s.FontSize(12), s.TextColor(widgets.Muted))
			}).Clicked() {
				app.ShowBotDetail(b.ID)
			}
		})
		return
	}
	ui.Column().Style(s.Grow(1), s.MinHeight(100), s.Align(s.Center), s.Justify(s.Center), s.Gap(10), s.Padding(0, 0, 36, 0)).Children(func() {
		widgets.AgentIcon(app.C.CurrentAgent(), 46)
		ui.Text(tr("Let’s build")).Style(s.FontSize(28), s.FontWeight(600))
		app.homeProjectPicker()
	})
}

func (app *App) homeProjectPicker() {
	c := ui.Current()
	projects := app.C.State().Projects()
	// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
	pick := widgets.Quiet(c.Key("pick-project")).Height(38).PaddingX(12).Radius(10).Transition(widgets.HoverColors)
	pick.Children(func() {
		ui.Text(app.project()).Style(s.FontSize(22), s.FontWeight(500), s.TextColor(widgets.Muted), s.SingleLine(true), s.Ellipsis("…"))
		widgets.Turn(widgets.Icon(c.Key("chevron"), "chevron-down", 16, widgets.Faint), app.projectMenuOpen, 180)
	})
	if pick.Clicked() {
		if len(projects) == 0 {
			app.OpenProjectDialog()
		} else {
			app.projectMenuOpen = !app.projectMenuOpen
		}
	}
	// TODO(mygo 1.0): ui.PopoverBase takes a signal in 1.0, not a pointer: keep app.projectMenuOpen in a *ui.Signal and pass it
	ui.PopoverBase(pick, &app.projectMenuOpen, func(panel ui.Element) {
		panel.AttachTo(pick, s.AnchorBottom, s.AnchorTop).Margin(6, 0, 0, 0).
			Width(260).Padding(6).Gap(2).Background(widgets.Canvas).Border(1, widgets.Border).Radius(12).
			Shadow(0, 10, 28, 0, widgets.Shadow).AttachedOrigin().Transition(widgets.PopoverMotion)
		ui.Text(tr("Projects")).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(widgets.Faint), s.Padding(5, 9, 4, 9))
		ui.ScrollView().Key("home-project-list").Style(s.Width(s.Fill), s.MaxHeight(240)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for _, p := range projects {
					p := p
					selected := p.Path == app.Workspace
					item := widgets.Quiet(c.Key("pick:" + p.Path)).FillWidth().Height(34).Gap(8).Transition(widgets.HoverColors)
					if selected {
						item.Background(widgets.SelectedBg)
					}
					item.Children(func() {
						// TODO(mygo 1.0): sidebarProjectIcon no longer takes a context: give the key to the element it makes with .Key
						app.sidebarProjectIcon(p)
						ui.Text(p.Name).Style(s.FontSize(13), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
						if selected {
							widgets.Icon("check", 14, widgets.Accent)
						}
					})
					if item.Clicked() {
						app.projectMenuOpen = false
						if !selected {
							app.selectProject(p)
						}
					}
				}
			})
		})
		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Margin(4, 4), s.Background(widgets.Line))
		add := widgets.Quiet(c.Key("add-project-item")).FillWidth().Height(32).Gap(8).Transition(widgets.HoverColors)
		add.Children(func() {
			widgets.Icon("folder-plus", 15, widgets.Muted)
			ui.Text(tr("Add project…")).Style(s.FontSize(12), s.TextColor(widgets.Muted))
		})
		if add.Clicked() {
			app.projectMenuOpen = false
			app.OpenProjectDialog()
		}
	})
}
