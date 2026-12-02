package mobile

import (
	"fmt"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	phonecache "miya/internal/phone/cache"
	"miya/internal/remote"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

func (m *App) openDesktopManager() {
	m.OpenDrawerPage("/desktops")
}

func (m *App) addDesktop() {
	m.Paste, m.err = "", ""
	m.Router().Push("/desktop/add")
}

func (m *App) drawerDesktopSwitcher(c *ui.Context) {
	p := m.Pal
	ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
		update := m.appUpdate
		if update.version != "" {
			ui.Row(c.Key("miya-title")).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "Miya").FontSize(m.Font(22)).FontWeight(600).SingleLine()
				label := fmt.Sprintf(tr("Available version: %s"), update.version)
				if m.circle(c, "miya-update", label, func() {
					widgets.Icon(c, "arrow-up", 17, p.link)
				}).Clicked() {
					go mygo.Shell.OpenExternal(update.url)
				}
			})
		}
		b := m.phoneButton(c.Key("desktop-switcher")).Column().MinWidth(0).Padding(0).Gap(4).AlignItems(ui.Start).Label(tr("Switch desktop"))
		b.Children(func() {
			if update.version == "" {
				ui.Text(c, "Miya").FontSize(m.Font(22)).FontWeight(600).SingleLine()
			}
			ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
				label := textutil.FirstNonEmpty(m.ConnectionLine(), m.DesktopName(), tr("Connected"))
				ui.Text(c, label).FontSize(m.Font(12)).TextColor(p.muted).MinWidth(0).Shrink(1).SingleLine().Ellipsis("…").ContentTransition(ui.ContentTransition{})
				widgets.Icon(c, "chevron-down", 11, p.muted)
			})
		})
		if b.Clicked() {
			m.openDesktopManager()
		}
	})
}

func (m *App) desktopsView(c *ui.Context) {
	p := m.Pal
	ui.Row(c).FillWidth().MinHeight(64).Padding(0, 12).Gap(8).AlignItems(ui.Center).Children(func() {
		m.navigationBack(c, "/desktops")
		ui.Text(c, tr("Desktop")).Grow(1).TextAlign(ui.Center).FontSize(m.Font(16)).FontWeight(600)
		if m.homeAction(c, "add-desktop", tr("Add desktop"), "plus").Clicked() {
			m.addDesktop()
		}
	})
	ui.Scroll(c.Key("saved-desktops")).FillWidth().Grow(1).MinHeight(0).Children(func() {
		ui.Column(c).FillWidth().Padding(20, 16).Gap(14).Children(func() {
			ui.Text(c, tr("Saved desktops")).FontSize(m.Font(13)).TextColor(p.muted).Margin(0, 8)
			if m.DesktopNotice != "" {
				ui.Text(c.Key("notice"), m.DesktopNotice).FontSize(m.Font(14)).TextColor(p.muted).LineHeight(1.4).Transition(widgets.Reveal)
			}
			if m.desktopError != "" {
				ui.Text(c.Key("error"), m.desktopError).FontSize(m.Font(14)).TextColor(widgets.Danger).Transition(widgets.Reveal)
				if m.pill(c, "retry-save", tr("Retry"), false).Clicked() {
					if m.desktopLoadFailed {
						go m.loadSaved()
					} else {
						m.SaveDesktops()
					}
				}
			}
			for _, desktop := range m.Desktops.Items {
				if m.renamingDesktop == desktop.ID {
					m.desktopRenameRow(c, desktop)
					continue
				}
				// Desktops come, go and make room as table rows.
				ui.Row(c.Key(desktop.ID)).FillWidth().Padding(8).Gap(4).AlignItems(ui.Center).Background(p.surface).Radius(16).Transition(widgets.RowMotion).Children(func() {
					current := desktop.Link == m.Link
					row := m.phoneButton(c.Key("switch")).Grow(1).MinWidth(0).MinHeight(60).Padding(6, 8).Gap(12).Label(tr("Connect to desktop ") + desktop.Name)
					row.Children(func() {
						widgets.Icon(c, "terminal-2", 23, p.ink)
						ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
							ui.Text(c, desktop.Name).FontSize(m.Font(17)).FontWeight(500).SingleLine().Ellipsis("…")
							status := tr("Saved")
							if current {
								status = tr("Current desktop · ") + textutil.FirstNonEmpty(m.ConnectionLine(), tr("Connected"))
							}
							ui.Text(c, status).FontSize(m.Font(12)).TextColor(p.muted).MaxLines(2).ContentTransition(ui.ContentTransition{})
						})
						if current && m.Connected {
							ui.Box(c.Key("connected")).Size(7, 7).Radius(4).Background(p.ok).Transition(widgets.CrossFade)
						}
					})
					if row.Clicked() {
						m.SwitchDesktop(desktop.ID)
					}
					more := m.homeAction(c, "more", tr("Desktop actions ")+desktop.Name, "dots")
					more.PopoverMenuButton(func(menu *ui.Menu) {
						if menu.Item(tr("Share connection link")).Chosen() {
							go m.shareDesktopLink(desktop.Link)
						}
						if menu.Item(tr("Rename desktop")).Chosen() {
							m.renamingDesktop, m.desktopNameDraft = desktop.ID, desktop.Name
						}
						if menu.Item(tr("Remove desktop")).Chosen() {
							m.RemoveDesktop(desktop.ID)
						}
					})
				})
			}
			if len(m.Desktops.Items) == 0 {
				ui.Text(c, tr("No saved desktops yet")).FontSize(m.Font(16)).TextColor(p.muted).Margin(12, 8)
			}
			if m.pill(c, "add-desktop", tr("Add desktop"), true).FillWidth().Clicked() {
				m.addDesktop()
			}
		})
	})
}

func (m *App) shareDesktopLink(raw string) {
	addr, err := remote.ParseLink(raw)
	if err == nil {
		err = mygo.Share(mygo.ShareOptions{URL: remote.Link(addr)})
	}
	if err != nil {
		mygo.Dialog.Message(mygo.MessageOptions{Parent: m.win, Title: tr("Unable to share connection link")})
	}
}

// An empty name returns the desktop to the host name it reports.
func (m *App) desktopRenameRow(c *ui.Context, desktop phonecache.Desktop) {
	p := m.Pal
	ui.Row(c.Key("rename:"+desktop.ID)).FillWidth().MinHeight(76).Padding(8, 8, 8, 14).Gap(6).AlignItems(ui.Center).Background(p.surface).Radius(16).Transition(widgets.RowMotion).Children(func() {
		input := ui.TextInput(c.Key("name"), &m.desktopNameDraft).Label(tr("Desktop name")).Placeholder(desktop.Name).Grow(1).MinWidth(0).MinHeight(44).
			FontSize(m.Font(16)).Background(p.surface).Border(0, p.surface).AutoFocus().ReturnKey(ui.ReturnDone)
		if m.pill(c, "cancel-rename", tr("Cancel"), false).Background(p.Bg).Clicked() {
			m.renamingDesktop = ""
			c.Blur()
		}
		if m.pill(c, "save-rename", tr("Save"), true).Clicked() || input.Submitted() {
			m.RenameDesktop(desktop.ID, m.desktopNameDraft)
			m.renamingDesktop = ""
			c.Blur()
		}
	})
}

func (m *App) addDesktopView(c *ui.Context) {
	ui.Row(c).FillWidth().MinHeight(64).Padding(0, 12).Gap(8).AlignItems(ui.Center).Children(func() {
		m.navigationBack(c, "/desktop/add")
		ui.Text(c, tr("Add desktop")).Grow(1).TextAlign(ui.Center).FontSize(m.Font(16)).FontWeight(600)
		ui.Box(c).Size(44, 44)
	})
	m.pairView(c)
}
