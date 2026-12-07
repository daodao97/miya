package mobile

import (
	"fmt"
	"strings"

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
	ui.ScrollView().Key("settings-scroll").Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(16, 16, 28, 16), s.Gap(24)).Children(body)
	})
}

// The groups take no position transition: a page pushed onto the stack
// lays out once before it settles, and a Position spring here would fly
// every group in from that first layout as the page opens.
func (m *App) settingsGroup(title, footer string, body func()) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		if title != "" {
			// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(m.Pal.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(title).Style(s.FontSize(m.Font(13)), s.TextColor(m.Pal.muted), s.Padding(0, 16, 0, 16))
		}
		// TODO(mygo 1.0): .Background(m.settingsSurface()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(s.Width(s.Fill), s.Background(m.settingsSurface()), s.Radius(12), s.Overflow(s.Clip)).Children(body)
		if footer != "" {
			// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(m.Pal.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(footer).Style(s.FontSize(m.Font(13)), s.TextColor(m.Pal.muted), s.LineHeight(1.3), s.Padding(0, 16, 0, 16))
		}
	})
}

func (m *App) settingsSeparator() {
	m.insetSeparator()
}

func (m *App) settingsButton(label string) ui.Element {
	// A table view's cell: its fill shows the touch, and fades once let go.
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	row := m.phoneButtonBase().Style(s.Width(s.Fill), s.MinWidth(0), s.MinHeight(52), s.Padding(12, 16), s.Radius(0)).Label(label).Style(widgets.HoverColors)
	// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
	// TODO(mygo 1.0): IsDisabled is gone: a drawing reads p.Disabled(), true while the element or one it is inside is disabled
	row.Style(s.Pressed(s.Background(m.Pal.line)))
	return row
}

// At accessibility sizes the value moves below its label. The whole row
// remains a single navigation target, regardless of the number of lines.
func (m *App) settingsNavigation(label, value string) ui.Element {
	c := ui.Current()
	return m.settingsButton(label).Style(s.Gap(12)).Children(func() {
		content := ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(12), s.Align(s.Center))
		large := m.textScale > 1.3
		if large {
			// TODO(mygo 1.0): .AlignItems is an attribute now: put s.Align(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Gap is an attribute now: put s.Gap(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Column is an attribute now: put s.Direction(s.Vertical) in the element's Style, given a signal or a function of the state
			content.Style(s.Direction(s.Vertical)).Style(s.Gap(4)).Style(s.Align(s.Start))
		}
		content.Children(func() {
			// TODO(mygo 1.0): .FontSize(m.Font(17)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			text := ui.Text(label).Style(s.FontSize(m.Font(17)), s.MinWidth(0))
			if !large {
				// TODO(mygo 1.0): .Grow is an attribute now: put s.Grow(…) in the element's Style, given a signal or a function of the state
				text.Style(s.Grow(1))
			}
			if value != "" {
				// TODO(mygo 1.0): .FontSize(m.Font(16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(m.Pal.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				valueText := ui.Text(value).Style(s.FontSize(m.Font(16)), s.TextColor(m.Pal.muted), s.MinWidth(0))
				if !large {
					// TODO(mygo 1.0): .TextAlign is an attribute now: put s.TextAlign(…) in the element's Style, given a signal or a function of the state
					// TODO(mygo 1.0): .MaxWidth is an attribute now: put s.MaxWidth(…) in the element's Style, given a signal or a function of the state
					valueText.Style(s.MaxWidth(c.Size().Get().Width * 0.4)).Style(s.TextAlign(s.End))
				}
			}
		})
		widgets.Icon("chevron-right", 14, m.Pal.muted)
	})
}

func (m *App) settingsAction(label string) ui.Element {
	return m.settingsButton(label).Children(func() {
		// TODO(mygo 1.0): .FontSize(m.Font(17)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(m.Pal.link) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(label).Style(s.FontSize(m.Font(17)), s.TextColor(m.Pal.link), s.MinWidth(0))
	})
}

func (m *App) settingsView() {
	m.settingsHeader("/settings", tr("Settings"))
	m.settingsBody(func() {
		// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
		m.settingsGroup(tr("General"), "", func() {
			// TODO(mygo 1.0): settingsNavigation no longer takes a context: give the key to the element it makes with .Key
			m.settingsNavigation(tr("Language"), m.interfaceLanguageName()).OnClick(func() {
				defer m.Refresh()
				m.Router().Push("/settings/language")
			})
			m.settingsSeparator()
			// TODO(mygo 1.0): settingsNavigation no longer takes a context: give the key to the element it makes with .Key
			m.settingsNavigation(tr("Voice input"), tr("WeChat")).OnClick(func() {
				defer m.Refresh()
				m.Router().Push("/settings/voice")
			})
			m.settingsSeparator()
			m.projectIconSetting()
		})
		// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
		m.settingsGroup(tr("Desktop connections"), m.desktopConnectionsFooter(), func() {
			// TODO(mygo 1.0): settingsNavigation no longer takes a context: give the key to the element it makes with .Key
			m.settingsNavigation(tr("Manage desktops"), textutil.FirstNonEmpty(m.DesktopName(), tr("Desktop"))).OnClick(func() {
				defer m.Refresh()
				m.openDesktopManager()
			})
			m.settingsSeparator()
			// TODO(mygo 1.0): settingsAction no longer takes a context: give the key to the element it makes with .Key
			m.settingsAction(tr("Reconnect")).OnClick(func() {
				defer m.Refresh()
				m.ForceReconnect()
			})
			m.settingsSeparator()
			// TODO(mygo 1.0): settingsAction no longer takes a context: give the key to the element it makes with .Key
			m.settingsAction(tr("Add desktop")).OnClick(func() {
				defer m.Refresh()
				m.addDesktop()
			})
		})
		// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
		m.settingsGroup(tr("Conversations"), "", func() {
			// TODO(mygo 1.0): settingsNavigation no longer takes a context: give the key to the element it makes with .Key
			m.settingsNavigation(tr("Reply translation"), translationSettingValue()).OnClick(func() {
				defer m.Refresh()
				m.Router().Push("/settings/translation")
			})
		})
		footer := tr("Get alerts when tasks finish or need confirmation") + "\n" + tr("Also allow Miya notifications in Settings.")
		// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
		m.settingsGroup(tr("Notifications"), footer, func() {
			enabled := !m.PushDisabled
			m.settingsSwitchRow("push", tr("Mobile notifications"), &enabled, tr("Enable mobile notifications"), false, func() {
				m.setPushEnabled(enabled)
			})
			m.settingsSeparator()
			readAllDisabled := len(m.State.Notifications.Unread) == 0 || !m.Connected
			// TODO(mygo 1.0): settingsButton no longer takes a context: give the key to the element it makes with .Key
			row := m.settingsButton(tr("Mark all as read")).Disabled(readAllDisabled)
			readAllColor := m.Pal.link
			if readAllDisabled {
				readAllColor = m.Pal.muted
			}
			row.Children(func() {
				// TODO(mygo 1.0): .FontSize(m.Font(17)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(readAllColor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("Mark all as read")).Style(s.FontSize(m.Font(17)), s.TextColor(readAllColor), s.Grow(1), s.MinWidth(0))
				// TODO(mygo 1.0): .FontSize(m.Font(16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(m.Pal.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Textf("%d", len(m.State.Notifications.Unread)).Label(fmt.Sprintf(tr("%d unread conversations"), len(m.State.Notifications.Unread))).Style(s.FontSize(m.Font(16)), s.TextColor(m.Pal.muted), s.NoShrink(true))
			})
			row.OnClick(func() {
				defer m.Refresh()
				m.markAllRead()
			})
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !m.PushDisabled && m.pushError != "" {
			// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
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
		// TODO(mygo 1.0): languageSettings no longer takes a context: give the key to the element it makes with .Key
		m.languageSettings()
	})
}

func (m *App) voiceSettingsPage() {
	m.settingsHeader("/settings/voice", tr("Voice input"))
	m.settingsBody(func() {
		// TODO(mygo 1.0): voiceSettings no longer takes a context: give the key to the element it makes with .Key
		ui.DynamicOn(m.revision().Get, func(_ uint64) { m.voiceSettings() })
	})
}

func (m *App) languageSettings() {
	selected := prefs.NormalizeInterfaceLanguage(prefs.Load("interfaceLanguage"))
	m.settingsGroup("", tr("Changes apply immediately on this device."), func() {
		ui.Column().Style(s.Width(s.Fill)).Role(ui.RoleRadioGroup).Label(tr("Interface language")).Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for index, choice := range []struct{ tag, label string }{{"", tr("Follow system")}, {"zh-Hans", i18n.Autonym("zh-Hans")}, {"en", i18n.Autonym("en")}} {
				if index > 0 {
					m.settingsSeparator()
				}
				// TODO(mygo 1.0): settingsButton no longer takes a context: give the key to the element it makes with .Key
				row := m.settingsButton(choice.label).Style(s.Gap(12)).Role(ui.RoleRadio).Checked(selected == choice.tag)
				row.Children(func() {
					// TODO(mygo 1.0): .FontSize(m.Font(17)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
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
