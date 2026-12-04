package mobile

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

func (m *App) HomeBackground() ui.Color {
	if m.Dark {
		return ui.Hex("#0c0c0d")
	}
	return ui.Hex("#f6f6f4")
}

func (m *App) homeAccent() ui.Color {
	if m.Dark {
		return ui.Hex("#f2f2f2")
	}
	return ui.Hex("#1a1a1a")
}

// Navigation actions keep a full touch target without a filled button disc.
func (m *App) homeAction(c *ui.Context, key, label, glyph string) ui.Element {
	// The fill shows the touch, fading as it comes and goes.
	b := m.phoneButtonBase(c.Key(key)).Size(44, 44).Padding(0).Radius(12).Background(ui.Transparent).Justify(ui.Center).Label(label).Transition(widgets.HoverColors)
	if b.Pressed() && !b.IsDisabled() {
		b.Background(m.Pal.surface)
	}
	b.Children(func() { widgets.Icon(c, glyph, 23, m.homeAccent()) })
	return b
}

func (m *App) conversationActions(c *ui.Context, button ui.Element, project, agent string) {
	if button.Clicked() {
		c.Blur()
		m.ConversationMenu = true
		m.conversationMenuProject, m.conversationMenuAgent = project, agent
	}
}

// startConversation selects a workspace and returns to the same new-conversation
// page used at launch, just as the desktop's New thread action does.
func (m *App) StartConversation(project, agent string) {
	if project == "" {
		project = m.selectedProject().Path
	}
	m.Home()
	m.Menu = false
	m.DrawerSearch, m.DrawerQuery = false, ""
	m.Selected, m.NewAgent, m.Title = project, agent, ""
	if project != "" {
		m.ExpandedProject, m.projectsExpanded = project, true
	}
}

func (m *App) SidebarActivityThreads() (waiting, running, completed []model.Thread) {
	return msgfmt.SidebarActivityThreads(m.allPhoneProjects(), m.waitingForReply, m.completionUnread)
}

func (m *App) waitingForReply(thread model.Thread) bool {
	if thread.Loading {
		return false
	}
	if m.State.Waiting != nil {
		return appmodel.Waiting(m.State.Waiting).Has(thread)
	}
	if thread.ServerID == "" {
		return false
	}
	// Older desktops send open requests without a waiting list.
	for _, approval := range m.State.Approvals {
		if approval.ThreadID == thread.ServerID && approval.Method != "miya/review" {
			return true
		}
	}
	return false
}

func (m *App) completionUnread(thread model.Thread) bool {
	if m.State.CompletionUnread != nil {
		return m.State.CompletionUnread[appmodel.DesktopUnreadKey(thread)] > 0
	}
	_, unread := m.unreadFor(thread)
	return unread
}

func (m *App) drawerActivity(c *ui.Context) {
	waiting, running, completed := m.SidebarActivityThreads()
	if len(waiting)+len(running)+len(completed) == 0 {
		return
	}
	// Activity opens above the projects as a conversation starts waiting or
	// running, and closes as the last settles; its rows come and go.
	ui.Column(c).FillWidth().Margin(0, 0, 16, 0).Transition(widgets.Disclosure).Children(func() {
		widgets.SidebarActivity(c, waiting, running, completed, m.Font(13), 10, m.Pal.muted, m.drawerThread)
	})
}

func (m *App) drawerProject(c *ui.Context, project model.ProjectSnapshot) {
	p := m.Pal
	expanded := m.ExpandedProject == project.Path
	// A project slides as those above it open and close, as an outline
	// view's rows do.
	ui.Column(c).FillWidth().Transition(widgets.Follow).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			row := m.phoneButtonBase(c.Key("open")).Grow(1).MinWidth(0).MinHeight(44).Padding(0, 10).Gap(10).Radius(10).Role(ui.RoleDisclosure).Expanded(expanded).Label(tr("Project ") + project.Name).
				Transition(widgets.HoverColors)
			if row.Pressed() {
				row.Background(p.surface)
			}
			row.Children(func() {
				widgets.Icon(c, "folder", 18, p.muted)
				ui.Text(c, project.Name).FontSize(m.Font(15)).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
				ui.Row(c.Key("status")).Width(16).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					var waiting, running, unread bool
					if !expanded {
						for _, thread := range project.Threads {
							waiting = waiting || m.waitingForReply(thread)
							running = running || thread.Busy && !thread.Loading
							unread = unread || !thread.Busy && !thread.Loading && m.completionUnread(thread)
						}
					}
					switch {
					case waiting:
						widgets.SidebarWaitingDot(c.Key("waiting"), m.Dark, project.Name)
					case running:
						ui.Spinner(c.Key("running")).Size(16, 16).Label(tr("Project activity: ") + project.Name)
					case unread:
						widgets.SidebarUnreadDot(c.Key("unread"), m.Dark, project.Name)
					default:
						widgets.Turn(widgets.Icon(c.Key("chevron"), "chevron-right", 12, p.muted), expanded, 90)
					}
				})
			})
			if row.Clicked() {
				m.ShowProject(project.Path)
			}
		})
		if !expanded {
			return
		}
		// Its conversations open down from the project and close back up.
		ui.Column(c.Key("threads")).FillWidth().Transition(widgets.Disclosure).Children(func() {
			if len(project.Threads) == 0 {
				ui.Text(c, tr("No conversations yet")).Padding(8, 10).FontSize(m.Font(14)).TextColor(p.muted)
			}
			// Settled automation runs wait behind one row, as on the desktop.
			threads, runs := msgfmt.SplitAutomationThreads(project.Threads, func(t model.Thread) bool {
				return t.ID == m.Open || t.Busy || m.completionUnread(t)
			})
			defer m.drawerAutomationRuns(c, project.Path, runs)
			more := m.ThreadListExpanded[project.Path]
			for _, thread := range msgfmt.DisplayedThreads(threads, more) {
				m.drawerThread(c.Key(thread.ID), thread)
			}
			if len(threads) > msgfmt.CollapsedThreadCount {
				label := tr("Expand")
				if more {
					label = tr("Collapse")
				}
				button := m.phoneButton(c.Key("more-threads")).FillWidth().MinHeight(44).Padding(0, 10).Radius(10).Role(ui.RoleDisclosure).Expanded(more).Label(label).Transition(widgets.Follow)
				button.Children(func() { ui.Text(c, label).FontSize(m.Font(15)).TextColor(p.muted) })
				if button.Clicked() {
					if m.ThreadListExpanded == nil {
						m.ThreadListExpanded = map[string]bool{}
					}
					m.ThreadListExpanded[project.Path] = !more
				}
			}
		})
	})
}

// drawerAutomationRuns is the row that lists a project's settled automation
// runs on demand.
func (m *App) drawerAutomationRuns(c *ui.Context, project string, runs []model.Thread) {
	if len(runs) == 0 {
		return
	}
	p := m.Pal
	shown := m.AutomationRunsShown[project]
	label := fmt.Sprintf(tr("Automation runs (%d)"), len(runs))
	button := m.phoneButton(c.Key("automation-runs")).FillWidth().MinHeight(44).Padding(0, 10).Gap(8).Radius(10).Role(ui.RoleDisclosure).Expanded(shown).Label(label).Transition(widgets.Follow)
	button.Children(func() {
		widgets.Icon(c, "clock", 16, p.muted)
		ui.Text(c, label).FontSize(m.Font(15)).TextColor(p.muted).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
		widgets.Turn(widgets.Icon(c.Key("chevron"), "chevron-right", 12, p.muted), shown, 90)
	})
	if button.Clicked() {
		if m.AutomationRunsShown == nil {
			m.AutomationRunsShown = map[string]bool{}
		}
		m.AutomationRunsShown[project] = !shown
	}
	if shown {
		for _, thread := range msgfmt.DisplayedThreads(runs, true) {
			m.drawerThread(c.Key(thread.ID), thread)
		}
	}
}

func (m *App) drawerThread(c *ui.Context, thread model.Thread) {
	p := m.Pal
	title := msgfmt.NativeText(textutil.FirstNonEmpty(thread.Title, tr("Untitled conversation")))
	// A table view's row: it grows in as a conversation starts, collapses
	// as one goes, slides as those above it change, and its fill shows the
	// touch and the open conversation, fading as they change.
	motion := widgets.RowMotion
	motion.Colors = true
	row := m.phoneButtonBase(c).FillWidth().MinHeight(48).Padding(0, 10).Gap(10).Radius(10).Background(ui.Transparent).Label(title).Transition(motion)
	if thread.ID == m.Open || row.Pressed() {
		row.Background(p.surface)
	}
	row.Children(func() {
		widgets.AgentIcon(c, model.ThreadAgent(thread), 18)
		label := ui.Text(c, title).FontSize(m.Font(16)).FontWeight(400).Grow(1).MinWidth(0).Ellipsis("…")
		if m.textScale > 1.3 {
			row.Padding(8, 10)
			label.MaxLines(3)
		} else {
			label.SingleLine()
		}
		ui.Row(c.Key("status")).Width(16).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			switch {
			case m.waitingForReply(thread):
				widgets.SidebarWaitingDot(c.Key("waiting"), m.Dark, title)
			case thread.Busy && !thread.Loading:
				ui.Spinner(c.Key("running")).Size(16, 16).Label(tr("Working…"))
			case !thread.Busy && !thread.Loading && m.completionUnread(thread):
				widgets.SidebarUnreadDot(c.Key("unread"), m.Dark, title)
			}
		})
	})
	if row.Clicked() {
		m.OpenThread(thread)
	}
}
