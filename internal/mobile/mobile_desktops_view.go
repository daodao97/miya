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
	ui.Row(c).Grow(1).MinWidth(0).Gap(6).AlignItems(ui.Center).Children(func() {
		b := m.phoneButton(c.Key("desktop-switcher")).Column().Grow(1).MinWidth(0).Padding(0).Gap(3).AlignItems(ui.Start).Label(tr("Switch desktop"))
		b.Children(func() {
			ui.Text(c, "Miya").FontSize(m.Font(22)).FontWeight(600).SingleLine()
			ui.Row(c).FillWidth().Gap(5).AlignItems(ui.Center).Children(func() {
				label := textutil.FirstNonEmpty(m.ConnectionLine(), m.DesktopName(), tr("Connected"))
				ui.Text(c, label).FontSize(m.Font(12)).TextColor(p.muted).MinWidth(0).Shrink(1).SingleLine().Ellipsis("…").ContentTransition(ui.ContentTransition{})
				widgets.Icon(c, "chevron-down", 11, p.muted)
			})
		})
		if b.Clicked() {
			m.openDesktopManager()
		}
		if update := m.appUpdate; update.version != "" {
			label := fmt.Sprintf(tr("Available version: %s"), update.version)
			if m.navActionTinted(c, "miya-update", label, "arrow-up", 18, p.link).Background(p.link.Alpha(0.12)).Clicked() {
				go mygo.Shell.OpenExternal(update.url)
			}
		}
	})
}

func (m *App) desktopsView(c *ui.Context) {
	p := m.Pal
	m.navBar(c, navBarOptions{
		Path:          "/desktops",
		Title:         tr("Desktop"),
		TrailingCount: 1,
		Trailing: func() {
			if m.navAction(c, "add-desktop", tr("Add desktop"), "plus").Clicked() {
				m.addDesktop()
			}
		},
	})
	m.settingsBody(c, func() {
		if m.DesktopNotice != "" {
			ui.Text(c.Key("notice"), m.DesktopNotice).FontSize(m.Font(14)).TextColor(p.muted).LineHeight(1.4).PaddingX(16).Transition(widgets.Reveal)
		}
		if m.desktopError != "" {
			ui.Column(c.Key("error-wrap")).FillWidth().Gap(10).PaddingX(16).Transition(widgets.Reveal).Children(func() {
				ui.Text(c.Key("error"), m.desktopError).FontSize(m.Font(14)).TextColor(p.danger).Wrap()
				if m.secondaryActionButton(c, "retry-save", tr("Retry"), false).Clicked() {
					if m.desktopLoadFailed {
						go m.loadSaved()
					} else {
						m.SaveDesktops()
					}
				}
			})
		}
		if len(m.Desktops.Items) == 0 {
			m.settingsGroup(c.Key("empty"), tr("Saved desktops"), "", func() {
				ui.Column(c).FillWidth().Padding(24, 16).Gap(12).AlignItems(ui.Center).Children(func() {
					widgets.Icon(c, "terminal-2", 26, p.muted)
					ui.Text(c, tr("No saved desktops yet")).FontSize(m.Font(15)).TextColor(p.muted).TextAlign(ui.Center)
				})
			})
			if m.primaryActionButton(c, "add-desktop-empty", tr("Add desktop"), false).Clicked() {
				m.addDesktop()
			}
			return
		}
		m.settingsGroup(c.Key("saved-desktops"), tr("Saved desktops"), "", func() {
			for i, desktop := range m.Desktops.Items {
				if i > 0 {
					m.settingsSeparator(c.Key(i))
				}
				if m.renamingDesktop == desktop.ID {
					m.desktopRenameRow(c, desktop)
					continue
				}
				// Desktops come, go and make room as inset grouped table rows.
				ui.Row(c.Key(desktop.ID)).FillWidth().Padding(4, 6, 4, 0).Gap(4).AlignItems(ui.Center).Transition(widgets.RowMotion).Children(func() {
					current := desktop.Link == m.Link
					row := m.settingsButton(c.Key("switch"), tr("Connect to desktop ")+desktop.Name).Grow(1).MinWidth(0).MinHeight(60).Padding(10, 12, 10, 16).Gap(12)
					row.Children(func() {
						iconColor := p.muted
						if current {
							iconColor = p.link
						}
						widgets.Icon(c, "terminal-2", 22, iconColor)
						ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
							ui.Text(c, desktop.Name).FontSize(m.Font(17)).FontWeight(500).SingleLine().Ellipsis("…")
							status := tr("Saved")
							if current {
								status = tr("Current desktop · ") + textutil.FirstNonEmpty(m.ConnectionLine(), tr("Connected"))
							}
							ui.Text(c, status).FontSize(m.Font(13)).TextColor(p.muted).MaxLines(2).ContentTransition(ui.ContentTransition{})
						})
						if current && m.Connected {
							ui.Box(c.Key("connected")).Size(8, 8).Radius(4).Background(p.ok).Transition(widgets.CrossFade)
						}
					})
					if row.Clicked() {
						m.SwitchDesktop(desktop.ID)
					}
					more := m.navActionTinted(c, "more", tr("Desktop actions ")+desktop.Name, "dots", 20, p.muted)
					more.PopoverMenuButton(func(menu *ui.Menu) {
						if menu.Item(tr("Share connection link")).Chosen() {
							go m.shareDesktopLink(desktop.Link)
						}
						if menu.Item(tr("Rename desktop")).Chosen() {
							m.renamingDesktop, m.desktopNameDraft = desktop.ID, desktop.Name
						}
						if menu.Item(tr("Remove desktop")).Chosen() {
							m.confirmRemoveDesktop = desktop.ID
						}
					})
				})
			}
		})
	})
	if m.confirmRemoveDesktop != "" {
		targetID := m.confirmRemoveDesktop
		targetName := tr("Desktop")
		for _, item := range m.Desktops.Items {
			if item.ID == targetID {
				targetName = item.Name
				break
			}
		}
		open := true
		m.mobileAlertConfirm(c, "confirm-remove-desktop", &open, tr("Remove desktop"), targetName, tr("Remove desktop"), true, func() {
			m.confirmRemoveDesktop = ""
			m.RemoveDesktop(targetID)
		})
		if !open {
			m.confirmRemoveDesktop = ""
		}
	}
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
	ui.Column(c.Key("rename:"+desktop.ID)).FillWidth().Padding(12, 16).Gap(10).Transition(widgets.RowMotion).Children(func() {
		input := m.mobileInput(c, "name", &m.desktopNameDraft, tr("Desktop name"), desktop.Name, true).AutoFocus().ReturnKey(ui.ReturnDone)
		ui.Row(c).FillWidth().Gap(8).Children(func() {
			if m.ApprovalButton(c, "cancel-rename", tr("Cancel"), false, false).Grow(1).Clicked() {
				m.renamingDesktop = ""
				c.Blur()
			}
			if m.ApprovalButton(c, "save-rename", tr("Save"), true, false).Grow(1).Clicked() || input.Submitted() {
				m.RenameDesktop(desktop.ID, m.desktopNameDraft)
				m.renamingDesktop = ""
				c.Blur()
			}
		})
	})
}

func (m *App) addDesktopView(c *ui.Context) {
	m.navBar(c, navBarOptions{
		Path:    "/desktop/add",
		Title:   tr("Add desktop"),
		Divider: true,
	})
	m.pairView(c)
}
