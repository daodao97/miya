package desktopui

import (
	"fmt"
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
	bar := c.TitleBar().Get()
	width := app.sidebarWidth
	if width <= 0 {
		width = 260
	}
	// TODO(mygo 1.0): .Width(width) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	ui.Column().Key("sidebar").Style(style.Width(func() float32 {
		app.revSignal().Get()
		if app.sidebarWidth > 0 {
			return app.sidebarWidth
		}
		return width
	}), style.NoShrink(true), style.Height(style.Fill), style.Background(widgets.Side), style.Overflow(style.Clip)).Style(widgets.PaneFadeIn).Children(func() {
		ui.Row().Style(style.Height(56), style.NoShrink(true), style.Padding(0, 12, 0, 12), style.Align(style.Center), style.Justify(style.End)).DragWindow().Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if bar.Left > 0 {
				// TODO(mygo 1.0): .Width(bar.Left) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(style.Width(bar.Left))
				ui.Spacer()
			}
			// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
			widgets.ToolButton("layout-sidebar", tr("Hide sidebar")).Key("hide-sidebar").OnClick(func() {
				defer app.Bump()
				app.Sidebar = false
			})
		})
		// Only the navigation and project list scroll; the footer is a sibling.
		list := ui.ScrollView().Style(style.Grow(1), style.MinHeight(0))
		list.Children(func() {
			_, inBotWorkspace := app.C.BotForPath(app.C.State().Cwd)
			ui.Column().Style(style.Padding(0, 12, 0, 12), style.Gap(3)).Children(func() {
				// TODO(mygo 1.0): nav no longer takes a context: give the key to the element it makes with .Key
				app.nav("edit", tr("New thread"), app.Section == "" && app.C.Current().ID == 0 && !inBotWorkspace).OnClick(func() {
					defer app.Bump()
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
					defer app.Bump()
					app.ShowAutomations()
				})
			})
			// TODO(mygo 1.0): sidebarBots no longer takes a context: give the key to the element it makes with .Key
			app.sidebarBots()
			// TODO(mygo 1.0): sidebarActivity no longer takes a context: give the key to the element it makes with .Key
			app.sidebarActivity()
			// The heading and the projects slide as activity above them
			// comes and goes, rather than jumping.
			ui.Row().Key("projects-heading").Style(style.Align(style.Center), style.Margin(28, 0, 4, 0), style.Padding(0, 12, 0, 20)).Style(widgets.Follow).Children(func() {
				ui.Text(tr("Projects")).Style(style.FontSize(11), style.TextColor(widgets.Faint), style.Grow(1))
				widgets.ToolButton("folder-plus", tr("Select project")).Key("add-project").OnClick(func() {
					defer app.Bump()
					app.OpenProjectDialog()
				})
			})
			ui.Column().Key("projects").Style(style.Padding(0, 12, 0, 12), style.Gap(3)).Style(widgets.Follow).Children(func() {
				ui.For(func() []projectmodel.Project {
					app.track()
					return app.C.State().Projects()
				}, func(p projectmodel.Project) string { return p.Path }, app.projectSection)
			})
		})
		widgets.ScrollbarsWhileScrolling(list)
		ui.Column().Style(style.Padding(12), style.NoShrink(true), style.Background(widgets.Side)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(4)).Children(func() {
				widgets.ToolButton("settings", tr("Settings")).Key("nav-settings").Style(style.Height(34)).Tooltip(tr("Settings") + " · " + ShortcutKeys(ui.Cmd, ",")).OnClick(func() {
					defer app.Bump()
					app.openSettings(-1)
				})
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
	ui.Column().Style(style.Padding(0, 12, 0, 12)).Children(func() {
		widgets.SidebarActivity(func() ([]model.Thread, []model.Thread, []model.Thread) {
			app.track()
			return app.SidebarActivityThreads()
		}, 11, 8, widgets.Faint, app.threadRow)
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
	divider := ui.Box().Key("sidebar-divider").Style(style.Width(5), style.Margin(0, -4, 0, 0), style.Height(style.Fill), style.NoShrink(true), style.Cursor(style.CursorResizeEW)).Label(tr("Resize sidebar")).Style(widgets.PaneFadeIn)
	// TODO(mygo 1.0): Dragged is gone: .OnPointer gets the moves of a press on the element (Kind ui.PointerMove, X and Y in its box) wherever the pointer goes; .Draggable(offset, ui.DraggableOptions{…}) moves it with a *ui.Signal[ui.Point]
	widgets.ResizeDivider(divider, 0, func(dx float32) {
		app.sidebarWidth = min(max(app.sidebarWidth+dx, 210), 380)
		app.Bump()
	})
}

func (app *App) nav(symbol, label string, active bool) ui.Element {
	b := widgets.Quiet().Style(style.Height(34)).Style(style.Gap(10)).Style(style.FontSize(13)).Style(widgets.HoverColors)
	iconColor, weight := widgets.Muted, 400
	if active {
		b.Style(style.Background(widgets.Chosen))
		iconColor, weight = widgets.Ink, 500
	}
	b.Children(func() {
		widgets.Icon(symbol, 16, iconColor)
		ui.Text(tr(label)).Style(style.Grow(1), style.TextColor(widgets.Ink), style.FontWeight(style.Weight(weight)), style.SingleLine(true), style.Ellipsis("…"))
	})
	return b
}

func (app *App) projectSection(p projectmodel.Project) {
	// The threads' disclosure animates the space each section takes. Let
	// following headers move with that layout on every frame.
	ui.Column().Style(style.Gap(2), widgets.Disclosure).Children(func() {
		app.projectRow(p)
		ui.Show(func() bool {
			app.revSignal().Get()
			return p.Path == app.ExpandedProject
		}, func() {
			ui.Column().Key("threads").Style(style.Padding(0, 0, 0, 20), style.Gap(2), widgets.Disclosure).Children(func() {
				app.projectThreads(p)
			})
		})
	})
}

func (app *App) projectThreads(p projectmodel.Project) {
	type threadGroups struct {
		threads, runs []model.Thread
		history       string
	}
	groups := ui.NewMemoFunc(func() threadGroups {
		app.track()
		state := app.C.State()
		threads := state.ProjectCache[p.Path]
		history := ""
		if p.Path == state.Cwd {
			threads = state.Threads()
			if status := state.HistoryStatus(); len(threads) == 0 && (status == tr("Loading conversations…") || strings.HasPrefix(status, "Unable to load")) || strings.HasPrefix(status, "History") {
				history = status
			}
		}
		visible, runs := msgfmt.SplitAutomationThreads(threads, func(t model.Thread) bool {
			return t.ID == state.Active() || t.Busy || app.C.DesktopThreadUnread(t)
		})
		return threadGroups{visible, runs, history}
	}, nil)
	ui.DynamicOn(func() string { return groups.Get().history }, func(history string) {
		if history == "" {
			return
		}
		ui.Text(history).Style(style.TextColor(widgets.Muted), style.FontSize(11), style.Padding(4, 9))
		if history != tr("Loading conversations…") {
			widgets.Quiet().Key("reconnect-history").Children(func() { ui.Text(tr("Reconnect")) }).OnClick(func() {
				app.C.Connect()
				app.Bump()
			})
		}
	})
	more := func() bool {
		app.revSignal().Get()
		return app.threadListExpanded[p.Path]
	}
	widgets.SidebarThreads(func() []model.Thread { return msgfmt.DisplayedThreads(groups.Get().threads, more()) }, app.threadRow)
	ui.Show(func() bool { return len(groups.Get().threads) > msgfmt.CollapsedThreadCount }, func() {
		ui.Box().Key("more-threads-row").Style(style.Width(style.Fill), widgets.Follow).Children(func() {
			widgets.Quiet().Key("more-threads").Children(func() {
				ui.Text(func() string {
					if more() {
						return tr("Collapse")
					}
					return tr("Expand")
				}).Style(style.TextColor(widgets.Muted), style.FontSize(12))
			}).OnClick(func() {
				app.threadListExpanded[p.Path] = !more()
				app.Bump()
			})
		})
	})
	app.automationRuns(p.Path, func() []model.Thread { return groups.Get().runs })
}

func (app *App) automationRuns(path string, runs func() []model.Thread) {
	shown := func() bool {
		app.revSignal().Get()
		return app.automationRunsShown[path]
	}
	ui.Show(func() bool { return len(runs()) > 0 }, func() {
		ui.Box().Key("automation-runs-row").Style(style.Width(style.Fill), widgets.Follow).Children(func() {
			widgets.Quiet().Key("automation-runs").Style(style.Gap(6)).Children(func() {
				widgets.Icon("clock", 12, widgets.Faint)
				ui.Text(func() string { return fmt.Sprintf(tr("Automation runs (%d)"), len(runs())) }).Style(style.TextColor(widgets.Muted), style.FontSize(12))
				widgets.Turn(widgets.Icon("chevron-right", 12, widgets.Faint).Key("chevron"), shown, 90)
			}).OnClick(func() {
				app.automationRunsShown[path] = !shown()
				app.Bump()
			})
		})
		ui.Show(shown, func() {
			widgets.SidebarThreads(func() []model.Thread { return msgfmt.DisplayedThreads(runs(), true) }, app.threadRow)
		})
	})
}

// projectRow shows a project, with its actions while the pointer is on it.
func (app *App) projectRow(p projectmodel.Project) {

	// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For

	wrap := ui.Box().Style(style.Width(style.Fill))
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	showActions := ui.NewSignal(false)
	wrap.OnHover(showActions.Set)
	wrap.ContextMenu(func(m *ui.Menu) { app.projectMenu(m, p) })
	wrap.Children(func() {
		row := widgets.Quiet().Key("open").Label(p.Name).Style(style.Width(style.Fill)).Style(style.Height(34)).Style(style.FontSize(13)).Style(style.Overflow(style.Clip))
		row.Children(func() {
			// TODO(mygo 1.0): sidebarProjectIcon no longer takes a context: give the key to the element it makes with .Key
			app.sidebarProjectIcon(p)
			ui.Box().Style(style.Grow(1), style.MinWidth(0), style.Overflow(style.Clip)).Children(func() {
				ui.Text(p.Name).Style(style.SingleLine(true), style.Ellipsis("…"))
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			expanded := func() bool {
				app.revSignal().Get()
				return p.Path == app.ExpandedProject
			}
			ui.Show(func() bool { return !showActions.Get() }, func() {
				ui.DynamicOn(func() string {
					app.track()
					if !expanded() {
						waiting, unread := app.projectAttention(p.Path)
						switch {
						case waiting:
							return "waiting"
						case app.C.ProjectBusy(p.Path):
							return "running"
						case unread:
							return "unread"
						}
					}
					return ""
				}, func(status string) {
					switch status {
					case "waiting":
						widgets.SidebarWaitingDot(app.Dark, p.Name)
					case "running":
						ui.Spinner().Style(style.FontSize(13)).Label(tr("Project activity: ") + p.Name)
					case "unread":
						widgets.SidebarUnreadDot(app.Dark, p.Name)
					default:
						widgets.Turn(widgets.Icon("chevron-right", 12, widgets.Faint).Key("chevron"), expanded, 90)
					}
				})
			})
		})
		row.OnClick(func() {
			defer app.Bump()
			app.selectProject(p)
		})
		// Keep the anchor built while the pointer moves into its menu.
		actions := ui.Row().Key("actions").Style(style.Position(style.Absolute), style.Right(4), style.Top(4), style.Gap(2), style.Padding(1), style.Background(widgets.Chosen), style.Radius(6))
		actions.Style(style.Opacity(func() float32 {
			if showActions.Get() {
				return 1
			}
			return 0
		})).IgnoreInput(func() bool { return !showActions.Get() })
		actions.Children(func() {
			more := widgets.Quiet().Key("more").Style(style.Width(28), style.Height(26)).Style(style.PaddingX(4)).Style(style.Justify(style.Center)).Label(tr("Project actions")).Tooltip(tr("Project actions"))
			more.Children(func() { widgets.Icon("dots", 16, widgets.Muted) })
			more.PopoverMenuButton(func(m *ui.Menu) { app.projectMenu(m, p) })
			newChat := widgets.Quiet().Key("new").Style(style.Width(28), style.Height(26)).Style(style.PaddingX(4)).Style(style.Justify(style.Center)).Label(tr("New thread")).Tooltip(tr("New thread"))
			newChat.Children(func() { widgets.Icon("edit", 16, widgets.Ink) })
			newChat.OnClick(func() {
				defer app.Bump()
				app.newThreadIn(p)
			})
		})
	})
}

func (app *App) projectMenu(m *ui.Menu, p projectmodel.Project) {
	// Archiving hides the project and archives its conversations while keeping
	// the Codex project trust configuration intact.
	m.Item(tr("Archive project")).OnClick(func() {
		defer app.Bump()
		app.C.ArchiveProject(p.Path)
	})
	m.Separator()
	m.Item(tr("Delete project")).Danger().OnClick(func() {
		defer app.Bump()
		app.C.DeleteProject(p.Path)
	})
}

func (app *App) threadMenu(m *ui.Menu, t model.Thread) {
	if version := app.C.WaitingVersion(t); version > 0 {
		m.Item(tr("Clear waiting status")).OnClick(func() {
			defer app.Bump()
			app.C.DismissWaiting(t, version)
		})
		m.Separator()
	}
	m.Item(tr("Archive conversation")).OnClick(func() {
		defer app.Bump()
		app.C.ArchiveThread(t)
	})
	m.Item(tr("Delete conversation")).Danger().OnClick(func() {
		defer app.Bump()
		app.C.DeleteThread(t)
	})
}

func (app *App) threadRow(thread func() model.Thread) {
	id := ui.Untrack(thread).ID
	title := func() string { return thread().Title }
	selected := func() bool { return app.C.State().Active() == id }
	background := func(normal style.Color) style.Color {
		if selected() {
			return widgets.Chosen
		}
		return normal
	}
	status := ui.NewMemo(func() string {
		app.track()
		t := thread()
		switch {
		case app.C.WaitingThreads().Has(t):
			return "waiting"
		case t.Busy && !t.Loading:
			return "running"
		case !t.Busy && app.C.DesktopThreadUnread(t):
			return "unread"
		}
		return ""
	})

	wrap := ui.Box().Style(style.Width(style.Fill), widgets.RowMotion)
	hovered := ui.NewSignal(false)
	wrap.OnHover(hovered.Set)
	wrap.ContextMenu(func(m *ui.Menu) { app.threadMenu(m, thread()) })
	wrap.Children(func() {
		widgets.Quiet().Key("row").Style(style.Width(style.Fill), style.Height(32), style.FontSize(13), style.Overflow(style.Clip),
			style.Background(func() style.Color { return background(style.Transparent) })).Children(func() {
			type iconKey struct {
				agent     string
				automated bool
			}
			ui.DynamicOn(func() iconKey {
				t := thread()
				return iconKey{model.ThreadAgent(t), t.Automation != ""}
			}, func(key iconKey) {
				if key.automated {
					widgets.Icon("clock", 14, agentTint(key.agent))
				} else {
					widgets.AgentIcon(key.agent, 14)
				}
			})
			ui.Box().Style(style.Grow(1), style.MinWidth(0), style.Overflow(style.Clip), style.Dynamic(func() style.Attr {
				if hovered.Get() || status.Get() != "" {
					return style.Margin(0, 24, 0, 0)
				}
				return style.Margin(0)
			})).Children(func() {
				ui.Text(title).Style(style.SingleLine(true), style.Ellipsis("…"), style.TextColor(widgets.Ink))
			})
		}).OnClick(func() { app.SelectThread(thread()) })

		ui.Row().Key("status-actions").Style(style.Position(style.Absolute), style.Right(5), style.Top(4), style.Width(24), style.Height(24), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			ui.Show(func() bool { return !hovered.Get() }, func() {
				ui.DynamicOn(status.Get, func(value string) {
					switch value {
					case "waiting":
						widgets.SidebarWaitingDot(app.Dark, title())
					case "running":
						ui.Spinner().Key("running").Style(style.Width(16), style.Height(16), style.FontSize(13)).Label(tr("Working…"))
					case "unread":
						widgets.SidebarUnreadDot(app.Dark, title())
					}
				})
			})
			more := widgets.Quiet().Key("more").Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Width(24), style.Height(24), style.PaddingX(4), style.Justify(style.Center),
				style.Background(func() style.Color { return background(widgets.Hover) })).Label(tr("Conversation actions")).Tooltip(tr("More"))
			more.Style(style.Opacity(func() float32 {
				if hovered.Get() {
					return 1
				}
				return 0
			})).IgnoreInput(func() bool { return !hovered.Get() })
			more.Children(func() { widgets.Icon("dots", 16, widgets.Muted) })
			more.PopoverMenuButton(func(m *ui.Menu) { app.threadMenu(m, thread()) })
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
	bar := c.TitleBar().Get()
	ui.Row().Style(style.Height(56), style.NoShrink(true), style.Align(style.Center), style.Padding(0, 30, 0, 18), style.Gap(8)).DragWindow().Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !app.Sidebar {
			// TODO(mygo 1.0): .Width(max(bar.Left, 52)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Width(max(bar.Left, 52)))
			// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
			widgets.ToolButton("layout-sidebar", tr("Show sidebar")).Key("show-sidebar").OnClick(func() {
				defer app.Bump()
				app.Sidebar = true
			})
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
			widgets.ToolButton("settings", tr("Bot settings")).Key("bot-settings").OnClick(func() {
				defer app.Bump()
				app.ShowBotDetail(activeBot.ID)
			})
		} else if app.Section == "" {
			app.headerRepoStatus(app.C.Current())
		}
		if p := app.Panel(); !p.Visible {
			widgets.ToolButton("layout-sidebar-right", tr("Show right panel")).Key("show-panel").Tooltip(tr("Show right panel · ") + ShortcutKeys(ui.Cmd|ui.Alt, "B")).OnClick(func() {
				defer app.Bump()
				app.openPanel(p)
			})
		}
	})
}

func (app *App) sectionView() {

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
			widgets.Quiet().Key("back").Style(style.AlignSelf(style.Start)).Children(func() { ui.Text(tr("Back to chat")) }).OnClick(func() {
				defer app.Bump()
				if app.Section != "Automations" && app.Section != "Settings" && app.Section != "Bots" {
					app.Section = ""
				}
			})
		})
	})
}
