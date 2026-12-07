package desktopui

import (
	"github.com/egoist/mygo/ui"

	"miya/internal/widgets"
)

func (app *App) chatView(c *ui.Context) {
	cur := app.C.Current()
	if cur.ID == 0 {
		app.home(c)
	} else {
		app.MessageList(c, cur)
	}
	app.composerArea(c)
}

func (app *App) home(c *ui.Context) {
	if b, ok := app.C.BotForPath(app.C.State().Cwd); ok {
		var purpose string
		for _, v := range app.C.BotViews() {
			if v.ID == b.ID {
				purpose = v.Purpose
				break
			}
		}
		ui.Column(c).Grow(1).MinHeight(100).AlignItems(ui.Center).Justify(ui.Center).Gap(10).Padding(0, 24, 36, 24).Children(func() {
			widgets.Icon(c, "user-circle", 46, widgets.Muted)
			ui.Text(c, b.Name).FontSize(26).FontWeight(600)
			if purpose != "" {
				ui.Text(c, purpose).FontSize(13).TextColor(widgets.Muted).MaxWidth(480)
			}
			if b.Paused {
				ui.Text(c, tr("Paused")).FontSize(12).TextColor(autoWarn)
			}
			if widgets.Quiet(c.Key("open-bot-detail")).Height(32).PaddingX(12).Gap(6).Children(func() {
				widgets.Icon(c, "file-text", 14, widgets.Muted)
				ui.Text(c, tr("SOUL.md & MEMORY.md")).FontSize(12).TextColor(widgets.Muted)
			}).Clicked() {
				app.ShowBotDetail(b.ID)
			}
		})
		return
	}
	ui.Column(c).Grow(1).MinHeight(100).AlignItems(ui.Center).Justify(ui.Center).Gap(10).Padding(0, 0, 36, 0).Children(func() {
		widgets.AgentIcon(c, app.C.CurrentAgent(), 46)
		ui.Text(c, tr("Let’s build")).FontSize(28).FontWeight(600)
		app.homeProjectPicker(c)
	})
}

func (app *App) homeProjectPicker(c *ui.Context) {
	projects := app.C.State().Projects()
	pick := widgets.Quiet(c.Key("pick-project")).Height(38).PaddingX(12).Radius(10).Transition(widgets.HoverColors)
	pick.Children(func() {
		ui.Text(c, app.project()).FontSize(22).FontWeight(500).TextColor(widgets.Muted).SingleLine().Ellipsis("…")
		widgets.Turn(widgets.Icon(c.Key("chevron"), "chevron-down", 16, widgets.Faint), app.projectMenuOpen, 180)
	})
	if pick.Clicked() {
		if len(projects) == 0 {
			app.OpenProjectDialog()
		} else {
			app.projectMenuOpen = !app.projectMenuOpen
		}
	}
	ui.PopoverBase(c, pick, &app.projectMenuOpen, func(panel ui.Element) {
		panel.AttachTo(pick, ui.AnchorBottom, ui.AnchorTop).Margin(6, 0, 0, 0).
			Width(260).Padding(6).Gap(2).Background(widgets.Canvas).Border(1, widgets.Border).Radius(12).
			Shadow(0, 10, 28, 0, widgets.Shadow).AttachedOrigin().Transition(widgets.PopoverMotion)
		ui.Text(c, tr("Projects")).FontSize(11).FontWeight(600).TextColor(widgets.Faint).Padding(5, 9, 4, 9)
		ui.Scroll(c.Key("home-project-list")).FillWidth().MaxHeight(240).Children(func() {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				for _, p := range projects {
					p := p
					selected := p.Path == app.Workspace
					item := widgets.Quiet(c.Key("pick:" + p.Path)).FillWidth().Height(34).Gap(8).Transition(widgets.HoverColors)
					if selected {
						item.Background(widgets.SelectedBg)
					}
					item.Children(func() {
						app.sidebarProjectIcon(c.Key("icon"), p)
						ui.Text(c, p.Name).FontSize(13).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
						if selected {
							widgets.Icon(c, "check", 14, widgets.Accent)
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
		ui.Box(c).FillWidth().Height(1).Margin(4, 4).Background(widgets.Line)
		add := widgets.Quiet(c.Key("add-project-item")).FillWidth().Height(32).Gap(8).Transition(widgets.HoverColors)
		add.Children(func() {
			widgets.Icon(c, "folder-plus", 15, widgets.Muted)
			ui.Text(c, tr("Add project…")).FontSize(12).TextColor(widgets.Muted)
		})
		if add.Clicked() {
			app.projectMenuOpen = false
			app.OpenProjectDialog()
		}
	})
}
