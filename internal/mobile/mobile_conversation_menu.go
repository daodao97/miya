package mobile

import (
	"miya/internal/appmodel"
	"miya/internal/widgets"

	"github.com/egoist/mygo/ui"
)

func (m *App) conversationActionsSheet(c *ui.Context) {
	p := m.Pal
	m.mobileBottomSheet(c, "conversation-actions", &m.ConversationMenu, tr("Conversation actions"), func(panel ui.Element) {
		panel.Gap(8)
		// Keep Cancel visible while long actions scroll within the safe area.
		ui.Scroll(c.Key("actions-list")).FillWidth().MinHeight(0).Shrink(1).Radius(mobileRadiusCard).Clip().Background(m.groupedSurface()).Children(func() {
			ui.Column(c).FillWidth().Children(func() {
				ui.Text(c, tr("Conversation actions")).FillWidth().Wrap().TextAlign(ui.Center).FontSize(m.Font(13)).FontWeight(500).TextColor(p.muted).Padding(14, 16)
				m.conversationActionDivider(c.Key("title-divider"))
				thread := m.Viewer.Current()
				version := m.State.WaitingVersions[appmodel.DesktopUnreadKey(thread)]
				if m.Open != 0 && thread.ID == m.Open && version > 0 {
					clear := m.conversationAction(c.Key("clear-waiting"), tr("Clear waiting status"), !m.Connected)
					if clear.Clicked() {
						m.ConversationMenu = false
						request := m.ThreadRequest("dismiss-waiting", thread.ID)
						request.WaitingVersion = version
						m.sendPhoneAction(request)
					}
					m.conversationActionDivider(c.Key("clear-waiting-divider"))
				}
				files := m.conversationAction(c.Key("files"), tr("Project files"), !m.Connected || m.conversationMenuProject == "")
				if files.Clicked() {
					m.ConversationMenu = false
					m.openProjectFiles(m.conversationMenuProject)
				}
				m.conversationActionDivider(c.Key("files-divider"))
				if m.conversationAction(c.Key("git"), tr("Git"), !m.Connected || m.conversationMenuProject == "").Clicked() {
					m.ConversationMenu = false
					m.openProjectGit(m.conversationMenuProject)
				}
				m.conversationActionDivider(c.Key("git-divider"))
				if m.conversationAction(c.Key("web"), tr("Web services"), !m.Connected).Clicked() {
					m.ConversationMenu = false
					m.OpenWebServices(m.conversationMenuProject)
				}
				m.conversationActionDivider(c.Key("web-divider"))
				if m.conversationAction(c.Key("desktop-control"), tr("Remote desktop"), !m.Connected || m.DesktopRequest != "").Clicked() {
					m.ConversationMenu = false
					m.openRemoteDesktop()
				}
				if m.Open != 0 {
					m.conversationActionDivider(c.Key("desktop-divider"))
					if m.conversationAction(c.Key("runtime"), tr("Background tasks"), !m.Connected).Clicked() {
						m.ConversationMenu = false
						m.OpenWebServices(m.conversationMenuProject)
						m.WebDetails = true
					}
				}
			})
		})
		cancel := m.phoneButton(c.Key("cancel")).FillWidth().MinHeight(58).Shrink(0).Padding(14, 16).Radius(14).Background(m.settingsSurface()).Justify(ui.Center).Label(tr("Cancel"))
		cancel.Children(func() {
			ui.Text(c, tr("Cancel")).FontSize(m.Font(20)).FontWeight(600).TextColor(p.link).MinWidth(0).Wrap().TextAlign(ui.Center)
		})
		if cancel.Clicked() {
			m.ConversationMenu = false
		}
	})
}

func (m *App) conversationAction(c *ui.Context, label string, disabled bool) ui.Element {
	button := m.phoneButtonBase(c).FillWidth().MinHeight(58).Shrink(0).Padding(14, 16).Radius(0).Justify(ui.Center).Label(label).Disabled(disabled).Transition(widgets.HoverColors)
	color := m.Pal.link
	if disabled {
		color = m.Pal.muted
	} else if button.Pressed() {
		button.Background(m.Pal.line)
	}
	button.Children(func() {
		ui.Text(c, label).Grow(1).MinWidth(0).FontSize(m.Font(20)).TextColor(color).Wrap().TextAlign(ui.Center)
	})
	return button
}

func (m *App) conversationActionDivider(c *ui.Context) {
	m.hairline(c)
}
