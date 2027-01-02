package mobile

import (
	"fmt"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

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
	ui.OnCleanup(func() {
		m.desktopActionsOpen = false
		m.renamingDesktop = ""
		m.confirmRemoveDesktop = ""
	})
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
		ui.DynamicOn(m.revision().Get, func(_ uint64) {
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
						widgets.Icon("device-desktop", 26, p.muted)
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
				large := m.textScale > 1.3
				for i, desktop := range m.Desktops.Items {
					if i > 0 {
						if large {
							m.insetSeparator()
						} else {
							m.insetSeparatorAt(16 + 22 + 12)
						}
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
							if !large {
								widgets.Icon("device-desktop", 22, iconColor)
							}
							ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
								ui.Text(desktop.Name).Style(s.FontSize(m.Font(17)), s.FontWeight(500), s.MaxLines(3), s.Ellipsis("…"))
								status := tr("Saved")
								if current {
									status = tr("Current desktop · ") + textutil.FirstNonEmpty(m.ConnectionLine(), tr("Connected"))
								}
								ui.Text(status).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted), s.LineHeight(1.3)).ContentTransition(ui.ContentTransition{})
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
						more.OnClick(func() {
							defer m.Refresh()
							mobileFeedback(mygo.Haptics.Selection)
							m.desktopActionID = desktop.ID
							m.desktopActionsOpen = true
						})
					})
				}
			})
		})
	})
	m.desktopActionsSheet()
	m.desktopRenameDialog()
	m.desktopRemoveDialog()
}

func (m *App) desktopActionsSheet() {
	p := m.Pal
	m.mobileActionSheet("desktop-actions", &m.desktopActionsOpen, tr("Desktop"), func(panel ui.Element) {
		panel.Style(s.Gap(8))
		ui.ScrollView().Key("desktop-actions-list").Style(s.Width(s.Fill), s.MinHeight(0), s.Shrink(1), s.Radius(mobileRadiusCard), s.Overflow(s.Clip), s.Background(m.groupedSurface())).Children(func() {
			ui.Column().Style(s.Width(s.Fill)).Children(func() {
				ui.DynamicOn(m.revision().Get, func(_ uint64) {
					desktop, ok := m.Desktops.find(m.desktopActionID)
					if !ok {
						return
					}
					current := desktop.Link == m.Link
					status := tr("Saved")
					if current {
						status = tr("Current desktop · ") + textutil.FirstNonEmpty(m.ConnectionLine(), tr("Connected"))
					}
					ui.Column().Style(s.Width(s.Fill), s.Padding(14, 16), s.Gap(2), s.Align(s.Center)).Children(func() {
						ui.Text(desktop.Name).Style(s.FontSize(m.Font(13)), s.FontWeight(600), s.TextColor(p.muted), s.TextAlign(s.Center), s.SingleLine(true), s.Ellipsis("…"))
						ui.Text(status).Style(s.FontSize(m.Font(12)), s.TextColor(p.muted), s.TextAlign(s.Center), s.SingleLine(true), s.Ellipsis("…"))
					})
					m.hairline()
					m.desktopSheetAction(tr("Share connection link"), widgets.LinkInk).OnClick(func() {
						defer m.Refresh()
						m.desktopActionsOpen = false
						go m.shareDesktopLink(desktop.Link)
					})
					m.hairline()
					m.desktopSheetAction(tr("Rename desktop"), widgets.LinkInk).OnClick(func() {
						defer m.Refresh()
						m.desktopActionsOpen = false
						m.renamingDesktop, m.desktopNameDraft = desktop.ID, desktop.Name
					})
					m.hairline()
					m.desktopSheetAction(tr("Remove desktop"), p.danger).OnClick(func() {
						defer m.Refresh()
						m.desktopActionsOpen = false
						targetID := desktop.ID
						targetName := desktop.Name
						if targetName == "" {
							targetName = tr("Desktop")
						}
						if m.confirmNativeAlert(tr("Remove desktop"), targetName, tr("Remove"), true, func() {
							m.RemoveDesktop(targetID)
						}) {
							return
						}
						m.confirmRemoveDesktop = targetID
					})
				})
			})
		})
		cancel := m.phoneButton().Style(s.Width(s.Fill), s.MinHeight(58), s.NoShrink(true), s.Padding(14, 16), s.Radius(mobileRadiusCard), s.Background(m.groupedSurface()), s.Justify(s.Center)).Label(tr("Cancel"))
		cancel.Children(func() {
			ui.Text(tr("Cancel")).Style(s.FontSize(m.Font(20)), s.FontWeight(600), s.TextColor(widgets.LinkInk), s.MinWidth(0), s.TextAlign(s.Center))
		})
		cancel.OnClick(func() {
			defer m.Refresh()
			m.desktopActionsOpen = false
		})
	})
}

func (m *App) desktopSheetAction(label string, color s.Color) ui.Element {
	button := m.phoneButtonBase().Style(s.Width(s.Fill), s.MinHeight(58), s.NoShrink(true), s.Padding(14, 16), s.Radius(0), s.Justify(s.Center)).Label(label).Style(widgets.HoverColors)
	button.Style(s.Pressed(s.Background(m.Pal.line)))
	button.Children(func() {
		ui.Text(label).Style(s.Grow(1), s.MinWidth(0), s.FontSize(m.Font(20)), s.TextColor(color), s.TextAlign(s.Center), s.SingleLine(true), s.Ellipsis("…"))
	})
	return button
}

// desktopRenameDialog presents a native iOS-style centered alert with a text
// field. An empty name returns the desktop to the host name it reports.
func (m *App) desktopRenameDialog() {
	c := ui.Current()
	p := m.Pal
	m.mobileAlertDialog("rename-desktop-dialog", func() bool { return m.renamingDesktop != "" }, func() {
		m.renamingDesktop = ""
		c.Blur()
		m.Refresh()
	}, 290, tr("Rename desktop"), func(close func()) {
		targetID := m.renamingDesktop
		placeholder := tr("Desktop name")
		if desktop, ok := m.Desktops.find(targetID); ok && desktop.Name != "" {
			placeholder = desktop.Name
		}

		draft := widgets.ValueSignal(&m.desktopNameDraft)
		save := func() {
			defer m.Refresh()
			if targetID != "" {
				m.RenameDesktop(targetID, draft.Peek())
			}
			m.renamingDesktop = ""
			c.Blur()
			close()
		}

		ui.Column().Style(s.Width(s.Fill), s.Padding(20, 16, 16, 16), s.Gap(12), s.Align(s.Center)).Children(func() {
			ui.Text(tr("Rename desktop")).Style(s.FontSize(m.Font(17)), s.FontWeight(600), s.TextAlign(s.Center))
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(0, 0, 0, 12), s.Radius(mobileRadiusControl), s.Background(m.groupedFieldBackground(true)), s.BorderWidth(0.5), s.BorderColor(p.line), s.Gap(4)).Children(func() {
				input := ui.TextInputBase(draft).Placeholder(placeholder).ReturnKey(ui.ReturnDone)
				input.Key("name").Label(tr("Desktop name")).Style(s.Grow(1), s.MinWidth(0), s.MinHeight(44), s.Padding(10, 0), s.FontSize(m.Font(16))).AutoFocus()
				input.OnSubmit(save)
				ui.Show(func() bool { return draft.Get() != "" }, func() {
					clear := m.navActionTinted("clear-desktop-name", tr("Delete"), "x", 14, p.muted).KeepFocus()
					clear.OnClick(func() { draft.Set("") })
				})
			})
		})
		m.hairline()
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Stretch)).Children(func() {
			cancel := m.phoneButtonBase().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.MinHeight(44), s.Padding(10, 8), s.Radius(0), s.Justify(s.Center)).Label(tr("Cancel")).Style(widgets.HoverColors)
			cancel.Style(s.Pressed(s.Background(p.line)))
			cancel.Children(func() {
				ui.Text(tr("Cancel")).Style(s.FontSize(m.Font(17)), s.TextColor(widgets.LinkInk), s.SingleLine(true), s.Ellipsis("…"))
			})
			cancel.OnClick(func() {
				defer m.Refresh()
				m.renamingDesktop = ""
				c.Blur()
				close()
			})
			m.verticalHairline()
			confirm := m.phoneButtonBase().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.MinHeight(44), s.Padding(10, 8), s.Radius(0), s.Justify(s.Center)).Label(tr("Save")).Style(widgets.HoverColors)
			confirm.Style(s.Pressed(s.Background(p.line)))
			confirm.Children(func() {
				ui.Text(tr("Save")).Style(s.FontSize(m.Font(17)), s.FontWeight(600), s.TextColor(widgets.LinkInk), s.SingleLine(true), s.Ellipsis("…"))
			})
			confirm.OnClick(save)
		})
	})
}

func (m *App) desktopRemoveDialog() {
	p := m.Pal
	m.mobileAlertDialog("confirm-remove-desktop", func() bool { return m.confirmRemoveDesktop != "" }, func() {
		m.confirmRemoveDesktop = ""
		m.Refresh()
	}, 270, tr("Remove desktop"), func(close func()) {
		targetID := m.confirmRemoveDesktop
		targetName := tr("Desktop")
		if desktop, ok := m.Desktops.find(targetID); ok && desktop.Name != "" {
			targetName = desktop.Name
		}
		ui.Column().Style(s.Width(s.Fill), s.Padding(20, 16, 16, 16), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text(tr("Remove desktop")).Style(s.FontSize(m.Font(17)), s.FontWeight(600), s.TextAlign(s.Center))
			ui.Text(targetName).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted), s.TextAlign(s.Center), s.LineHeight(1.35))
		})
		m.hairline()
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Stretch)).Children(func() {
			cancel := m.phoneButtonBase().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.MinHeight(44), s.Padding(10, 8), s.Radius(0), s.Justify(s.Center)).Label(tr("Cancel")).Style(widgets.HoverColors)
			cancel.Style(s.Pressed(s.Background(p.line)))
			cancel.Children(func() {
				ui.Text(tr("Cancel")).Style(s.FontSize(m.Font(17)), s.TextColor(widgets.LinkInk), s.SingleLine(true), s.Ellipsis("…"))
			})
			cancel.OnClick(func() {
				defer m.Refresh()
				m.confirmRemoveDesktop = ""
				close()
			})
			m.verticalHairline()
			confirm := m.phoneButtonBase().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.MinHeight(44), s.Padding(10, 8), s.Radius(0), s.Justify(s.Center)).Label(tr("Remove")).Style(widgets.HoverColors)
			confirm.Style(s.Pressed(s.Background(p.line)))
			confirm.Children(func() {
				ui.Text(tr("Remove")).Style(s.FontSize(m.Font(17)), s.FontWeight(600), s.TextColor(p.danger), s.SingleLine(true), s.Ellipsis("…"))
			})
			confirm.OnClick(func() {
				defer m.Refresh()
				m.confirmRemoveDesktop = ""
				close()
				m.RemoveDesktop(targetID)
			})
		})
	})
}

func (m *App) shareDesktopLink(raw string) {
	if remote.IsAgentOnlyLink(raw) {
		return
	}
	addr, err := remote.ParseLink(raw)
	if err == nil {
		err = mygo.Share(mygo.ShareOptions{URL: remote.Link(addr)})
	}
	if err != nil {
		mygo.Dialog.Message(mygo.MessageOptions{Parent: m.win, Title: tr("Unable to share connection link")})
	}
}

func (m *App) addDesktopView() {
	m.navBar(navBarOptions{
		Path:  "/desktop/add",
		Title: tr("Add desktop"),
	})
	m.pairView()
}
