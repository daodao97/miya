package mobile

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/prefs"
	"miya/internal/remote"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

func mobileSettingsPage(path string) bool {
	return path == "/settings" || strings.HasPrefix(path, "/settings/")
}

func (m *App) settingsBackground() s.Color {
	if m.Dark {
		return m.Pal.Bg
	}
	return m.Pal.surface
}

func (m *App) settingsSurface() s.Color {
	if m.Dark {
		return m.Pal.surface
	}
	return m.Pal.Bg
}

func (m *App) settingsHeader(path, title string) {
	m.navBar(navBarOptions{
		Path:  path,
		Title: title,
	})
}

func (m *App) settingsBody(body func()) {
	mobilePageBody("settings-scroll", 24, body)
}

func mobilePageBody(key string, gap float32, body func()) {
	ui.ScrollView().Key(key).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(16, 16, 28, 16), s.Gap(gap)).Children(body)
	})
}

// The route owns the scroll container. A timer tick or desktop update
// replaces only its contents, so it cannot interrupt a swipe or reset Y.
func (m *App) timedPageBody(key string, gap float32, body func(after func(time.Duration))) {
	mobilePageBody(key, gap, func() {
		widgets.TimedView(func() {
			m.revision().Get()
			_ = m.Router().Path()
		}, body)
	})
}

// The groups take no position transition: a page pushed onto the stack
// lays out once before it settles, and a Position spring here would fly
// every group in from that first layout as the page opens.
func (m *App) settingsGroup(title, footer string, body func()) {
	m.settingsGroupWithFooter(title, func() string { return footer }, body)
}

func (m *App) settingsGroupWithFooter(title string, footer func() string, body func()) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
		if title != "" {
			ui.Text(title).Style(widgets.EyebrowLabel(m.Font(13)), s.FontWeight(500), s.TextColor(m.Pal.muted), s.Padding(0, 16, 0, 16))
		}
		ui.Column().Style(s.Width(s.Fill), s.Background(m.settingsSurface()), s.Radius(12), s.Overflow(s.Clip)).Children(body)
		ui.Show(func() bool { return footer() != "" }, func() {
			ui.Text(footer).Style(s.FontSize(m.Font(13)), s.TextColor(m.Pal.muted), widgets.ProseBody(1.45), s.Padding(2, 16, 0, 16))
		})
	})
}

func (m *App) settingsSeparator() {
	m.insetSeparator()
}

func (m *App) settingsButton(label string) ui.Element {
	// A table view's cell: its fill shows the touch, and fades once let go.
	row := m.phoneButtonBase().Style(s.Width(s.Fill), s.MinWidth(0), s.MinHeight(52), s.Padding(12, 16), s.Radius(0)).Label(label).Style(widgets.HoverColors)
	row.Style(s.Pressed(s.Background(m.Pal.line)))
	return row
}

// At accessibility sizes the value moves below its label. The whole row
// remains a single navigation target, regardless of the number of lines.
func (m *App) settingsNavigation(label, value string) ui.Element {
	return m.settingsValueRow(label, label, value, "chevron-right")
}

func (m *App) settingsValueRow(accessibleLabel, label, value, disclosure string) ui.Element {
	c := ui.Current()
	return m.settingsButton(accessibleLabel).Style(s.Gap(12)).Children(func() {
		content := ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(12), s.Align(s.Center))
		large := m.textScale > 1.3
		if large {
			content.Style(s.Direction(s.Vertical)).Style(s.Gap(4)).Style(s.Align(s.Start))
		}
		content.Children(func() {
			text := ui.Text(label).Style(s.FontSize(m.Font(17)), s.MinWidth(0))
			if !large {
				text.Style(s.Grow(1))
			}
			if value != "" {
				valueText := ui.Text(value).Style(s.FontSize(m.Font(16)), s.TextColor(m.Pal.muted), s.MinWidth(0))
				if !large {
					valueText.Style(s.MaxWidth(func() float32 { return c.Size().Get().Width * 0.4 })).Style(s.TextAlign(s.End))
				}
			}
		})
		widgets.Icon(disclosure, 14, m.Pal.muted)
	})
}

func (m *App) settingsAction(label string) ui.Element {
	return m.settingsButton(label).Children(func() {
		ui.Text(label).Style(s.FontSize(m.Font(17)), s.TextColor(widgets.LinkInk), s.MinWidth(0))
	})
}

func (m *App) settingsView() {
	m.settingsHeader("/settings", tr("Settings"))
	m.settingsBody(func() {
		m.settingsGroup(tr("General"), "", func() {
			m.settingsNavigation(tr("Language"), m.interfaceLanguageName()).OnClick(func() {
				defer m.Refresh()
				m.Router().Push("/settings/language")
			})
			m.settingsSeparator()
			m.settingsNavigation(tr("Voice input"), tr("WeChat")).OnClick(func() {
				defer m.Refresh()
				m.Router().Push("/settings/voice")
			})
			m.settingsSeparator()
			m.projectIconSetting()
		})
		m.settingsGroupWithFooter(tr("Desktop connections"), func() string {
			m.revision().Get()
			return m.desktopConnectionsFooter()
		}, func() {
			m.settingsNavigation(tr("Manage desktops"), textutil.FirstNonEmpty(m.DesktopName(), tr("Desktop"))).OnClick(func() {
				defer m.Refresh()
				m.openDesktopManager()
			})
			m.settingsSeparator()
			m.settingsAction(tr("Reconnect")).OnClick(func() {
				defer m.Refresh()
				m.ForceReconnect()
			})
			m.settingsSeparator()
			m.settingsAction(tr("Add desktop")).OnClick(func() {
				defer m.Refresh()
				m.addDesktop()
			})
		})
		m.settingsGroup(tr("Conversations"), "", func() {
			ui.DynamicOn(translationSettingValue, func(value string) {
				m.settingsNavigation(tr("Reply translation"), value).OnClick(func() {
					defer m.Refresh()
					m.Router().Push("/settings/translation")
				})
			})
		})
		footer := tr("Get alerts when tasks finish or need confirmation") + "\n" + tr("Also allow Miya notifications in Settings.")
		m.settingsGroup(tr("Notifications"), footer, func() {
			enabled := !m.PushDisabled
			m.settingsSwitchRow("push", tr("Mobile notifications"), &enabled, tr("Enable mobile notifications"), false, func() {
				m.setPushEnabled(enabled)
			})
			m.settingsSeparator()
			unread := func() int {
				m.revision().Get()
				return m.DesiredBadge()
			}
			readAllDisabled := func() bool { return unread() == 0 || !m.Connected }
			row := m.settingsButton(tr("Mark all as read")).Disabled(readAllDisabled)
			row.Children(func() {
				ui.Text(tr("Mark all as read")).Style(s.FontSize(m.Font(17)), s.TextColor(func() s.Color {
					if readAllDisabled() {
						return m.Pal.muted
					}
					return widgets.LinkInk
				}), s.Grow(1), s.MinWidth(0))
				ui.Text(func() string { return fmt.Sprint(unread()) }).
					Label(func() string { return fmt.Sprintf(tr("%d unread conversations"), unread()) }).
					Style(s.FontSize(m.Font(16)), s.TextColor(m.Pal.muted), s.FontFeatures("tnum"), s.NoShrink(true))
			})
			row.OnClick(func() {
				defer m.Refresh()
				m.markAllRead()
			})
		})
		if !m.PushDisabled && m.pushError != "" {
			ui.Text(m.pushError).Style(s.FontSize(m.Font(13)), s.TextColor(widgets.Danger), s.Padding(0, 16, 0, 16))
		}
	})
}

func (m *App) interfaceLanguageName() string {
	if selected := prefs.NormalizeInterfaceLanguage(prefs.Load("interfaceLanguage")); selected != "" {
		return i18n.Autonym(selected)
	}
	return tr("Follow system")
}

func (m *App) languageSettingsPage() {
	m.settingsHeader("/settings/language", tr("Language"))
	m.settingsBody(func() {
		m.languageSettings()
	})
}

func (m *App) voiceSettingsPage() {
	m.settingsHeader("/settings/voice", tr("Voice input"))
	m.settingsBody(func() {
		ui.DynamicOn(m.revision().Get, func(_ uint64) { m.voiceSettings() })
	})
}

func (m *App) languageSettings() {
	selected := prefs.NormalizeInterfaceLanguage(prefs.Load("interfaceLanguage"))
	m.settingsGroup("", tr("Changes apply immediately on this device."), func() {
		ui.Column().Style(s.Width(s.Fill)).Role(ui.RoleRadioGroup).Label(tr("Interface language")).Children(func() {
			for index, choice := range []struct{ tag, label string }{{"", tr("Follow system")}, {"zh-Hans", i18n.Autonym("zh-Hans")}, {"en", i18n.Autonym("en")}} {
				if index > 0 {
					m.settingsSeparator()
				}
				row := m.settingsButton(choice.label).Style(s.Gap(12)).Role(ui.RoleRadio).Checked(selected == choice.tag)
				row.Children(func() {
					ui.Text(choice.label).Style(s.FontSize(m.Font(17)), s.Grow(1), s.MinWidth(0))
					if selected == choice.tag {
						widgets.Icon("check", 18, m.Pal.link)
					}
				})
				row.OnClick(func() {
					defer m.Refresh()
					widgets.SetInterfaceLanguage(choice.tag)
				})
			}
		})
	})
}

func (m *App) desktopConnectionsFooter() string {
	if line := m.ConnectionLine(); line != "" {
		return line
	}
	if remote.AutoRelayed() {
		return tr("Using relay automatically after packet loss on direct connection.")
	}
	return ""
}

func (m *App) setPushEnabled(enabled bool) {
	m.PushDisabled = !enabled
	m.updateBadge()
	value := "off"
	if enabled {
		value = "on"
	}
	prefs.Save("phone-notifications", value)
	m.syncPush()
	if enabled {
		m.requestPush()
	}
}
