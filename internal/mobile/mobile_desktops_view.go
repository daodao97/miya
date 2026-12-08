package mobile

import (
	"fmt"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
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

func (m *App) drawerDesktopSwitcher() {
	p := m.Pal
	ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(6), s.Align(s.Center)).Children(func() {
		b := m.phoneButton().Style(s.Direction(s.Vertical), s.Grow(1), s.MinWidth(0), s.Padding(0), s.Gap(3), s.Align(s.Start)).Label(tr("Switch desktop"))
		b.Children(func() {
			ui.Text("Miya").Style(s.FontSize(m.Font(22)), s.FontWeight(600), s.SingleLine(true))
			ui.Row().Style(s.Width(s.Fill), s.Gap(5), s.Align(s.Center)).Children(func() {
				label := textutil.FirstNonEmpty(m.ConnectionLine(), m.DesktopName(), tr("Connected"))
				ui.Text(label).Style(s.FontSize(m.Font(12)), s.TextColor(p.muted), s.MinWidth(0), s.Shrink(1), s.SingleLine(true), s.Ellipsis("…")).ContentTransition(ui.ContentTransition{})
				widgets.Icon("chevron-down", 11, p.muted)
			})
		})
		b.OnClick(func() {
			defer m.Refresh()
			m.openDesktopManager()
		})
		if update := m.appUpdate; update.version != "" {
			label := fmt.Sprintf(tr("Available version: %s"), update.version)
			m.navActionTinted("miya-update", label, "arrow-up", 18, p.link).Style(s.Background(p.link.Alpha(0.12))).OnClick(func() {
				defer m.Refresh()
				go mygo.Shell.OpenExternal(update.url)
			})
		}
	})
}

func (m *App) desktopsView() {
	p := m.Pal
	m.navBar(navBarOptions{
		Path:          "/desktops",
		Title:         tr("Desktop"),
		TrailingCount: 1,
		Trailing: func() {
			m.navAction("add-desktop", tr("Add desktop"), "plus").OnClick(func() {
				defer m.Refresh()
				m.addDesktop()
			})
		},
	})
	m.settingsBody(func() {
		if m.DesktopNotice != "" {
			ui.Text(m.DesktopNotice).Key("notice").Style(s.FontSize(m.Font(14)), s.TextColor(p.muted), s.LineHeight(1.4), s.Padding(0, 16, 0, 16)).Style(widgets.Reveal)
		}
		if m.desktopError != "" {
			ui.Column().Key("error-wrap").Style(s.Width(s.Fill), s.Gap(10), s.Padding(0, 16, 0, 16)).Style(widgets.Reveal).Children(func() {
				ui.Text(m.desktopError).Key("error").Style(s.FontSize(m.Font(14)), s.TextColor(p.danger))
				m.secondaryActionButton("retry-save", tr("Retry"), false).OnClick(func() {
					defer m.Refresh()
					if m.desktopLoadFailed {
						go m.loadSaved()
					} else {
						m.SaveDesktops()
					}
				})
			})
		}
		if len(m.Desktops.Items) == 0 {
			m.settingsGroup(tr("Saved desktops"), "", func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(24, 16), s.Gap(12), s.Align(s.Center)).Children(func() {
					widgets.Icon("terminal-2", 26, p.muted)
					ui.Text(tr("No saved desktops yet")).Style(s.FontSize(m.Font(15)), s.TextColor(p.muted), s.TextAlign(s.Center))
				})
			})
			m.primaryActionButton("add-desktop-empty", tr("Add desktop"), false).OnClick(func() {
				defer m.Refresh()
				m.addDesktop()
			})
			return
		}
		m.settingsGroup(tr("Saved desktops"), "", func() {
			for i, desktop := range m.Desktops.Items {
				if i > 0 {
					m.settingsSeparator()
				}
				if m.renamingDesktop == desktop.ID {
					m.desktopRenameRow(desktop)
					continue
				}
				// Desktops come, go and make room as inset grouped table rows.
				ui.Row().Key(desktop.ID).Style(s.Width(s.Fill), s.Padding(4, 6, 4, 0), s.Gap(4), s.Align(s.Center)).Style(widgets.RowMotion).Children(func() {
					current := desktop.Link == m.Link
					row := m.settingsButton(tr("Connect to desktop ")+desktop.Name).Style(s.Grow(1), s.MinWidth(0), s.MinHeight(60), s.Padding(10, 12, 10, 16), s.Gap(12))
					row.Children(func() {
						iconColor := p.muted
						if current {
							iconColor = p.link
						}
						widgets.Icon("terminal-2", 22, iconColor)
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
							ui.Text(desktop.Name).Style(s.FontSize(m.Font(17)), s.FontWeight(500), s.SingleLine(true), s.Ellipsis("…"))
							status := tr("Saved")
							if current {
								status = tr("Current desktop · ") + textutil.FirstNonEmpty(m.ConnectionLine(), tr("Connected"))
							}
							ui.Text(status).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted), s.MaxLines(2)).ContentTransition(ui.ContentTransition{})
						})
						if current && m.Connected {
							ui.Box().Key("connected").Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(p.ok)).Style(widgets.CrossFade)
						}
					})
					row.OnClick(func() {
						defer m.Refresh()
						m.SwitchDesktop(desktop.ID)
					})
					more := m.navActionTinted("more", tr("Desktop actions ")+desktop.Name, "dots", 20, p.muted)
					more.PopoverMenuButton(func(menu *ui.Menu) {
						menu.Item(tr("Share connection link")).OnClick(func() {
							defer m.Refresh()
							go m.shareDesktopLink(desktop.Link)
						})
						menu.Item(tr("Rename desktop")).OnClick(func() {
							defer m.Refresh()
							m.renamingDesktop, m.desktopNameDraft = desktop.ID, desktop.Name
						})
						menu.Item(tr("Remove desktop")).OnClick(func() {
							defer m.Refresh()
							m.confirmRemoveDesktop = desktop.ID
						})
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
		m.mobileAlertConfirm("confirm-remove-desktop", &open, tr("Remove desktop"), targetName, tr("Remove desktop"), true, func() {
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
func (m *App) desktopRenameRow(desktop phonecache.Desktop) {
	c := ui.Current()
	ui.Column().Key("rename:"+desktop.ID).Style(s.Width(s.Fill), s.Padding(12, 16), s.Gap(10)).Style(widgets.RowMotion).Children(func() {
		input := m.mobileInput("name", &m.desktopNameDraft, tr("Desktop name"), desktop.Name, true).ReturnKey(ui.ReturnDone)
		input.AutoFocus()
		ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			m.ApprovalButton("cancel-rename", tr("Cancel"), false, false).Style(s.Grow(1)).OnClick(func() {
				defer m.Refresh()
				m.renamingDesktop = ""
				c.Blur()
			})
			{
				onActivate := func() {
					m.RenameDesktop(desktop.ID, m.desktopNameDraft)
					m.renamingDesktop = ""
					c.Blur()
				}
				m.ApprovalButton("save-rename", tr("Save"), true, false).Style(s.Grow(1)).OnClick(onActivate)
				input.OnSubmit(onActivate)
			}
		})
	})
}

func (m *App) addDesktopView() {
	m.navBar(navBarOptions{
		Path:  "/desktop/add",
		Title: tr("Add desktop"),
	})
	m.pairView()
}
