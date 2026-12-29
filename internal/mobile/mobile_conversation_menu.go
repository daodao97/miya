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
		ui.ScrollView().Key("actions-list").Style(s.Width(s.Fill), s.MinHeight(0), s.Shrink(1), s.Radius(mobileRadiusCard), s.Background(m.groupedSurface())).Children(func() {
			ui.Column().Style(s.Width(s.Fill)).Children(func() {
				ui.Text(tr("Conversation actions")).Style(s.Width(s.Fill), s.TextAlign(s.Center), s.FontSize(m.Font(13)), s.FontWeight(500), s.TextColor(p.muted), s.Padding(14, 16))
				m.conversationActionDivider()
				ui.Dynamic(func() {
					m.revision().Get()
					thread := m.Viewer.Current()
					if t, ok := m.canTrackCurrentThread(); ok {
						label := tr("Hand off to Miya")
						if m.State.Collaboration.TrackedID(m.State.ReferenceSource, t) != "" {
							label = tr("Update follow-through")
						}
						track := m.conversationAction(label, false)
						track.OnClick(func() {
							defer m.Refresh()
							m.ConversationMenu = false
							m.openTrackThreadMobile(t)
						})
						m.conversationActionDivider()
					}
					version := m.State.WaitingVersions[appmodel.DesktopUnreadKey(thread)]
					if m.Open != 0 && thread.ID == m.Open && version > 0 {
						clear := m.conversationAction(tr("Clear waiting status"), !m.Connected)
						clear.OnClick(func() {
							defer m.Refresh()
							m.ConversationMenu = false
							request := m.ThreadRequest("dismiss-waiting", thread.ID)
							request.WaitingVersion = version
							m.sendPhoneAction(request)
						})
						m.conversationActionDivider()
					}
				})
				files := m.conversationAction(tr("Project files"), !m.Connected || m.conversationMenuProject == "")
				files.OnClick(func() {
					defer m.Refresh()
					m.ConversationMenu = false
					m.openProjectFiles(m.conversationMenuProject)
				})
				m.conversationActionDivider()
				m.conversationAction(tr("Git"), !m.Connected || m.conversationMenuProject == "").OnClick(func() {
					defer m.Refresh()
					m.ConversationMenu = false
					m.openProjectGit(m.conversationMenuProject)
				})
				m.conversationActionDivider()
				m.conversationAction(tr("Web services"), !m.Connected).OnClick(func() {
					defer m.Refresh()
					m.ConversationMenu = false
					m.OpenWebServices(m.conversationMenuProject)
				})
				m.conversationActionDivider()
				m.conversationAction(tr("Remote desktop"), !m.Connected || m.DesktopRequest != "").OnClick(func() {
					defer m.Refresh()
					m.ConversationMenu = false
					m.openRemoteDesktop()
				})
				if m.Open != 0 {
					m.conversationActionDivider()
					m.conversationAction(tr("Background tasks"), !m.Connected).OnClick(func() {
						defer m.Refresh()
						m.ConversationMenu = false
						m.OpenWebServices(m.conversationMenuProject)
						m.WebDetails = true
					})
				}
			})
		})
		cancel := m.phoneButton().Style(s.Width(s.Fill), s.MinHeight(58), s.NoShrink(true), s.Padding(14, 16), s.Radius(14), s.Background(m.settingsSurface()), s.Justify(s.Center)).Label(tr("Cancel"))
		cancel.Children(func() {
			ui.Text(tr("Cancel")).Style(s.FontSize(m.Font(20)), s.FontWeight(600), s.TextColor(widgets.LinkInk), s.MinWidth(0), s.TextAlign(s.Center))
		})
		cancel.OnClick(func() {
			defer m.Refresh()
			m.ConversationMenu = false
		})
	})
}

func (m *App) conversationAction(label string, disabled bool) ui.Element {
	button := m.phoneButtonBase().Style(s.Width(s.Fill), s.MinHeight(58), s.NoShrink(true), s.Padding(14, 16), s.Radius(0), s.Justify(s.Center)).Label(label).Disabled(disabled).Style(widgets.HoverColors)
	color := widgets.LinkInk
	if disabled {
		color = m.Pal.muted
	} else {
		button.Style(s.Pressed(s.Background(m.Pal.line)))
	}
	button.Children(func() {
		ui.Text(label).Style(s.Grow(1), s.MinWidth(0), s.FontSize(m.Font(20)), s.TextColor(color), s.TextAlign(s.Center))
	})
	return button
}

func (m *App) conversationActionDivider() {
	m.hairline()
}
