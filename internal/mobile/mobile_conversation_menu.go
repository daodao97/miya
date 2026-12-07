package mobile

import (
	"miya/internal/appmodel"
	"miya/internal/widgets"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (m *App) conversationActionsSheet() {
	p := m.Pal
	m.mobileBottomSheet("conversation-actions", &m.ConversationMenu, tr("Conversation actions"), func(panel ui.Element) {
		panel.Style(s.Gap(8))
		// Keep Cancel visible while long actions scroll within the safe area.
		// TODO(mygo 1.0): .Background(m.groupedSurface()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.ScrollView().Key("actions-list").Style(s.Width(s.Fill), s.MinHeight(0), s.Shrink(1), s.Radius(mobileRadiusCard), s.Overflow(s.Clip), s.Background(m.groupedSurface())).Children(func() {
			ui.Column().Style(s.Width(s.Fill)).Children(func() {
				// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("Conversation actions")).Style(s.Width(s.Fill), s.TextAlign(s.Center), s.FontSize(m.Font(13)), s.FontWeight(500), s.TextColor(p.muted), s.Padding(14, 16))
				// TODO(mygo 1.0): conversationActionDivider no longer takes a context: give the key to the element it makes with .Key
				m.conversationActionDivider()
				thread := m.Viewer.Current()
				version := m.State.WaitingVersions[appmodel.DesktopUnreadKey(thread)]
				if m.Open != 0 && thread.ID == m.Open && version > 0 {
					// TODO(mygo 1.0): conversationAction no longer takes a context: give the key to the element it makes with .Key
					clear := m.conversationAction(tr("Clear waiting status"), !m.Connected)
					clear.OnClick(func() {
						defer m.Refresh()
						m.ConversationMenu = false
						request := m.ThreadRequest("dismiss-waiting", thread.ID)
						request.WaitingVersion = version
						m.sendPhoneAction(request)
					})
					// TODO(mygo 1.0): conversationActionDivider no longer takes a context: give the key to the element it makes with .Key
					m.conversationActionDivider()
				}
				// TODO(mygo 1.0): conversationAction no longer takes a context: give the key to the element it makes with .Key
				files := m.conversationAction(tr("Project files"), !m.Connected || m.conversationMenuProject == "")
				files.OnClick(func() {
					defer m.Refresh()
					m.ConversationMenu = false
					m.openProjectFiles(m.conversationMenuProject)
				})
				// TODO(mygo 1.0): conversationActionDivider no longer takes a context: give the key to the element it makes with .Key
				m.conversationActionDivider()
				// TODO(mygo 1.0): conversationAction no longer takes a context: give the key to the element it makes with .Key
				m.conversationAction(tr("Git"), !m.Connected || m.conversationMenuProject == "").OnClick(func() {
					defer m.Refresh()
					m.ConversationMenu = false
					m.openProjectGit(m.conversationMenuProject)
				})
				// TODO(mygo 1.0): conversationActionDivider no longer takes a context: give the key to the element it makes with .Key
				m.conversationActionDivider()
				// TODO(mygo 1.0): conversationAction no longer takes a context: give the key to the element it makes with .Key
				m.conversationAction(tr("Web services"), !m.Connected).OnClick(func() {
					defer m.Refresh()
					m.ConversationMenu = false
					m.OpenWebServices(m.conversationMenuProject)
				})
				// TODO(mygo 1.0): conversationActionDivider no longer takes a context: give the key to the element it makes with .Key
				m.conversationActionDivider()
				// TODO(mygo 1.0): conversationAction no longer takes a context: give the key to the element it makes with .Key
				m.conversationAction(tr("Remote desktop"), !m.Connected || m.DesktopRequest != "").OnClick(func() {
					defer m.Refresh()
					m.ConversationMenu = false
					m.openRemoteDesktop()
				})
				if m.Open != 0 {
					// TODO(mygo 1.0): conversationActionDivider no longer takes a context: give the key to the element it makes with .Key
					m.conversationActionDivider()
					// TODO(mygo 1.0): this handler changes m.WebDetails, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					// TODO(mygo 1.0): conversationAction no longer takes a context: give the key to the element it makes with .Key
					m.conversationAction(tr("Background tasks"), !m.Connected).OnClick(func() {
						defer m.Refresh()
						m.ConversationMenu = false
						m.OpenWebServices(m.conversationMenuProject)
						m.WebDetails = true
					})
				}
			})
		})
		// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
		// TODO(mygo 1.0): .Background(m.settingsSurface()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		cancel := m.phoneButton().Style(s.Width(s.Fill), s.MinHeight(58), s.NoShrink(true), s.Padding(14, 16), s.Radius(14), s.Background(m.settingsSurface()), s.Justify(s.Center)).Label(tr("Cancel"))
		cancel.Children(func() {
			// TODO(mygo 1.0): .FontSize(m.Font(20)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(p.link) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(tr("Cancel")).Style(s.FontSize(m.Font(20)), s.FontWeight(600), s.TextColor(p.link), s.MinWidth(0), s.TextAlign(s.Center))
		})
		// TODO(mygo 1.0): this handler changes m.ConversationMenu, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		cancel.OnClick(func() {
			defer m.Refresh()
			m.ConversationMenu = false
		})
	})
}

func (m *App) conversationAction(label string, disabled bool) ui.Element {
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	button := m.phoneButtonBase().Style(s.Width(s.Fill), s.MinHeight(58), s.NoShrink(true), s.Padding(14, 16), s.Radius(0), s.Justify(s.Center)).Label(label).Disabled(disabled).Style(widgets.HoverColors)
	color := m.Pal.link
	// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
	if disabled {
		color = m.Pal.muted
	} else {
		button.Style(s.Pressed(s.Background(m.Pal.line)))
	}
	button.Children(func() {
		// TODO(mygo 1.0): .FontSize(m.Font(20)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(label).Style(s.Grow(1), s.MinWidth(0), s.FontSize(m.Font(20)), s.TextColor(color), s.TextAlign(s.Center))
	})
	return button
}

func (m *App) conversationActionDivider() {
	m.hairline()
}
