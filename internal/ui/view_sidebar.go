package desktopui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	projectmodel "miya/internal/project/model"
	"miya/internal/widgets"
)

func (app *App) SidebarView(c *ui.Context) {
	bar := c.TitleBar()
	width := app.sidebarWidth
	if width <= 0 {
		width = 260
	}
	ui.Column(c.Key("sidebar")).Width(width).Shrink(0).FillHeight().Background(widgets.Side).Clip().Transition(widgets.PaneFadeIn).Children(func() {
		ui.Row(c).Height(56).Shrink(0).PaddingX(12).AlignItems(ui.Center).Justify(ui.End).DragWindow().Children(func() {
			if bar.Left > 0 {
				ui.Box(c).Width(bar.Left)
				ui.Spacer(c)
			}
			if widgets.ToolButton(c.Key("hide-sidebar"), "layout-sidebar", tr("Hide sidebar")).Clicked() {
				app.Sidebar = false
			}
		})
		// Only the navigation and project list scroll; the footer is a sibling.
		list := ui.Scroll(c).Grow(1).MinHeight(0)
		list.Children(func() {
			_, inBotWorkspace := app.C.BotForPath(app.C.State().Cwd)
			ui.Column(c).PaddingX(12).Gap(3).Children(func() {
				if app.nav(c.Key("nav-new"), "edit", tr("New thread"), app.Section == "" && app.C.Current().ID == 0 && !inBotWorkspace).Clicked() {
					if inBotWorkspace {
						target := app.ProjectPath
						_, targetIsBot := app.C.BotForPath(target)
						if target == "" || targetIsBot {
							if projects := app.C.State().Projects(); len(projects) > 0 {
								target = projects[0].Path
							}
						}
						if target != "" {
							_ = app.switchWorkspace(target)
						}
					}
					app.newThread()
				}
				if app.nav(c.Key("nav-automations"), "clock", tr("Automations"), app.Section == "Automations").Clicked() {
					app.ShowAutomations()
				}
			})
			app.sidebarBots(c.Key("bots-section"))
			app.sidebarActivity(c.Key("activity"))
			// The heading and the projects slide as activity above them
			// comes and goes, rather than jumping.
			ui.Row(c.Key("projects-heading")).AlignItems(ui.Center).Margin(28, 0, 4, 0).Padding(0, 12, 0, 20).Transition(widgets.Follow).Children(func() {
				ui.Text(c, tr("Projects")).FontSize(11).TextColor(widgets.Faint).Grow(1)
				if widgets.ToolButton(c.Key("add-project"), "folder-plus", tr("Select project")).Clicked() {
					app.OpenProjectDialog()
				}
			})
			ui.Column(c.Key("projects")).PaddingX(12).Gap(3).Transition(widgets.Follow).Children(func() {
				for _, p := range app.C.State().Projects() {
					app.projectSection(c.Key("project:"+p.Path), p)
				}
			})
		})
		widgets.ScrollbarsWhileScrolling(c, list)
		ui.Column(c).Padding(12).Shrink(0).Background(widgets.Side).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
				if widgets.ToolButton(c.Key("nav-settings"), "settings", tr("Settings")).Height(34).Tooltip(tr("Settings") + " · " + ShortcutKeys(ui.Cmd, ",")).Clicked() {
					app.openSettings(-1)
				}
				ui.Spacer(c)
				app.workspaceSelector(c.Key("workspace"))
			})
			app.workspaceConnectionStatus(c.Key("workspace-status"))
		})
	})
}

// Activity spans projects, including conversations hidden by the compact list.
func (app *App) sidebarActivity(c *ui.Context) {
	waiting, running, completed := app.SidebarActivityThreads()
	ui.Column(c).PaddingX(12).Children(func() {
		widgets.SidebarActivity(c, waiting, running, completed, 11, 8, widgets.Faint, app.threadRow)
	})
}

func (app *App) SidebarActivityThreads() (waiting, running, completed []model.Thread) {
	s := app.C.State()
	projects := make([]model.ProjectSnapshot, 0, len(s.Projects())+1)
	seen := map[string]bool{}
	for _, project := range s.Projects() {
		threads := s.ProjectCache[project.Path]
		if project.Path == s.Cwd {
			threads = s.Threads()
		}
		projects = append(projects, model.ProjectSnapshot{Threads: threads})
		seen[project.Path] = true
	}
	for _, b := range app.C.BotViews() {
		if b.HomePath == "" || seen[b.HomePath] {
			continue
		}
		threads := s.ProjectCache[b.HomePath]
		if b.HomePath == s.Cwd {
			threads = s.Threads()
		}
		projects = append(projects, model.ProjectSnapshot{Threads: threads})
		seen[b.HomePath] = true
	}
	// Keep equal-time activity in project order, independent of selection.
	// Daily chats have no project row, so append their paths in stable order.
	paths := []string{}
	for path := range s.ProjectCache {
		if !seen[path] {
			paths = append(paths, path)
		}
	}
	if !seen[s.Cwd] {
		found := false
		for _, p := range paths {
			found = found || p == s.Cwd
		}
		if !found {
			paths = append(paths, s.Cwd)
		}
	}
	sort.Strings(paths)
	for _, path := range paths {
		threads := s.ProjectCache[path]
		if path == s.Cwd {
			threads = s.Threads()
		}
		if path == s.Cwd {
			projects = append([]model.ProjectSnapshot{{Threads: threads}}, projects...)
		}
	}
	return msgfmt.SidebarActivityThreads(projects, app.C.WaitingThreads().Has, app.C.DesktopThreadUnread)
}

// sidebarDivider draws the subtle hairline between the sidebar and main
// canvas, widening its hit target for smooth horizontal resizing.
func (app *App) sidebarDivider(c *ui.Context) {
	if app.sidebarWidth <= 0 {
		app.sidebarWidth = 260
	}
	divider := ui.Box(c.Key("sidebar-divider")).Width(5).Margin(0, -4, 0, 0).FillHeight().Shrink(0).
		Cursor(ui.CursorResizeEW).Label(tr("Resize sidebar")).Transition(widgets.PaneFadeIn)
	if dx, _, ok := divider.Dragged(); ok {
		app.sidebarWidth = min(max(app.sidebarWidth+dx, 210), 380)
	}
	divider.Children(func() {
		color := widgets.Line
		if divider.Hovered() || divider.Dragging() {
			color = widgets.Muted
		}
		ui.Box(c).Width(1).FillHeight().Background(color)
	})
}

func (app *App) nav(c *ui.Context, symbol, label string, active bool) ui.Element {
	b := widgets.Quiet(c).Height(34).Gap(10).FontSize(13).Transition(widgets.HoverColors)
	iconColor, weight := widgets.Muted, 400
	if active {
		b.Background(widgets.Chosen)
		iconColor, weight = widgets.Ink, 500
	}
	b.Children(func() {
		widgets.Icon(c, symbol, 16, iconColor)
		ui.Text(c, tr(label)).Grow(1).TextColor(widgets.Ink).FontWeight(weight).SingleLine().Ellipsis("…")
	})
	return b
}

func (app *App) projectSection(c *ui.Context, p projectmodel.Project) {
	// Each project is a row of the list: it slides as the project above it
	// opens or closes, and projects added or removed grow in and collapse.
	ui.Column(c).Gap(2).Transition(widgets.RowMotion).Children(func() {
		app.projectRow(c, p)
		if p.Path != app.ExpandedProject {
			return
		}
		s := app.C.State()
		isCurrent := p.Path == s.Cwd
		threads := s.ProjectCache[p.Path]
		if isCurrent {
			threads = s.Threads()
		}
		ui.Column(c.Key("threads")).Padding(0, 0, 0, 20).Gap(2).Transition(widgets.Disclosure).Children(func() {
			if isCurrent && len(threads) == 0 && s.HistoryStatus() == tr("Loading conversations…") {
				ui.Text(c, tr("Loading conversations…")).TextColor(widgets.Muted).FontSize(11).Padding(4, 9)
			}
			if isCurrent && (len(threads) == 0 && strings.HasPrefix(s.HistoryStatus(), "Unable to load") || strings.HasPrefix(s.HistoryStatus(), "History")) {
				ui.Text(c, s.HistoryStatus()).TextColor(widgets.Muted).FontSize(11).Padding(4, 9)
				if widgets.Quiet(c.Key("reconnect-history")).Children(func() { ui.Text(c, tr("Reconnect")).TextColor(widgets.Muted) }).Clicked() {
					app.C.Connect()
				}
			}
			// Settled automation runs stay out of the list, behind one row: the
			// Automations page lists them, and they would push out the
			// conversations the person started.
			active := app.C.State().Active()
			threads, runs := msgfmt.SplitAutomationThreads(threads, func(t model.Thread) bool {
				return t.ID == active || t.Busy || app.C.DesktopThreadUnread(t)
			})
			defer app.automationRuns(c, p, runs)
			expanded := app.threadListExpanded[p.Path]
			for _, t := range msgfmt.DisplayedThreads(threads, expanded) {
				app.threadRow(c.Key(t.ID), t)
			}
			if len(threads) > msgfmt.CollapsedThreadCount {
				label := tr("Expand")
				if expanded {
					label = tr("Collapse")
				}
				// It slides down as the conversations above it come in.
				ui.Box(c.Key("more-threads-row")).FillWidth().Transition(widgets.Follow).Children(func() {
					if widgets.Quiet(c.Key("more-threads")).Children(func() { ui.Text(c, label).TextColor(widgets.Muted).FontSize(12) }).Clicked() {
						app.threadListExpanded[p.Path] = !expanded
					}
				})
			}
		})
	})
}

// automationRuns is the row that lists a project's settled automation runs
// on demand.
func (app *App) automationRuns(c *ui.Context, p projectmodel.Project, runs []model.Thread) {
	if len(runs) == 0 {
		return
	}
	shown := app.automationRunsShown[p.Path]
	var row ui.Element
	ui.Box(c.Key("automation-runs-row")).FillWidth().Transition(widgets.Follow).Children(func() {
		row = widgets.Quiet(c.Key("automation-runs")).Gap(6)
		row.Children(func() {
			widgets.Icon(c, "clock", 12, widgets.Faint)
			ui.Text(c, fmt.Sprintf(tr("Automation runs (%d)"), len(runs))).TextColor(widgets.Muted).FontSize(12)
			widgets.Turn(widgets.Icon(c.Key("chevron"), "chevron-right", 12, widgets.Faint), shown, 90)
		})
	})
	if row.Clicked() {
		app.automationRunsShown[p.Path] = !shown
	}
	if shown {
		for _, t := range msgfmt.DisplayedThreads(runs, true) {
			app.threadRow(c.Key(t.ID), t)
		}
	}
}

// projectRow shows a project, with its actions while the pointer is on it.
func (app *App) projectRow(c *ui.Context, p projectmodel.Project) {
	c = c.Key("row")
	wrap := ui.Box(c).FillWidth()
	showActions := wrap.Hovered()
	wrap.ContextMenu(func(m *ui.Menu) { app.projectMenu(m, p) })
	wrap.Children(func() {
		row := widgets.Quiet(c.Key("open")).FillWidth().Height(34).FontSize(13).Clip()
		row.Children(func() {
			app.sidebarProjectIcon(c.Key("icon"), p)
			ui.Box(c).Grow(1).MinWidth(0).Clip().Children(func() {
				ui.Text(c, p.Name).SingleLine().Ellipsis("…")
			})
			if !showActions {
				// A folded project tells what its conversations would: one
				// waiting for the person first, then work, then unread.
				if p.Path != app.ExpandedProject {
					waiting, unread := app.projectAttention(p.Path)
					switch {
					case waiting:
						widgets.SidebarWaitingDot(c.Key("waiting"), app.Dark, p.Name)
						return
					case app.C.ProjectBusy(p.Path):
						ui.Spinner(c).FontSize(13).Label(tr("Project activity: ") + p.Name)
						return
					case unread:
						widgets.SidebarUnreadDot(c.Key("unread"), app.Dark, p.Name)
						return
					}
				}
				widgets.Turn(widgets.Icon(c.Key("chevron"), "chevron-right", 12, widgets.Faint), p.Path == app.ExpandedProject, 90)
			}
		})
		if row.Clicked() {
			app.selectProject(p)
		}
		// Keep the anchor built while the pointer moves into its menu.
		actions := ui.Row(c.Key("actions")).Absolute().Right(4).Top(4).Gap(2).Padding(1).Background(widgets.Chosen).Radius(6)
		if !showActions {
			actions.Invisible()
		}
		actions.Children(func() {
			more := widgets.Quiet(c.Key("more")).Size(28, 26).PaddingX(4).Justify(ui.Center).Label(tr("Project actions")).Tooltip(tr("Project actions"))
			more.Children(func() { widgets.Icon(c, "dots", 16, widgets.Muted) })
			more.PopoverMenuButton(func(m *ui.Menu) { app.projectMenu(m, p) })
			newChat := widgets.Quiet(c.Key("new")).Size(28, 26).PaddingX(4).Justify(ui.Center).Label(tr("New thread")).Tooltip(tr("New thread"))
			newChat.Children(func() { widgets.Icon(c, "edit", 16, widgets.Ink) })
			if newChat.Clicked() {
				app.newThreadIn(p)
			}
		})
	})
}

func (app *App) projectMenu(m *ui.Menu, p projectmodel.Project) {
	// Archiving hides the project and archives its conversations while keeping
	// the Codex project trust configuration intact.
	if m.Item(tr("Archive project")).Chosen() {
		app.C.ArchiveProject(p.Path)
	}
	m.Separator()
	if m.Item(tr("Delete project")).Danger().Chosen() {
		app.C.DeleteProject(p.Path)
	}
}

func (app *App) threadMenu(m *ui.Menu, t model.Thread) {
	if version := app.C.WaitingVersion(t); version > 0 {
		if m.Item(tr("Clear waiting status")).Chosen() {
			app.C.DismissWaiting(t, version)
		}
		m.Separator()
	}
	if m.Item(tr("Archive conversation")).Chosen() {
		app.C.ArchiveThread(t)
	}
	if m.Item(tr("Delete conversation")).Danger().Chosen() {
		app.C.DeleteThread(t)
	}
}

func (app *App) threadRow(c *ui.Context, t model.Thread) {
	// Callers key each row by its conversation: rows slide as the list is
	// sorted again, and conversations added or archived grow in and collapse.
	wrap := ui.Box(c).FillWidth().Transition(widgets.RowMotion)
	hovered := wrap.Hovered()
	running := t.Busy && !t.Loading
	unread := !t.Busy && app.C.DesktopThreadUnread(t)
	waiting := app.C.WaitingThreads().Has(t)
	wrap.ContextMenu(func(m *ui.Menu) { app.threadMenu(m, t) })
	wrap.Children(func() {
		row := widgets.Quiet(c.Key("row")).FillWidth().Height(32).FontSize(13).Clip()
		if app.C.State().Active() == t.ID {
			row.Background(widgets.Chosen)
		}
		row.Children(func() {
			agent := model.ThreadAgent(t)
			if t.Automation != "" {
				widgets.Icon(c, "clock", 14, agentTint(agent))
			} else {
				widgets.AgentIcon(c, agent, 14)
			}
			title := ui.Box(c).Grow(1).MinWidth(0).Clip()
			if hovered || running || unread || waiting {
				title.Margin(0, 24, 0, 0)
			}
			title.Children(func() {
				ui.Text(c, t.Title).SingleLine().Ellipsis("…").TextColor(widgets.Ink)
			})
		})
		if row.Clicked() {
			app.SelectThread(t)
		}
		// Every conversation shares one trailing slot for status and its
		// hover menu, including completed conversations without unread status.
		ui.Row(c.Key("status-actions")).Absolute().Right(5).Top(4).Size(24, 24).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			if !hovered {
				switch {
				case waiting:
					// An approval or a question outranks the work it holds up.
					widgets.SidebarWaitingDot(c.Key("waiting"), app.Dark, t.Title)
				case running:
					ui.Spinner(c.Key("running")).Size(16, 16).FontSize(13).Label(tr("Working…"))
				case unread:
					widgets.SidebarUnreadDot(c.Key("unread"), app.Dark, t.Title)
				}
			}
			// Keep the anchor built while the pointer moves into its menu.
			more := widgets.Quiet(c.Key("more")).Absolute().Top(0).Left(0).Size(24, 24).PaddingX(4).Justify(ui.Center).Background(widgets.Hover).Label(tr("Conversation actions")).Tooltip(tr("More"))
			if app.C.State().Active() == t.ID {
				more.Background(widgets.Chosen)
			}
			if !hovered {
				more.Invisible()
			}
			more.Children(func() { widgets.Icon(c, "dots", 16, widgets.Muted) })
			more.PopoverMenuButton(func(m *ui.Menu) { app.threadMenu(m, t) })
		})
	})
}

// projectAttention reports whether a conversation of the project at path
// waits for the person, and whether one has a reply they have not read.
func (app *App) projectAttention(path string) (waiting, unread bool) {
	s := app.C.State()
	threads := s.ProjectCache[path]
	if path == s.Cwd {
		threads = s.Threads()
	}
	wait := app.C.WaitingThreads()
	for _, t := range threads {
		waiting = waiting || wait.Has(t)
		unread = unread || !t.Busy && app.C.DesktopThreadUnread(t)
	}
	return waiting, unread
}

// header is the title bar: the sidebar toggle, the title and the project
// shortcuts. It drags the window, and a double click zooms it.
func (app *App) header(c *ui.Context) {
	bar := c.TitleBar()
	ui.Row(c).Height(56).Shrink(0).AlignItems(ui.Center).Padding(0, 30, 0, 18).Gap(8).DragWindow().Children(func() {
		if !app.Sidebar {
			ui.Box(c).Width(max(bar.Left, 52))
			if widgets.ToolButton(c.Key("show-sidebar"), "layout-sidebar", tr("Show sidebar")).Clicked() {
				app.Sidebar = true
			}
		}
		title := strings.Join(strings.Fields(app.C.Current().Title), " ")
		activeBot, inBot := app.C.BotForPath(app.C.State().Cwd)
		if app.Section != "" {
			title = tr(app.Section)
		} else if inBot && (title == "" || app.C.Current().ID == 0) {
			title = activeBot.Name
		}
		ui.Text(c, title).FontSize(14).FontWeight(600).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
		if app.Section == "" && inBot {
			if widgets.ToolButton(c.Key("bot-settings"), "settings", tr("Bot settings")).Clicked() {
				app.ShowBotDetail(activeBot.ID)
			}
		} else if app.Section == "" {
			app.headerRepoStatus(c, app.C.Current())
		}
		if p := app.Panel(); !p.Visible {
			if widgets.ToolButton(c.Key("show-panel"), "layout-sidebar-right", tr("Show right panel")).Tooltip(tr("Show right panel · ") + ShortcutKeys(ui.Cmd|ui.Alt, "B")).Clicked() {
				app.openPanel(p)
			}
		}
	})
}

func (app *App) sectionView(c *ui.Context) {
	pad := float32(40)
	if app.Section == "Settings" || app.Section == "Bots" {
		pad = 28
	}
	ui.Scroll(c.Key("section:" + app.Section)).Grow(1).MinHeight(0).Children(func() {
		ui.Column(c).Padding(pad).Gap(20).Children(func() {
			if app.Section != "Settings" && app.Section != "Automations" && app.Section != "Bots" {
				ui.Text(c, tr(app.Section)).FontSize(26).FontWeight(600).SingleLine().Ellipsis("…")
			}
			switch app.Section {
			case "Automations":
				app.automationsView(c)
			case "Bots":
				app.botsView(c)
			case "Skills":
				ui.Text(c, tr("Reusable instructions for the way you work.")).TextColor(widgets.Muted)
			case "Settings":
				app.settingsView(c)
			}
			if app.Section != "Automations" && app.Section != "Settings" && app.Section != "Bots" && widgets.Quiet(c.Key("back")).AlignSelf(ui.Start).Children(func() { ui.Text(c, tr("Back to chat")) }).Clicked() {
				app.Section = ""
			}
		})
	})
}
