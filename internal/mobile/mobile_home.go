package mobile

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	mobileui "github.com/egoist/mygo/ui/mobile"

	"miya/internal/agentui"
	"miya/internal/appmodel"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	chattext "miya/internal/chat/text"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

func (m *App) HomeBackground() s.Color {
	return m.Pal.Bg
}

func (m *App) conversationActions(button ui.Element, project string) {
	c := ui.Current()
	button.OnClick(func() {
		defer m.Refresh()
		c.Blur()
		m.ConversationMenu = true
		m.conversationMenuProject = project
	})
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
	m.Selected, m.NewAgent, m.NewProfileID, m.Title = project, agent, "", ""
	if agent != "" {
		m.clearSelectedPairedAgent()
	}
	if project != "" {
		m.ExpandedProject, m.projectsExpanded = project, true
	}
}

func (m *App) SidebarActivityThreads() (waiting, running, completed []model.Thread) {
	return msgfmt.SidebarActivityThreads(m.State.Projects, m.waitingForReply, m.completionUnread)
}

func (m *App) SidebarRecentThreads() []model.Thread {
	return msgfmt.SidebarRecentThreads(m.State.Projects, m.waitingForReply, m.completionUnread)
}

func (m *App) allWaitingThreads() []model.Thread {
	waiting, _, _ := msgfmt.SidebarActivityThreads(m.allPhoneProjects(), m.waitingForReply, m.completionUnread)
	return waiting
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
	type activity struct {
		waiting, running, completed []model.Thread
	}
	groups := ui.NewMemoFunc(func() activity {
		m.revision().Get()
		waiting, running, completed := m.SidebarActivityThreads()
		return activity{waiting, running, completed}
	}, nil)
	ui.Show(func() bool {
		a := groups.Get()
		return len(a.waiting)+len(a.running)+len(a.completed) > 0
	}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Margin(0, 0, 4, 0), widgets.Disclosure).Children(func() {
			widgets.SidebarActivity(func() ([]model.Thread, []model.Thread, []model.Thread) {
				a := groups.Get()
				return a.waiting, a.running, a.completed
			}, m.Font(13), 10, m.Pal.muted, func(th func() model.Thread) { m.renderDrawerThread(th, drawerRowActivity) })
		})
	})
}

func (m *App) drawerRecent() {
	p := m.Pal
	recent := ui.NewMemoFunc(func() []model.Thread {
		m.revision().Get()
		return m.SidebarRecentThreads()
	}, nil)
	expanded := func() bool {
		m.revision().Get()
		return !m.RecentCollapsed
	}
	ui.Show(func() bool { return len(recent.Get()) > 0 }, func() {
		ui.Column().Key("drawer-recent").Style(s.Width(s.Fill), s.Margin(0, 0, 4, 0), widgets.Disclosure).Children(func() {
			toggle := m.phoneButtonBase().Key("recent-toggle").
				Role(ui.RoleDisclosure).Expanded(expanded).Label(tr("Recent")).
				Style(s.Width(s.Fill), s.MinHeight(44), s.Padding(0, 10), s.Gap(8), s.Radius(10), widgets.HoverColors, s.Pressed(s.Background(p.surface)))
			toggle.Children(func() {
				ui.Text(tr("Recent")).Style(s.FontSize(m.Font(13)), s.FontWeight(500), s.TextColor(p.muted), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
				ui.Row().Key("chevron-slot").Style(s.Width(16), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					widgets.Turn(widgets.Icon("chevron-right", 12, p.muted).Key("chevron"), expanded, 90)
				})
			})
			toggle.OnClick(func() {
				m.RecentCollapsed = !m.RecentCollapsed
				m.Refresh()
			})
			widgets.SidebarRecentList(expanded, recent.Get, 0, func(th func() model.Thread) { m.renderDrawerThread(th, drawerRowRecent) })
		})
	})
}

func (m *App) drawerProject(project *ui.Store[model.ProjectSnapshot]) {
	p := m.Pal
	path := project.Peek().Path
	name := project.Select(func(p *model.ProjectSnapshot) string { return p.Name })
	expanded := func() bool {
		m.revision().Get()
		return m.ExpandedProject == path
	}
	// The threads' disclosure animates the height that pushes other projects.
	ui.Column().Style(s.Width(s.Fill)).Children(func() {
		row := m.phoneButtonBase().Style(s.Width(s.Fill), s.MinWidth(0), s.MinHeight(44), s.Padding(0, 10), s.Gap(10), s.Radius(10), widgets.HoverColors, s.Pressed(s.Background(p.surface))).
			Role(ui.RoleDisclosure).Expanded(expanded).Label(func() string { return tr("Project ") + name.Get() })
		row.Children(func() {
			m.drawProjectIconFrom(project.Get)
			ui.Text(name).Style(s.FontSize(m.Font(15)), s.FontWeight(500), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
			ui.Show(func() bool { return project.Get().Pinned }, func() {
				widgets.Icon("pin", 13, p.muted)
			})
			ui.Row().Key("status").Style(s.Width(16), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.DynamicOn(func() string {
					if expanded() {
						return ""
					}
					var running, unread bool
					for _, t := range project.Get().Threads {
						if m.waitingForReply(t) {
							return "waiting"
						}
						running = running || t.Busy && !t.Loading
						unread = unread || !t.Busy && !t.Loading && m.completionUnread(t)
					}
					if running {
						return "running"
					}
					if unread {
						return "unread"
					}
					return ""
				}, func(status string) {
					switch status {
					case "waiting":
						widgets.SidebarWaitingDot(m.Dark, name.Peek())
					case "running":
						widgets.RunningDot(16, m.Pal.link).Key("running").Label(func() string { return tr("Project activity: ") + name.Get() })
					case "unread":
						widgets.SidebarUnreadDot(m.Dark, name.Peek())
					default:
						widgets.Turn(widgets.Icon("chevron-right", 12, p.muted).Key("chevron"), expanded, 90)
					}
				})
			})
		})
		row.OnClick(func() {
			m.ShowProject(path)
			m.Refresh()
		})
		ui.Show(expanded, func() {
			ui.Column().Key("threads").Style(s.Width(s.Fill), s.Padding(0, 0, 0, 14), widgets.Disclosure).Children(func() {
				m.drawerProjectThreads(path, project.Get)
			})
		})
	})
}

func (m *App) drawerProjectThreads(path string, project func() model.ProjectSnapshot) {
	type threadGroups struct{ threads, runs []model.Thread }
	groups := ui.NewMemoFunc(func() threadGroups {
		m.revision().Get()
		threads, runs := msgfmt.SplitAutomationThreads(project().Threads, func(t model.Thread) bool {
			return t.ID == m.Open || t.Busy || m.completionUnread(t)
		})
		return threadGroups{threads, runs}
	}, nil)
	ui.ForStore(func() []agentui.Shortcut {
		m.revision().Get()
		if !m.Connected {
			return nil
		}
		return agentui.Pinned(m.State.AgentUIs, m.State.ReferenceSource, path, project().Threads)
	}, func(v agentui.Shortcut) string { return v.Page.ID }, func(row *ui.Store[agentui.Shortcut]) {
		title := func() string { return textutil.FirstNonEmpty(row.Get().Page.Title, tr("Preview")) }
		m.phoneButton().Style(s.Width(s.Fill), s.MinHeight(44), s.Padding(0, 10), s.Gap(10), widgets.HoverColors, s.Pressed(s.Background(m.Pal.surface))).Label(title).Children(func() {
			widgets.Icon("code", 16, m.Pal.muted)
			ui.Text(title).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"), s.FontSize(m.Font(16)))
		}).OnClick(func() {
			pin := row.Peek()
			for _, t := range project().Threads {
				if t.ID == pin.ThreadID && len(agentui.Pinned([]agentui.Meta{pin.Page}, m.State.ReferenceSource, path, []model.Thread{t})) != 0 {
					m.OpenThread(t)
					m.View.OpenPinned(pin.Page.ID)
					return
				}
			}
		})
	})
	ui.Show(func() bool { return len(project().Threads) == 0 }, func() {
		ui.Text(tr("No conversations yet")).Style(s.Padding(8, 10), s.FontSize(m.Font(14)), s.TextColor(m.Pal.muted))
	})
	more := func() bool {
		m.revision().Get()
		return m.ThreadListExpanded[path]
	}
	widgets.SidebarThreads(func() []model.Thread { return msgfmt.DisplayedThreads(groups.Get().threads, more()) }, m.drawerThread)
	ui.Show(func() bool { return len(groups.Get().threads) > msgfmt.CollapsedThreadCount }, func() {
		label := func() string {
			if more() {
				return tr("Collapse")
			}
			return tr("Expand")
		}
		button := m.phoneButton().Style(s.Width(s.Fill), s.MinHeight(44), s.Padding(0, 10), s.Radius(10), widgets.Follow).
			Role(ui.RoleDisclosure).Expanded(more).Label(label)
		button.Children(func() { ui.Text(label).Style(s.FontSize(m.Font(15)), s.TextColor(m.Pal.muted)) })
		button.OnClick(func() {
			if m.ThreadListExpanded == nil {
				m.ThreadListExpanded = map[string]bool{}
			}
			m.ThreadListExpanded[path] = !more()
			m.Refresh()
		})
	})
	m.drawerAutomationRuns(path, func() []model.Thread { return groups.Get().runs })
}

func (m *App) drawerAutomationRuns(project string, runs func() []model.Thread) {
	p := m.Pal
	shown := func() bool {
		m.revision().Get()
		return m.AutomationRunsShown[project]
	}
	ui.Show(func() bool { return len(runs()) > 0 }, func() {
		label := func() string { return fmt.Sprintf(tr("Automation runs (%d)"), len(runs())) }
		button := m.phoneButton().Style(s.Width(s.Fill), s.MinHeight(44), s.Padding(0, 10), s.Gap(8), s.Radius(10), widgets.Follow).
			Role(ui.RoleDisclosure).Expanded(shown).Label(label)
		button.Children(func() {
			widgets.Icon("clock", 16, p.muted)
			ui.Text(label).Style(s.FontSize(m.Font(15)), s.TextColor(p.muted), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
			widgets.Turn(widgets.Icon("chevron-right", 12, p.muted).Key("chevron"), shown, 90)
		})
		button.OnClick(func() {
			if m.AutomationRunsShown == nil {
				m.AutomationRunsShown = map[string]bool{}
			}
			m.AutomationRunsShown[project] = !shown()
			m.Refresh()
		})
		ui.Show(shown, func() {
			widgets.SidebarThreads(func() []model.Thread { return msgfmt.DisplayedThreads(runs(), true) }, m.drawerThread)
		})
	})
}

type drawerRowOrigin uint8

const (
	drawerRowProject drawerRowOrigin = iota
	drawerRowActivity
	drawerRowRecent
)

func (m *App) drawerThreadVisibleInActivity(id int) bool {
	if id == 0 {
		return false
	}
	w, r, c := m.SidebarActivityThreads()
	for _, list := range [][]model.Thread{w, r, c} {
		for _, t := range list {
			if t.ID == id {
				return true
			}
		}
	}
	return false
}

func (m *App) drawerThreadVisibleInRecent(id int) bool {
	if id == 0 || m.RecentCollapsed {
		return false
	}
	for _, t := range m.SidebarRecentThreads() {
		if t.ID == id {
			return true
		}
	}
	return false
}

func (m *App) drawerThread(thread func() model.Thread) {
	m.renderDrawerThread(thread, drawerRowProject)
}

func (m *App) renderDrawerThread(thread func() model.Thread, origin drawerRowOrigin) {
	p := m.Pal
	title := func() string {
		raw := thread().Title
		return msgfmt.NativeText(textutil.FirstNonEmpty(chattext.CleanDisplayTitle(raw), raw, tr("Untitled conversation")))
	}
	id := ui.Untrack(thread).ID
	selected := func() bool {
		m.revision().Get()
		if id != m.Open {
			return false
		}
		switch origin {
		case drawerRowRecent:
			return !m.drawerThreadVisibleInActivity(id)
		case drawerRowProject:
			return !m.drawerThreadVisibleInActivity(id) && !m.drawerThreadVisibleInRecent(id)
		default:
			return true
		}
	}
	row := m.phoneButtonBase().Style(s.Width(s.Fill), s.MinHeight(48), s.Padding(0, 10), s.Gap(10), s.Radius(10), widgets.RowMotion,
		s.Pressed(s.Background(p.surface)), s.Background(func() s.Color {
			if selected() {
				return p.surface
			}
			return s.Transparent
		})).Label(title)
	row.Children(func() {
		ui.DynamicOn(func() string { return model.ThreadAgent(thread()) }, func(agent string) { widgets.AgentIcon(agent, 18) })
		// Cut at a character boundary without a trailing "…" (MyGo falls back
		// to "…" when Ellipsis is empty).
		label := ui.Text(title).Style(s.FontSize(m.Font(16)), s.FontWeight(400), s.When(func() bool {
			m.revision().Get()
			return id == m.Open
		}, s.FontWeight(500)), s.Grow(1), s.MinWidth(0), s.Ellipsis(" "))
		if m.textScale > 1.3 {
			row.Style(s.Padding(8, 10))
			label.Style(s.MaxLines(3))
		} else {
			label.Style(s.SingleLine(true))
		}
		ui.Row().Key("status").Style(s.Width(16), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.DynamicOn(func() string {
				m.revision().Get()
				t := thread()
				switch {
				case m.waitingForReply(t):
					return "waiting"
				case t.Busy && !t.Loading:
					return "running"
				case !t.Busy && !t.Loading && m.completionUnread(t):
					return "unread"
				default:
					return ""
				}
			}, func(status string) {
				switch status {
				case "waiting":
					widgets.SidebarWaitingDot(m.Dark, title())
				case "running":
					widgets.RunningDot(16, m.Pal.link).Key("running").Label(tr("Working…"))
				case "unread":
					widgets.SidebarUnreadDot(m.Dark, title())
				}
			})
		})
	})
	row.OnClick(func() { m.OpenThread(thread()) })
}

type homeActivityItem struct {
	threadID                           int
	title, agent, kind, status, detail string
}

func (m *App) homeActivityItems() []homeActivityItem {
	const maxHomeItems = 4
	waiting, running, completed := m.SidebarActivityThreads()
	items := make([]homeActivityItem, 0, maxHomeItems)
	appendItems := func(list []model.Thread, kind, status string) {
		for _, t := range list {
			if len(items) >= maxHomeItems {
				return
			}
			detail := strings.TrimSpace(msgfmt.ActivityDetail(t, kind == "waiting", m.State.Waiting[appmodel.DesktopUnreadKey(t)]))
			if detail == status {
				detail = ""
			}
			items = append(items, homeActivityItem{
				threadID: t.ID,
				title:    msgfmt.NativeText(textutil.FirstNonEmpty(chattext.CleanDisplayTitle(t.Title), t.Title, tr("Untitled conversation"))),
				agent:    model.ThreadAgent(t),
				kind:     kind,
				status:   status,
				detail:   detail,
			})
		}
	}
	appendItems(waiting, "waiting", tr("Waiting for you"))
	appendItems(running, "running", tr("In progress"))
	appendItems(completed, "completed", tr("Completed"))
	return items
}

func (m *App) homeActivityCards(items func() []homeActivityItem) {
	p := m.Pal
	const inset, indicator, gap = 14, 16, 8
	label := s.Of(s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.MaxLines(2), s.Ellipsis("…"))
	ui.Column().Style(s.Width(s.Fill), s.MaxWidth(480), s.AlignSelf(s.Center), s.Padding(0, 16, 16, 16)).Style(widgets.Reveal).Children(func() {
		ui.Column().Key("card").Style(s.Width(s.Fill), s.Background(p.surface), s.Radius(mobileRadiusCard), s.Overflow(s.Clip)).Children(func() {
			ui.Dynamic(func() {
				for i, item := range items() {
					if i > 0 {
						m.insetSeparatorAt(inset + indicator + gap)
					}
					title := item.title
					desc := appmodel.AgentName(item.agent) + " · " + textutil.FirstNonEmpty(item.detail, item.status)
					thread, _ := m.find(item.threadID)
					var swipeActions []mobileui.SwipeAction
					if thread.ID != 0 && m.Connected {
						if version := m.State.WaitingVersions[appmodel.DesktopUnreadKey(thread)]; version > 0 {
							tCopy, vCopy := thread, version
							swipeActions = append(swipeActions, mobileui.SwipeAction{
								Label: tr("Clear"),
								Color: p.warn,
								OnTap: func() {
									mobileFeedback(mygo.Haptics.Light)
									req := m.ThreadRequest("dismiss-waiting", tCopy.ID)
									req.WaitingVersion = vCopy
									m.sendPhoneAction(req)
									m.Refresh()
								},
							})
						}
						tCopy := thread
						swipeActions = append(swipeActions, mobileui.SwipeAction{
							Label: tr("Archive"),
							Color: p.link,
							OnTap: func() {
								mobileFeedback(mygo.Haptics.Light)
								m.sendPhoneAction(m.ThreadRequest("archive-thread", tCopy.ID))
								m.Refresh()
							},
						})
						swipeActions = append(swipeActions, mobileui.SwipeAction{
							Label:       tr("Delete"),
							Destructive: true,
							OnTap: func() {
								mobileFeedback(mygo.Haptics.Light)
								m.confirmDeleteThread(tCopy, title)
							},
						})
					}
					drawRow := func() {
						row := m.phoneButtonBase().Key(item.threadID).Label(title).Description(desc)
						row.Style(s.Width(s.Fill), s.MinHeight(54), s.Padding(10, inset), s.Gap(gap), s.Radius(0), s.Background(p.surface), widgets.HoverColors, s.Pressed(s.Background(p.line)))
						row.Children(func() {
							ui.Row().Key("status").Style(s.Width(indicator), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
								switch item.kind {
								case "waiting":
									widgets.SidebarWaitingDot(m.Dark, title)
								case "running":
									widgets.RunningDot(15, m.Pal.link).Key("running").Label(tr("Working…"))
								case "completed":
									widgets.SidebarUnreadDot(m.Dark, title)
								}
							})
							statusColor := p.muted
							switch item.kind {
							case "waiting":
								statusColor = p.warn
							case "running":
								statusColor = p.link
							case "completed":
								statusColor = p.ok
							}
							if item.detail != "" {
								ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(2)).Children(func() {
									ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(6), s.Align(s.Center)).Children(func() {
										ui.Text(title).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"), s.FontSize(m.Font(16)), s.FontWeight(500), s.TextColor(p.ink))
										ui.Text(item.status).Style(widgets.TabularNums, s.NoShrink(true), s.FontSize(m.Font(12)), s.FontWeight(500), s.TextColor(statusColor))
									})
									ui.Text(item.detail).Style(s.Width(s.Fill), s.SingleLine(true), s.Ellipsis("…"), s.FontSize(m.Font(13)), s.TextColor(p.muted))
								})
							} else {
								// Short statuses fit beside the title. Let longer detail or
								// larger text take its own line instead of squeezing both.
								ui.Row().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Wrap(true), s.Gap(4), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
									ui.Text(title).Style(label, s.FontSize(m.Font(16)), s.FontWeight(500), s.TextColor(p.ink))
									ui.Text(item.status).Style(label, widgets.TabularNums, s.FontSize(m.Font(13)), s.FontWeight(500), s.TextColor(statusColor))
								})
							}
							widgets.Icon("chevron-right", 14, p.muted)
						})
						row.OnClick(func() {
							t, _ := m.find(item.threadID)
							if t.ID != 0 {
								m.OpenThread(t)
							}
						})
					}
					if len(swipeActions) > 0 {
						mobileui.SwipeRow(nil, mobileui.SwipeOptions{Trailing: swipeActions}, drawRow).Key(fmt.Sprintf("swipe-%d", item.threadID))
					} else {
						drawRow()
					}
				}
			})
		})
	})
}

func (m *App) confirmDeleteThread(t model.Thread, title string) {
	if title == "" {
		title = tr("this conversation")
	}
	run := func() {
		m.sendPhoneAction(m.ThreadRequest("delete-thread", t.ID))
	}
	if m.confirmNativeAlert(
		tr("Delete conversation"),
		fmt.Sprintf(tr("Delete “%s”? This cannot be undone."), title),
		tr("Delete"),
		true,
		run,
	) {
		return
	}
	run()
	m.Refresh()
}
