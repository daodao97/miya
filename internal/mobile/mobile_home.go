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
	return m.Pal.Bg
}

func (m *App) homeAccent() ui.Color {
	return m.Pal.ink
}

// Navigation actions keep a full touch target with unified iOS bar chrome.
func (m *App) homeAction(c *ui.Context, key, label, glyph string) ui.Element {
	return m.navAction(c, key, label, glyph)
}

func (m *App) conversationActions(c *ui.Context, button ui.Element, project string) {
	if button.Clicked() {
		c.Blur()
		m.ConversationMenu = true
		m.conversationMenuProject = project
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
				m.drawProjectIcon(c.Key("project-icon"), project)
				ui.Text(c, project.Name).FontSize(m.Font(15)).FontWeight(500).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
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
		// Its conversations open down from the project and close back up,
		// indented slightly to express the iOS/macOS outline hierarchy.
		ui.Column(c.Key("threads")).FillWidth().Padding(0, 0, 0, 14).Transition(widgets.Disclosure).Children(func() {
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

type homeActivityItem struct {
	thread model.Thread
	kind   string
	status string
}

// homeActivityCards surfaces conversations needing attention (approvals, live
// runs, and unread completions) directly on the phone's home screen so users
// checking in away from their desk do not have to hunt through the drawer.
func (m *App) homeActivityCards(c *ui.Context, waiting, running, completed []model.Thread) {
	const maxHomeItems = 4
	items := make([]homeActivityItem, 0, maxHomeItems)
	appendItems := func(list []model.Thread, kind, status string) {
		for _, t := range list {
			if len(items) >= maxHomeItems {
				return
			}
			items = append(items, homeActivityItem{thread: t, kind: kind, status: status})
		}
	}
	appendItems(waiting, "waiting", tr("Waiting for you"))
	appendItems(running, "running", tr("In progress"))
	appendItems(completed, "completed", tr("Completed"))
	if len(items) == 0 {
		return
	}
	p := m.Pal
	ui.Column(c).FillWidth().MaxWidth(480).Margin(14, 0, 0, 0).Gap(8).Transition(widgets.Reveal).Children(func() {
		ui.Column(c.Key("card")).FillWidth().Background(m.groupedSurface()).Border(0.5, m.composerEdge()).Radius(mobileRadiusCard).Clip().Children(func() {
			for i, item := range items {
				if i > 0 {
					m.insetSeparator(c.Key(fmt.Sprintf("sep-%d", i)))
				}
				thread := item.thread
				title := msgfmt.NativeText(textutil.FirstNonEmpty(thread.Title, tr("Untitled conversation")))
				row := m.phoneButtonBase(c.Key(thread.ID)).FillWidth().MinHeight(56).Padding(10, 14).Gap(10).Radius(0).Background(ui.Transparent).Label(title).Transition(widgets.HoverColors)
				if row.Pressed() {
					row.Background(p.line)
				}
				row.Children(func() {
					widgets.AgentIcon(c, model.ThreadAgent(thread), 20)
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, title).FontSize(m.Font(15)).FontWeight(500).TextColor(p.ink).SingleLine().Ellipsis("…")
						ui.Text(c, item.status).FontSize(m.Font(12)).TextColor(p.muted).SingleLine().Ellipsis("…")
					})
					ui.Row(c.Key("trailing")).Shrink(0).Gap(6).AlignItems(ui.Center).Children(func() {
						switch item.kind {
						case "waiting":
							widgets.SidebarWaitingDot(c.Key("waiting"), m.Dark, title)
						case "running":
							ui.Spinner(c.Key("running")).Size(15, 15).Label(tr("Working…"))
						case "completed":
							widgets.SidebarUnreadDot(c.Key("unread"), m.Dark, title)
						}
						widgets.Icon(c, "chevron-right", 14, p.muted)
					})
				})
				if row.Clicked() {
					m.OpenThread(thread)
				}
			}
		})
	})
}
