package desktopui

import (
	"sort"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	projectmodel "miya/internal/project/model"
	"miya/internal/widgets"
)

func (app *App) SidebarView() {
	c := ui.Current()
	// TODO(mygo 1.0): c.TitleBar() returns a ui.Reader[ui.TitleBar] in 1.0: read it with Get in a binding to follow it
	bar := c.TitleBar()
	width := app.sidebarWidth
	if width <= 0 {
		width = 260
	}
	// TODO(mygo 1.0): .Width(width) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	ui.Column().Key("sidebar").Style(style.Width(width), style.NoShrink(true), style.Height(style.Fill), style.Background(widgets.Side), style.Overflow(style.Clip)).Transition(widgets.PaneFadeIn).Children(func() {
		ui.Row().Style(style.Height(56), style.NoShrink(true), style.Padding(0, 12, 0, 12), style.Align(style.Center), style.Justify(style.End)).DragWindow().Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if bar.Left > 0 {
				// TODO(mygo 1.0): .Width(bar.Left) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(style.Width(bar.Left))
				ui.Spacer()
			}
			// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
			if widgets.ToolButton(c.Key("hide-sidebar"), "layout-sidebar", tr("Hide sidebar")).Clicked() {
				app.Sidebar = false
			}
		})
		// Only the navigation and project list scroll; the footer is a sibling.
		list := ui.ScrollView().Style(style.Grow(1), style.MinHeight(0))
		list.Children(func() {
			_, inBotWorkspace := app.C.BotForPath(app.C.State().Cwd)
			ui.Column().Style(style.Padding(0, 12, 0, 12), style.Gap(3)).Children(func() {
				// TODO(mygo 1.0): nav no longer takes a context: give the key to the element it makes with .Key
				app.nav("edit", tr("New thread"), app.Section == "" && app.C.Current().ID == 0 && !inBotWorkspace).OnClick(func() {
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
				})
				// TODO(mygo 1.0): nav no longer takes a context: give the key to the element it makes with .Key
				app.nav("clock", tr("Automations"), app.Section == "Automations").OnClick(func() {
					app.ShowAutomations()
				})
			})
			// TODO(mygo 1.0): sidebarBots no longer takes a context: give the key to the element it makes with .Key
			app.sidebarBots()
			// TODO(mygo 1.0): sidebarActivity no longer takes a context: give the key to the element it makes with .Key
			app.sidebarActivity()
			// The heading and the projects slide as activity above them
			// comes and goes, rather than jumping.
			ui.Row().Key("projects-heading").Style(style.Align(style.Center), style.Margin(28, 0, 4, 0), style.Padding(0, 12, 0, 20)).Transition(widgets.Follow).Children(func() {
				ui.Text(tr("Projects")).Style(style.FontSize(11), style.TextColor(widgets.Faint), style.Grow(1))
				if widgets.ToolButton(c.Key("add-project"), "folder-plus", tr("Select project")).Clicked() {
					app.OpenProjectDialog()
				}
			})
			ui.Column().Key("projects").Style(style.Padding(0, 12, 0, 12), style.Gap(3)).Transition(widgets.Follow).Children(func() {
				for _, p := range app.C.State().Projects() {
					// TODO(mygo 1.0): projectSection no longer takes a context: give the key to the element it makes with .Key
					app.projectSection(p)
				}
			})
		})
		widgets.ScrollbarsWhileScrolling(list)
		ui.Column().Style(style.Padding(12), style.NoShrink(true), style.Background(widgets.Side)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(4)).Children(func() {
				if widgets.ToolButton(c.Key("nav-settings"), "settings", tr("Settings")).Height(34).Tooltip(tr("Settings") + " · " + ShortcutKeys(ui.Cmd, ",")).Clicked() {
					app.openSettings(-1)
				}
				ui.Spacer()
				// TODO(mygo 1.0): workspaceSelector no longer takes a context: give the key to the element it makes with .Key
				app.workspaceSelector()
			})
			// TODO(mygo 1.0): workspaceConnectionStatus no longer takes a context: give the key to the element it makes with .Key
			app.workspaceConnectionStatus()
		})
	})
}

// Activity spans projects, including conversations hidden by the compact list.
func (app *App) sidebarActivity() {
	waiting, running, completed := app.SidebarActivityThreads()
	ui.Column().Style(style.Padding(0, 12, 0, 12)).Children(func() {
		widgets.SidebarActivity(waiting, running, completed, 11, 8, widgets.Faint, app.threadRow)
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
func (app *App) sidebarDivider() {
	if app.sidebarWidth <= 0 {
		app.sidebarWidth = 260
	}
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	divider := ui.Box().Key("sidebar-divider").Style(style.Width(5), style.Margin(0, -4, 0, 0), style.Height(style.Fill), style.NoShrink(true), style.Cursor(style.CursorResizeEW)).Label(tr("Resize sidebar")).Transition(widgets.PaneFadeIn)
	// TODO(mygo 1.0): Dragged is gone: .OnPointer gets the moves of a press on the element (Kind ui.PointerMove, X and Y in its box) wherever the pointer goes; .Draggable(offset, ui.DraggableOptions{…}) moves it with a *ui.Signal[ui.Point]
	if dx, _, ok := divider.Dragged(); ok {
		app.sidebarWidth = min(max(app.sidebarWidth+dx, 210), 380)
	}
	divider.Children(func() {
		color := widgets.Line
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		// TODO(mygo 1.0): Dragging() is gone: use .OnDragging(func(bool) { … })
		if divider.Hovered() || divider.Dragging() {
			color = widgets.Muted
		}
		ui.Box().Style(style.Width(1), style.Height(style.Fill), style.Background(color))
	})
}

func (app *App) nav(symbol, label string, active bool) ui.Element {
	b := widgets.Quiet().Height(34).Gap(10).FontSize(13).Transition(widgets.HoverColors)
	iconColor, weight := widgets.Muted, 400
	if active {
		b.Background(widgets.Chosen)
		iconColor, weight = widgets.Ink, 500
	}
	b.Children(func() {
		widgets.Icon(symbol, 16, iconColor)
		ui.Text(tr(label)).Style(style.Grow(1), style.TextColor(widgets.Ink), style.FontWeight(style.Weight(weight)), style.SingleLine(true), style.Ellipsis("…"))
	})
	return b
}

func (app *App) projectSection(p projectmodel.Project) {
	// Each project is a row of the list: it slides as the project above it
	// opens or closes, and projects added or removed grow in and collapse.
	c := ui.Current()
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	ui.Column().Style(style.Gap(2)).Transition(widgets.RowMotion).Children(func() {
		app.projectRow(p)
		if p.Path != app.ExpandedProject {
			return
		}
		s := app.C.State()
		isCurrent := p.Path == s.Cwd
		threads := s.ProjectCache[p.Path]
		if isCurrent {
			threads = s.Threads()
		}
		ui.Column().Key("threads").Style(style.Padding(0, 0, 0, 20), style.Gap(2)).Transition(widgets.Disclosure).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if isCurrent && len(threads) == 0 && s.HistoryStatus() == tr("Loading conversations…") {
				ui.Text(tr("Loading conversations…")).Style(style.TextColor(widgets.Muted), style.FontSize(11), style.Padding(4, 9))
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if isCurrent && (len(threads) == 0 && strings.HasPrefix(s.HistoryStatus(), "Unable to load") || strings.HasPrefix(s.HistoryStatus(), "History")) {
				ui.Text(s.HistoryStatus()).Style(style.TextColor(widgets.Muted), style.FontSize(11), style.Padding(4, 9))
				// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
				if widgets.Quiet(c.Key("reconnect-history")).Children(func() { ui.Text(tr("Reconnect")).Style(style.TextColor(widgets.Muted)) }).Clicked() {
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
			defer app.automationRuns(p, runs)
			expanded := app.threadListExpanded[p.Path]
			for _, t := range msgfmt.DisplayedThreads(threads, expanded) {
				// TODO(mygo 1.0): threadRow no longer takes a context: give the key to the element it makes with .Key
				app.threadRow(t)
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(threads) > msgfmt.CollapsedThreadCount {
				label := tr("Expand")
				if expanded {
					label = tr("Collapse")
				}
				// It slides down as the conversations above it come in.
				ui.Box().Key("more-threads-row").Style(style.Width(style.Fill)).Transition(widgets.Follow).Children(func() {
					if widgets.Quiet(c.Key("more-threads")).Children(func() { ui.Text(label).Style(style.TextColor(widgets.Muted), style.FontSize(12)) }).Clicked() {
						app.threadListExpanded[p.Path] = !expanded
					}
				})
			}
		})
	})
}

// automationRuns is the row that lists a project's settled automation runs
// on demand.
func (app *App) automationRuns(p projectmodel.Project, runs []model.Thread) {
	c := ui.Current()
	if len(runs) == 0 {
		return
	}
	shown := app.automationRunsShown[p.Path]
	var row ui.Element
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	ui.Box().Key("automation-runs-row").Style(style.Width(style.Fill)).Transition(widgets.Follow).Children(func() {
		// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
		row = widgets.Quiet(c.Key("automation-runs")).Gap(6)
		row.Children(func() {
			widgets.Icon("clock", 12, widgets.Faint)
			ui.Textf(tr("Automation runs (%d)"), len(runs)).Style(style.TextColor(widgets.Muted), style.FontSize(12))
			widgets.Turn(widgets.Icon(c.Key("chevron"), "chevron-right", 12, widgets.Faint), shown, 90)
		})
	})
	if row.Clicked() {
		app.automationRunsShown[p.Path] = !shown
	}
	if shown {
		for _, t := range msgfmt.DisplayedThreads(runs, true) {
			// TODO(mygo 1.0): threadRow no longer takes a context: give the key to the element it makes with .Key
			app.threadRow(t)
		}
	}
}

// projectRow shows a project, with its actions while the pointer is on it.
func (app *App) projectRow(p projectmodel.Project) {
	c := ui.Current()
	// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
	c = c.Key("row")
	wrap := ui.Box().Style(style.Width(style.Fill))
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	showActions := wrap.Hovered()
	wrap.ContextMenu(func(m *ui.Menu) { app.projectMenu(m, p) })
	wrap.Children(func() {
		row := widgets.Quiet(c.Key("open")).FillWidth().Height(34).FontSize(13).Clip()
		row.Children(func() {
			// TODO(mygo 1.0): sidebarProjectIcon no longer takes a context: give the key to the element it makes with .Key
			app.sidebarProjectIcon(p)
			ui.Box().Style(style.Grow(1), style.MinWidth(0), style.Overflow(style.Clip)).Children(func() {
				ui.Text(p.Name).Style(style.SingleLine(true), style.Ellipsis("…"))
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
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
						ui.Spinner().Style(style.FontSize(13)).Label(tr("Project activity: ") + p.Name)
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
		actions := ui.Row().Key("actions").Style(style.Position(style.Absolute), style.Right(4), style.Top(4), style.Gap(2), style.Padding(1), style.Background(widgets.Chosen), style.Radius(6))
		if !showActions {
			// TODO(mygo 1.0): .Invisible is an attribute now: put s.Invisible(…) in the element's Style, given a signal or a function of the state
			actions.Invisible()
		}
		actions.Children(func() {
			more := widgets.Quiet(c.Key("more")).Size(28, 26).PaddingX(4).Justify(style.Center).Label(tr("Project actions")).Tooltip(tr("Project actions"))
			more.Children(func() { widgets.Icon("dots", 16, widgets.Muted) })
			more.PopoverMenuButton(func(m *ui.Menu) { app.projectMenu(m, p) })
			newChat := widgets.Quiet(c.Key("new")).Size(28, 26).PaddingX(4).Justify(style.Center).Label(tr("New thread")).Tooltip(tr("New thread"))
			newChat.Children(func() { widgets.Icon("edit", 16, widgets.Ink) })
			if newChat.Clicked() {
				app.newThreadIn(p)
			}
		})
	})
}

func (app *App) projectMenu(m *ui.Menu, p projectmodel.Project) {
	// Archiving hides the project and archives its conversations while keeping
	// the Codex project trust configuration intact.
	m.Item(tr("Archive project")).OnClick(func() {
		app.C.ArchiveProject(p.Path)
	})
	m.Separator()
	m.Item(tr("Delete project")).Danger().OnClick(func() {
		app.C.DeleteProject(p.Path)
	})
}

func (app *App) threadMenu(m *ui.Menu, t model.Thread) {
	if version := app.C.WaitingVersion(t); version > 0 {
		m.Item(tr("Clear waiting status")).OnClick(func() {
			app.C.DismissWaiting(t, version)
		})
		m.Separator()
	}
	m.Item(tr("Archive conversation")).OnClick(func() {
		app.C.ArchiveThread(t)
	})
	m.Item(tr("Delete conversation")).Danger().OnClick(func() {
		app.C.DeleteThread(t)
	})
}

func (app *App) threadRow(t model.Thread) {
	// Callers key each row by its conversation: rows slide as the list is
	// sorted again, and conversations added or archived grow in and collapse.
	c := ui.Current()
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	wrap := ui.Box().Style(style.Width(style.Fill)).Transition(widgets.RowMotion)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	hovered := wrap.Hovered()
	running := t.Busy && !t.Loading
	unread := !t.Busy && app.C.DesktopThreadUnread(t)
	waiting := app.C.WaitingThreads().Has(t)
	wrap.ContextMenu(func(m *ui.Menu) { app.threadMenu(m, t) })
	wrap.Children(func() {
		// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
		row := widgets.Quiet(c.Key("row")).FillWidth().Height(32).FontSize(13).Clip()
		if app.C.State().Active() == t.ID {
			row.Background(widgets.Chosen)
		}
		row.Children(func() {
			agent := model.ThreadAgent(t)
			if t.Automation != "" {
				widgets.Icon("clock", 14, agentTint(agent))
			} else {
				widgets.AgentIcon(agent, 14)
			}
			title := ui.Box().Style(style.Grow(1), style.MinWidth(0), style.Overflow(style.Clip))
			if hovered || running || unread || waiting {
				// TODO(mygo 1.0): .Margin is an attribute now: put s.Margin(…) in the element's Style, given a signal or a function of the state
				title.Margin(0, 24, 0, 0)
			}
			title.Children(func() {
				ui.Text(t.Title).Style(style.SingleLine(true), style.Ellipsis("…"), style.TextColor(widgets.Ink))
			})
		})
		if row.Clicked() {
			app.SelectThread(t)
		}
		// Every conversation shares one trailing slot for status and its
		// hover menu, including completed conversations without unread status.
		ui.Row().Key("status-actions").Style(style.Position(style.Absolute), style.Right(5), style.Top(4), style.Width(24), style.Height(24), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !hovered {
				switch {
				case waiting:
					// An approval or a question outranks the work it holds up.
					widgets.SidebarWaitingDot(c.Key("waiting"), app.Dark, t.Title)
				case running:
					ui.Spinner().Key("running").Style(style.Width(16), style.Height(16), style.FontSize(13)).Label(tr("Working…"))
				case unread:
					widgets.SidebarUnreadDot(c.Key("unread"), app.Dark, t.Title)
				}
			}
			// Keep the anchor built while the pointer moves into its menu.
			more := widgets.Quiet(c.Key("more")).Absolute().Top(0).Left(0).Size(24, 24).PaddingX(4).Justify(style.Center).Background(widgets.Hover).Label(tr("Conversation actions")).Tooltip(tr("More"))
			if app.C.State().Active() == t.ID {
				more.Background(widgets.Chosen)
			}
			if !hovered {
				more.Invisible()
			}
			more.Children(func() { widgets.Icon("dots", 16, widgets.Muted) })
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
func (app *App) header() {
	c := ui.Current()
	// TODO(mygo 1.0): c.TitleBar() returns a ui.Reader[ui.TitleBar] in 1.0: read it with Get in a binding to follow it
	bar := c.TitleBar()
	ui.Row().Style(style.Height(56), style.NoShrink(true), style.Align(style.Center), style.Padding(0, 30, 0, 18), style.Gap(8)).DragWindow().Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !app.Sidebar {
			// TODO(mygo 1.0): .Width(max(bar.Left, 52)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Width(max(bar.Left, 52)))
			// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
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
		ui.Text(title).Style(style.FontSize(14), style.FontWeight(600), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
		if app.Section == "" && inBot {
			if widgets.ToolButton(c.Key("bot-settings"), "settings", tr("Bot settings")).Clicked() {
				app.ShowBotDetail(activeBot.ID)
			}
		} else if app.Section == "" {
			app.headerRepoStatus(app.C.Current())
		}
		if p := app.Panel(); !p.Visible {
			if widgets.ToolButton(c.Key("show-panel"), "layout-sidebar-right", tr("Show right panel")).Tooltip(tr("Show right panel · ") + ShortcutKeys(ui.Cmd|ui.Alt, "B")).Clicked() {
				app.openPanel(p)
			}
		}
	})
}

func (app *App) sectionView() {
	c := ui.Current()
	pad := float32(40)
	if app.Section == "Settings" || app.Section == "Bots" {
		pad = 28
	}
	ui.ScrollView().Key("section:"+app.Section).Style(style.Grow(1), style.MinHeight(0)).Children(func() {
		ui.Column().Style(style.Padding(pad), style.Gap(20)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if app.Section != "Settings" && app.Section != "Automations" && app.Section != "Bots" {
				ui.Text(tr(app.Section)).Style(style.FontSize(26), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"))
			}
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch app.Section {
			case "Automations":
				app.automationsView()
			case "Bots":
				app.botsView()
			case "Skills":
				ui.Text(tr("Reusable instructions for the way you work.")).Style(style.TextColor(widgets.Muted))
			case "Settings":
				app.settingsView()
			}
			// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if app.Section != "Automations" && app.Section != "Settings" && app.Section != "Bots" && widgets.Quiet(c.Key("back")).AlignSelf(style.Start).Children(func() { ui.Text(tr("Back to chat")) }).Clicked() {
				app.Section = ""
			}
		})
	})
}
