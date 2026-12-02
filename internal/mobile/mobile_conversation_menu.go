package mobile

import (
	"miya/internal/appmodel"
	"miya/internal/textutil"
	"miya/internal/widgets"

	"github.com/egoist/mygo/ui"
)

// conversationActionsSheet is an iOS action sheet: it rises from below the
// screen by its own height on the sheet's spring, over a backdrop dimming
// with it, and goes back down the same way once dismissed.
func (m *App) conversationActionsSheet(c *ui.Context) {
	target := float32(0)
	if m.ConversationMenu {
		target = 1
	}
	shown := c.Root().AnimateTo("conversation-actions", target, widgets.SpringSheet)
	visible := m.ConversationMenu || shown > 0.001
	p, safe := m.Pal, safeAreaOf(c)
	root := c.Root().Bounds()
	height := max(float32(0), root.H-safe.Top-safe.Bottom-20)
	ui.DialogBase(c.Key("conversation-actions"), &visible, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.35*max(0, min(shown, 1)))).AlignItems(ui.Center).Justify(ui.End).
			Padding(safe.Top+12, safe.Right+12, safe.Bottom+8, safe.Left+12)
		// Hidden, the sheet sits just below the screen's bottom: its own
		// height and the room under it, as the last frame laid it out. It
		// has no size yet as it first opens; the screen's height hides it.
		hidden := root.H
		if h := panel.Bounds().H; h > 0 {
			hidden = h + safe.Bottom + 8
		}
		panel.Column().FillWidth().MaxWidth(520).MaxHeight(height).MinHeight(0).Gap(8).Translate(0, hidden*(1-shown)).Disabled(!m.ConversationMenu).Label(tr("Conversation actions"))
		// Keep Cancel visible while long actions scroll within the safe area.
		ui.Scroll(c.Key("actions-list")).FillWidth().MinHeight(0).Shrink(1).Radius(14).Clip().Background(m.settingsSurface()).Children(func() {
			ui.Column(c).FillWidth().Children(func() {
				ui.Text(c, tr("Conversation actions")).FillWidth().Wrap().TextAlign(ui.Center).FontSize(m.Font(13)).TextColor(p.muted).Padding(16)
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
				// The composer's panel chooses the model and the permission
				// mode in place; all of the settings are here.
				if m.conversationAction(c.Key("settings"), tr("Conversation settings"), false).Clicked() {
					m.ConversationMenu = false
					m.openOptions(textutil.FirstNonEmpty(m.conversationMenuAgent, m.composerAgent()))
				}
				m.conversationActionDivider(c.Key("settings-divider"))
				files := m.conversationAction(c.Key("files"), tr("Project files"), !m.Connected || m.conversationMenuProject == "")
				if files.Clicked() {
					m.ConversationMenu = false
					m.openProjectFiles(m.conversationMenuProject)
				}
				m.conversationActionDivider(c.Key("files-divider"))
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
				m.conversationActionDivider(c.Key("new-divider"))
				newThread := m.conversationAction(c.Key("new"), tr("New conversation"), m.conversationMenuProject == "")
				if newThread.Clicked() {
					m.ConversationMenu = false
					m.StartConversation(m.conversationMenuProject, m.conversationMenuAgent)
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
	if !visible {
		m.ConversationMenu = false
	}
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
	ui.Box(c).FillWidth().Height(1).Background(m.Pal.line)
}
