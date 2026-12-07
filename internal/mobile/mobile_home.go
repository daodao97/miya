package mobile

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

func (m *App) HomeBackground() s.Color {
	return m.Pal.Bg
}

func (m *App) homeAccent() s.Color {
	return m.Pal.ink
}

// Navigation actions keep a full touch target with unified iOS bar chrome.
func (m *App) homeAction(key, label, glyph string) ui.Element {
	return m.navAction(key, label, glyph)
}

func (m *App) conversationActions(button ui.Element, project string) {
	c := ui.Current()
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

func (m *App) drawerActivity() {
	waiting, running, completed := m.SidebarActivityThreads()
	if len(waiting)+len(running)+len(completed) == 0 {
		return
	}
	// Activity opens above the projects as a conversation starts waiting or
	// running, and closes as the last settles; its rows come and go.
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	ui.Column().Style(s.Width(s.Fill), s.Margin(0, 0, 16, 0)).Transition(widgets.Disclosure).Children(func() {
		widgets.SidebarActivity(waiting, running, completed, m.Font(13), 10, m.Pal.muted, m.drawerThread)
	})
}

func (m *App) drawerProject(project model.ProjectSnapshot) {
	c := ui.Current()
	p := m.Pal
	expanded := m.ExpandedProject == project.Path
	// A project slides as those above it open and close, as an outline
	// view's rows do.
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	ui.Column().Style(s.Width(s.Fill)).Transition(widgets.Follow).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): phoneButtonBase no longer takes a context: give the key to the element it makes with .Key
			row := m.phoneButtonBase().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(44), s.Padding(0, 10), s.Gap(10), s.Radius(10)).Role(ui.RoleDisclosure).Expanded(expanded).Label(tr("Project ") + project.Name).
				Transition(widgets.HoverColors)
			// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
			if row.Pressed() {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				row.Background(p.surface)
			}
			row.Children(func() {
				// TODO(mygo 1.0): drawProjectIcon no longer takes a context: give the key to the element it makes with .Key
				m.drawProjectIcon(project)
				// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(project.Name).Style(s.FontSize(m.Font(15)), s.FontWeight(500), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
				ui.Row().Key("status").Style(s.Width(16), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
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
						// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
						widgets.SidebarWaitingDot(c.Key("waiting"), m.Dark, project.Name)
					case running:
						ui.Spinner().Key("running").Style(s.Width(16), s.Height(16)).Label(tr("Project activity: ") + project.Name)
					case unread:
						widgets.SidebarUnreadDot(c.Key("unread"), m.Dark, project.Name)
					default:
						widgets.Turn(widgets.Icon(c.Key("chevron"), "chevron-right", 12, p.muted), expanded, 90)
					}
				})
			})
			row.OnClick(func() {
				m.ShowProject(project.Path)
			})
		})
		if !expanded {
			return
		}
		// Its conversations open down from the project and close back up,
		// indented slightly to express the iOS/macOS outline hierarchy.
		ui.Column().Key("threads").Style(s.Width(s.Fill), s.Padding(0, 0, 0, 14)).Transition(widgets.Disclosure).Children(func() {
			if len(project.Threads) == 0 {
				// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("No conversations yet")).Style(s.Padding(8, 10), s.FontSize(m.Font(14)), s.TextColor(p.muted))
			}
			// Settled automation runs wait behind one row, as on the desktop.
			threads, runs := msgfmt.SplitAutomationThreads(project.Threads, func(t model.Thread) bool {
				return t.ID == m.Open || t.Busy || m.completionUnread(t)
			})
			defer m.drawerAutomationRuns(project.Path, runs)
			more := m.ThreadListExpanded[project.Path]
			for _, thread := range msgfmt.DisplayedThreads(threads, more) {
				// TODO(mygo 1.0): drawerThread no longer takes a context: give the key to the element it makes with .Key
				m.drawerThread(thread)
			}
			if len(threads) > msgfmt.CollapsedThreadCount {
				label := tr("Expand")
				if more {
					label = tr("Collapse")
				}
				// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
				button := m.phoneButton().Style(s.Width(s.Fill), s.MinHeight(44), s.Padding(0, 10), s.Radius(10)).Role(ui.RoleDisclosure).Expanded(more).Label(label).Transition(widgets.Follow)
				button.Children(func() {
					// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(label).Style(s.FontSize(m.Font(15)), s.TextColor(p.muted))
				})
				// TODO(mygo 1.0): this handler changes m.ThreadListExpanded, m.ThreadListExpanded[project.Path], which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				button.OnClick(func() {
					if m.ThreadListExpanded == nil {
						m.ThreadListExpanded = map[string]bool{}
					}
					m.ThreadListExpanded[project.Path] = !more
				})
			}
		})
	})
}

// drawerAutomationRuns is the row that lists a project's settled automation
// runs on demand.
func (m *App) drawerAutomationRuns(project string, runs []model.Thread) {
	c := ui.Current()
	if len(runs) == 0 {
		return
	}
	p := m.Pal
	shown := m.AutomationRunsShown[project]
	label := fmt.Sprintf(tr("Automation runs (%d)"), len(runs))
	// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	button := m.phoneButton().Style(s.Width(s.Fill), s.MinHeight(44), s.Padding(0, 10), s.Gap(8), s.Radius(10)).Role(ui.RoleDisclosure).Expanded(shown).Label(label).Transition(widgets.Follow)
	button.Children(func() {
		widgets.Icon("clock", 16, p.muted)
		// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(label).Style(s.FontSize(m.Font(15)), s.TextColor(p.muted), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
		// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
		widgets.Turn(widgets.Icon(c.Key("chevron"), "chevron-right", 12, p.muted), shown, 90)
	})
	// TODO(mygo 1.0): this handler changes m.AutomationRunsShown, m.AutomationRunsShown[project], which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	button.OnClick(func() {
		if m.AutomationRunsShown == nil {
			m.AutomationRunsShown = map[string]bool{}
		}
		m.AutomationRunsShown[project] = !shown
	})
	if shown {
		for _, thread := range msgfmt.DisplayedThreads(runs, true) {
			// TODO(mygo 1.0): drawerThread no longer takes a context: give the key to the element it makes with .Key
			m.drawerThread(thread)
		}
	}
}

func (m *App) drawerThread(thread model.Thread) {
	c := ui.Current()
	p := m.Pal
	title := msgfmt.NativeText(textutil.FirstNonEmpty(thread.Title, tr("Untitled conversation")))
	// A table view's row: it grows in as a conversation starts, collapses
	// as one goes, slides as those above it change, and its fill shows the
	// touch and the open conversation, fading as they change.
	motion := widgets.RowMotion
	motion.Colors = true
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	row := m.phoneButtonBase().Style(s.Width(s.Fill), s.MinHeight(48), s.Padding(0, 10), s.Gap(10), s.Radius(10), s.Background(s.Transparent)).Label(title).Transition(motion)
	// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
	if thread.ID == m.Open || row.Pressed() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(p.surface)
	}
	row.Children(func() {
		widgets.AgentIcon(model.ThreadAgent(thread), 18)
		// TODO(mygo 1.0): .FontSize(m.Font(16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		label := ui.Text(title).Style(s.FontSize(m.Font(16)), s.FontWeight(400), s.Grow(1), s.MinWidth(0), s.Ellipsis("…"))
		if m.textScale > 1.3 {
			// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
			row.Padding(8, 10)
			// TODO(mygo 1.0): .MaxLines is an attribute now: put s.MaxLines(…) in the element's Style, given a signal or a function of the state
			label.MaxLines(3)
		} else {
			// TODO(mygo 1.0): .SingleLine is an attribute now: put s.SingleLine(…) in the element's Style, given a signal or a function of the state
			label.SingleLine()
		}
		ui.Row().Key("status").Style(s.Width(16), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case m.waitingForReply(thread):
				// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
				widgets.SidebarWaitingDot(c.Key("waiting"), m.Dark, title)
			case thread.Busy && !thread.Loading:
				ui.Spinner().Key("running").Style(s.Width(16), s.Height(16)).Label(tr("Working…"))
			case !thread.Busy && !thread.Loading && m.completionUnread(thread):
				widgets.SidebarUnreadDot(c.Key("unread"), m.Dark, title)
			}
		})
	})
	row.OnClick(func() {
		m.OpenThread(thread)
	})
}

type homeActivityItem struct {
	thread model.Thread
	kind   string
	status string
}

// homeActivityCards surfaces conversations needing attention (approvals, live
// runs, and unread completions) directly on the phone's home screen so users
// checking in away from their desk do not have to hunt through the drawer.
func (m *App) homeActivityCards(waiting, running, completed []model.Thread) {
	c := ui.Current()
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
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	ui.Column().Style(s.Width(s.Fill), s.MaxWidth(480), s.Margin(14, 0, 0, 0), s.Gap(8)).Transition(widgets.Reveal).Children(func() {
		// TODO(mygo 1.0): .Background(m.groupedSurface()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Border(m.composerEdge()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(…), s.BorderColor(…), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Key("card").Style(s.Width(s.Fill), s.Background(m.groupedSurface()), s.BorderWidth(0.5), s.BorderColor(m.composerEdge()), s.Radius(mobileRadiusCard), s.Overflow(s.Clip)).Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for i, item := range items {
				if i > 0 {
					// TODO(mygo 1.0): insetSeparator no longer takes a context: give the key to the element it makes with .Key
					m.insetSeparator()
				}
				thread := item.thread
				title := msgfmt.NativeText(textutil.FirstNonEmpty(thread.Title, tr("Untitled conversation")))
				// TODO(mygo 1.0): phoneButtonBase no longer takes a context: give the key to the element it makes with .Key
				row := m.phoneButtonBase().Style(s.Width(s.Fill), s.MinHeight(56), s.Padding(10, 14), s.Gap(10), s.Radius(0), s.Background(s.Transparent)).Label(title).Transition(widgets.HoverColors)
				// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
				if row.Pressed() {
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					row.Background(p.line)
				}
				row.Children(func() {
					widgets.AgentIcon(model.ThreadAgent(thread), 20)
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .TextColor(p.ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(title).Style(s.FontSize(m.Font(15)), s.FontWeight(500), s.TextColor(p.ink), s.SingleLine(true), s.Ellipsis("…"))
						// TODO(mygo 1.0): .FontSize(m.Font(12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(item.status).Style(s.FontSize(m.Font(12)), s.TextColor(p.muted), s.SingleLine(true), s.Ellipsis("…"))
					})
					ui.Row().Key("trailing").Style(s.NoShrink(true), s.Gap(6), s.Align(s.Center)).Children(func() {
						switch item.kind {
						case "waiting":
							// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
							widgets.SidebarWaitingDot(c.Key("waiting"), m.Dark, title)
						case "running":
							ui.Spinner().Key("running").Style(s.Width(15), s.Height(15)).Label(tr("Working…"))
						case "completed":
							widgets.SidebarUnreadDot(c.Key("unread"), m.Dark, title)
						}
						widgets.Icon("chevron-right", 14, p.muted)
					})
				})
				row.OnClick(func() {
					m.OpenThread(thread)
				})
			}
		})
	})
}
