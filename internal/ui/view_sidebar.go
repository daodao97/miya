package desktopui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/agentui"
	"miya/internal/appmodel"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	chattext "miya/internal/chat/text"
	conversation "miya/internal/chat/view"
	projectmodel "miya/internal/project/model"
	projectregistry "miya/internal/project/registry"
	"miya/internal/widgets"
)

const desktopTopBarHeight = 44

func (app *App) sidebarVisible() bool {
	app.revSignal().Get()
	return app.Sidebar && (app.compactPanels == nil || !app.compactPanels.Get())
}

func (app *App) toggleSidebar() {
	if app.compactPanels != nil && app.compactPanels.Peek() {
		if app.AgentPanelVisible() {
			app.DismissAgentPage()
		}
		if app.panel != nil {
			app.HidePanel(app.panel)
		}
		app.Sidebar = true
		return
	}
	app.Sidebar = !app.Sidebar
}

func (app *App) sidebarSize() float32 {
	app.revSignal().Get()
	if app.sidebarWidth > 0 {
		return app.sidebarWidth
	}
	return 260
}

func (app *App) SidebarView() {
	c := ui.Current()
	sidebarBg := func() style.Color {
		if c.Vibrancy().Get() && !c.Preferences().ReduceTransparency {
			return widgets.SidebarVibrancyTint
		}
		return widgets.Side
	}
	noLeftControls := func() bool { return c.TitleBar().Get().Left == 0 && c.TitleBar().Get().Right > 0 }
	newThreadBtn := func() {
		ui.DynamicOn(func() bool {
			app.track()
			_, inBot := app.chatBot()
			return app.Section == "" && app.C.Current().ID == 0 && !inBot
		}, func(active bool) {
			app.nav("edit", tr("New thread"), active).OnClick(app.newProjectThread)
		})
	}
	ui.Column().Key("sidebar").Style(style.Width(app.sidebarSize), style.NoShrink(true), style.Height(style.Fill), style.Background(sidebarBg), style.Overflow(style.Clip)).Children(func() {
		ui.Show(noLeftControls, func() {
			// On Windows/Linux without left-side traffic lights, place New thread
			// and the unified inbox button flush at the top beside the sidebar toggle.
			ui.Row().Style(
				style.Width(style.Fill),
				style.NoShrink(true),
				style.Align(style.Center),
				style.Gap(4),
				style.Padding(paneTrayPadding, paneToggleInset+paneToggleSize+4, 3, 12),
			).DragWindow().Children(func() {
				ui.Box().Style(style.Grow(1), style.MinWidth(0)).Children(newThreadBtn)
				app.sidebarInboxButton()
			})
		}, func() {
			// On macOS, place the unified Messages & Work items icon right beside
			// the sidebar collapse toggle in the titlebar row.
			ui.Row().Style(
				style.Width(style.Fill),
				style.Height(func() float32 { return titleBarHeight(c.TitleBar().Get()) }),
				style.NoShrink(true),
				style.Align(style.Center),
				style.Justify(style.End),
				style.Padding(0, paneToggleInset+paneToggleSize+4, 0, 0),
			).DragWindow().Children(app.sidebarInboxButton)
		})
		// Only the navigation and project list scroll; the footer is a sibling.
		list := ui.ScrollView().Style(style.Grow(1), style.MinHeight(0))
		list.Children(func() {
			ui.Column().Style(style.Padding(0, 12, 0, 12), style.Gap(3)).Children(func() {
				ui.Show(func() bool { return !noLeftControls() }, newThreadBtn)
				ui.DynamicOn(func() bool {
					app.revSignal().Get()
					return app.Section == "Automations"
				}, func(active bool) {
					app.nav("clock", tr("Automations"), active).OnClick(app.ShowAutomations)
				})
			})
			app.sidebarBots()
			app.sidebarActivity()
			app.sidebarRecent()
			// Recent already animates its height. Keep the heading and rows
			// in the same layout so they move with its bottom edge.
			ui.Row().Key("projects-heading").Style(style.Align(style.Center), style.Margin(16, 0, 2, 0), style.Padding(0, 12, 0, 20)).Children(func() {
				ui.Text(tr("Projects")).Style(widgets.EyebrowLabel(11), style.FontWeight(500), style.TextColor(widgets.Faint), style.Grow(1))
				widgets.ToolButton("folder-plus", tr("Select project")).Key("add-project").OnClick(func() {
					defer app.Bump()
					app.OpenProjectDialog()
				})
			})
			ui.Column().Key("projects").Style(style.Padding(0, 12, 0, 12), style.Gap(3)).Children(func() {
				groups := ui.NewMemoFunc(func() struct{ pinned, unpinned []projectmodel.Project } {
					app.track()
					pinned, unpinned := projectregistry.SplitPinned(app.C.State().Projects())
					return struct{ pinned, unpinned []projectmodel.Project }{pinned, unpinned}
				}, nil)
				ui.Show(func() bool { return len(groups.Get().pinned) == 0 }, func() {
					ui.For(func() []projectmodel.Project {
						return groups.Get().unpinned
					}, func(p projectmodel.Project) string { return p.Path }, app.projectSection)
				}, func() {
					ui.For(func() []projectmodel.Project {
						return groups.Get().pinned
					}, func(p projectmodel.Project) string { return p.Path }, app.projectSection)
					ui.Show(func() bool { return len(groups.Get().unpinned) > 0 }, func() {
						expanded := func() bool {
							app.revSignal().Get()
							return app.OtherProjectsExpanded
						}
						ui.Column().Key("other-projects").Style(style.Width(style.Fill), style.Margin(6, 0, 0, 0), style.Gap(2), widgets.Disclosure).Children(func() {
							toggle := widgets.Quiet().Key("other-projects-toggle").
								Role(ui.RoleDisclosure).Expanded(expanded).
								Label(func() string { return fmt.Sprintf(tr("Other projects (%d)"), len(groups.Get().unpinned)) }).
								Style(style.Width(style.Fill), style.Height(26), style.Padding(0, 9, 0, 8), style.Gap(4), widgets.HoverColors)
							toggle.Children(func() {
								ui.Text(func() string { return fmt.Sprintf(tr("Other projects (%d)"), len(groups.Get().unpinned)) }).
									Style(widgets.EyebrowLabel(11), style.FontWeight(500), style.TextColor(widgets.Faint), style.Grow(1))
								widgets.Turn(widgets.Icon("chevron-right", 12, widgets.Faint).Key("chevron"), expanded, 90)
							})
							toggle.OnClick(func() {
								app.OtherProjectsExpanded = !app.OtherProjectsExpanded
								app.Bump()
							})
							ui.Show(expanded, func() {
								ui.Column().Key("other-projects-list").Style(style.Width(style.Fill), style.Gap(3), widgets.Disclosure).Children(func() {
									ui.For(func() []projectmodel.Project {
										return groups.Get().unpinned
									}, func(p projectmodel.Project) string { return p.Path }, app.projectSection)
								})
							})
						})
					})
				})
			})
		})
		widgets.ScrollbarsWhileScrolling(list)
		// Do not repaint sidebarBg on the footer: in vibrancy mode the parent
		// already paints a translucent tint, so painting it twice darkens the footer.
		ui.Column().Style(style.Padding(12), style.NoShrink(true)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(4)).Children(func() {
				widgets.ToolButton("settings", tr("Settings")).Key("nav-settings").Style(style.Height(34)).Tooltip(tr("Settings") + " · " + ShortcutKeys(ui.Cmd, ",")).OnClick(func() {
					defer app.Bump()
					app.openSettings(-1)
				})
				ui.Spacer()
				app.workspaceSelector()
			})
			app.workspaceConnectionStatus()
		})
	})
}

// sidebarInboxButton is the single unified Messages & Work items entry right
// beside the sidebar collapse icon, with a subtle badge when items wait.
func (app *App) sidebarInboxButton() {
	ui.DynamicOn(func() struct {
		active  bool
		waiting int
	} {
		app.track()
		active := app.Section == "Bots" && (app.Bots.Mode == "items" || app.Bots.Mode == "messages")
		return struct {
			active  bool
			waiting int
		}{
			active:  active,
			waiting: max(len(app.allWaitingThreads()), app.Bots.Feed.WaitingCount()),
		}
	}, func(st struct {
		active  bool
		waiting int
	}) {
		label := tr("Messages & Work items")
		tip := label
		if st.waiting > 0 {
			tip = label + " · " + fmt.Sprintf(tr("%d waiting"), st.waiting)
		}
		btn := widgets.Quiet().Key("sidebar-inbox").Label(label).Tooltip(tip).Checked(st.active).Style(
			style.Width(paneToggleSize), style.Height(paneToggleSize), style.Padding(0), style.Radius(8),
			style.Justify(style.Center), style.Align(style.Center), style.NoShrink(true), widgets.HoverColors,
		)
		fg := widgets.Muted
		if st.active {
			btn.Style(style.Background(widgets.NavigationSelection))
			fg = widgets.LinkInk
		}
		btn.Children(func() {
			widgets.Icon("message-circle", 16, fg)
			if st.waiting > 0 {
				ui.Box().Key("inbox-badge").Style(
					style.Position(style.Absolute), style.Top(5), style.Right(5),
					style.Width(7), style.Height(7), style.Radius(3.5),
					style.Background(widgets.WarnInk),
				).IgnoreInput(true)
			}
		})
		btn.OnClick(func() {
			if st.active {
				app.Bots.Feed.Reload()
				app.Bump()
				return
			}
			if st.waiting > 0 || (app.Bots.Mode != "items" && app.Bots.Mode != "messages") {
				app.Bots.Mode = "items"
			}
			app.Bots.Feed.Reset()
			app.Section = "Bots"
			app.closeMenus()
			app.Bump()
		})
	})
}

// Activity spans projects, including conversations hidden by the compact list.
func (app *App) sidebarActivity() {
	ui.Column().Style(style.Padding(0, 12, 0, 12)).Children(func() {
		widgets.SidebarActivity(func() ([]model.Thread, []model.Thread, []model.Thread) {
			app.track()
			return app.SidebarActivityThreads()
		}, 11, 8, widgets.Faint, func(th func() model.Thread) { app.renderThreadRow(th, sidebarRowActivity) })
	})
}

func (app *App) sidebarRecent() {
	recent := ui.NewMemoFunc(func() []model.Thread {
		app.track()
		return app.SidebarRecentThreads()
	}, nil)
	expanded := func() bool {
		app.revSignal().Get()
		return !app.RecentCollapsed
	}
	ui.Show(func() bool { return len(recent.Get()) > 0 }, func() {
		ui.Column().Key("recent").Style(style.Width(style.Fill), style.Margin(14, 0, 0, 0), style.Padding(0, 12, 0, 12), style.Gap(2), widgets.Disclosure).Children(func() {
			toggle := widgets.Quiet().Key("recent-toggle").
				Role(ui.RoleDisclosure).Expanded(expanded).Label(tr("Recent")).
				Style(style.Width(style.Fill), style.Height(24), style.Padding(0, 9, 0, 8), style.Gap(4), widgets.HoverColors)
			toggle.Children(func() {
				ui.Text(tr("Recent")).Style(widgets.EyebrowLabel(11), style.FontWeight(500), style.TextColor(widgets.Faint), style.Grow(1))
				widgets.Turn(widgets.Icon("chevron-right", 12, widgets.Faint).Key("chevron"), expanded, 90)
			})
			toggle.OnClick(func() {
				app.RecentCollapsed = !app.RecentCollapsed
				app.Bump()
			})
			widgets.SidebarRecentList(expanded, recent.Get, 2, func(th func() model.Thread) { app.renderThreadRow(th, sidebarRowRecent) })
		})
	})
}

func (app *App) sidebarProjectSnapshots(includeBots bool) []model.ProjectSnapshot {
	s := app.C.State()
	projects := make([]model.ProjectSnapshot, 0, len(s.Projects())+1)
	seen := map[string]bool{}
	botPaths := map[string]bool{}
	for _, b := range app.C.BotViews() {
		if b.HomePath != "" {
			botPaths[b.HomePath] = true
		}
	}
	for _, project := range s.Projects() {
		if !includeBots && botPaths[project.Path] {
			continue
		}
		threads := s.ProjectCache[project.Path]
		if project.Path == s.Cwd {
			threads = s.Threads()
		}
		projects = append(projects, model.ProjectSnapshot{Threads: threads})
		seen[project.Path] = true
	}
	if includeBots {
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
	}
	// Keep equal-time activity in project order, independent of selection.
	// Daily chats have no project row, so append their paths in stable order.
	paths := []string{}
	for path := range s.ProjectCache {
		if !seen[path] && (includeBots || !botPaths[path]) {
			paths = append(paths, path)
		}
	}
	if !seen[s.Cwd] && (includeBots || !botPaths[s.Cwd]) {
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
	return projects
}

func (app *App) SidebarActivityThreads() (waiting, running, completed []model.Thread) {
	return msgfmt.SidebarActivityThreads(app.sidebarProjectSnapshots(false), app.C.WaitingThreads().Has, app.C.DesktopThreadUnread)
}

func (app *App) SidebarRecentThreads() []model.Thread {
	return msgfmt.SidebarRecentThreads(app.sidebarProjectSnapshots(false), app.C.WaitingThreads().Has, app.C.DesktopThreadUnread)
}

func (app *App) allWaitingThreads() []model.Thread {
	waiting, _, _ := msgfmt.SidebarActivityThreads(app.sidebarProjectSnapshots(true), app.C.WaitingThreads().Has, app.C.DesktopThreadUnread)
	return waiting
}

// sidebarDivider draws the subtle hairline between the sidebar and main
// canvas, widening its hit target for smooth horizontal resizing.
func (app *App) sidebarDivider(side workspacePane) {
	divider := ui.Box().Key("sidebar-divider").Style(style.Width(5), style.Margin(0, -4, 0, 0), style.Height(style.Fill), style.NoShrink(true), style.Cursor(style.CursorResizeEW)).Label(tr("Resize sidebar"))
	widgets.ResizeDivider(divider, 0, side.dragging, func(dx float32) {
		app.sidebarWidth = min(max(side.width.Peek()+dx, 210), 380)
		app.Bump()
	})
}

func (app *App) nav(symbol, label string, active bool) ui.Element {
	b := widgets.Quiet().Label(label).Checked(active).Style(style.Height(34), style.Gap(10), style.FontSize(widgets.TypeUI), widgets.HoverColors)
	iconColor, weight := widgets.Muted, 400
	if active {
		b.Style(style.Background(widgets.NavigationSelection))
		iconColor, weight = widgets.LinkInk, 600
	}
	b.Children(func() {
		widgets.Icon(symbol, 16, iconColor)
		ui.Text(label).Style(style.Grow(1), style.TextColor(widgets.Ink), style.FontWeight(style.Weight(weight)), style.SingleLine(true), style.Ellipsis("…"))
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
	ui.ForStore(func() []agentui.Shortcut {
		app.track()
		st := app.C.State()
		threads := st.ProjectCache[p.Path]
		if st.Cwd == p.Path {
			threads = st.Threads()
		}
		return agentui.Pinned(st.AgentUIs, st.ReferenceSource, p.Path, threads)
	}, func(v agentui.Shortcut) string { return v.Page.ID }, func(row *ui.Store[agentui.Shortcut]) {
		title := func() string {
			if name := row.Get().Page.Title; name != "" {
				return name
			}
			return tr("Preview")
		}
		widgets.Quiet().Style(style.Width(style.Fill), style.Height(32), style.Gap(8), widgets.HoverColors).Label(title).Children(func() {
			widgets.Icon("code", 14, widgets.Muted)
			ui.Text(title).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"), style.FontSize(13))
		}).OnClick(func() {
			pin := row.Peek()
			t := app.C.ThreadWithID(pin.ThreadID)
			if len(agentui.Pinned([]agentui.Meta{pin.Page}, app.C.State().ReferenceSource, app.C.ThreadWorkspace(t.ID), []model.Thread{t})) == 0 {
				return
			}
			app.SelectThread(t)
			app.OpenPinned(pin.Page.ID)
		})
	})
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

	wrap := ui.Box().Style(style.Width(style.Fill))
	showActions := ui.NewSignal(false)
	wrap.OnHover(showActions.Set)
	wrap.ContextMenu(func(m *ui.Menu) { app.projectMenu(m, p) })
	wrap.Children(func() {
		row := widgets.Quiet().Key("open").Label(p.Name).Style(style.Width(style.Fill)).Style(style.Height(34)).Style(style.FontSize(13)).Style(style.Overflow(style.Clip))
		row.Children(func() {
			app.sidebarProjectIcon(p)
			ui.Box().Style(style.Grow(1), style.MinWidth(0), style.Overflow(style.Clip)).Children(func() {
				ui.Text(p.Name).Style(style.SingleLine(true), style.Ellipsis("…")).TooltipTruncated()
			})
			if p.Pinned {
				widgets.Icon("pin", 12, widgets.Faint)
			}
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
						widgets.RunningDot(16, widgets.Accent).Label(tr("Project activity: ") + p.Name)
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
	pinLabel := tr("Pin project")
	if p.Pinned {
		pinLabel = tr("Unpin project")
	}
	m.Item(pinLabel).OnClick(func() {
		defer app.Bump()
		app.C.ToggleProjectPin(p.Path)
	})
	m.Separator()
	// Archiving hides the project and archives its conversations while keeping
	// the Codex project trust configuration intact.
	m.Item(tr("Archive project")).OnClick(func() {
		defer app.Bump()
		app.C.ArchiveProject(p.Path)
	})
	m.Separator()
	m.Item(tr("Delete project")).Danger().OnClick(func() {
		name := p.Name
		if name == "" {
			name = p.Path
		}
		app.confirmDestructive(
			tr("Delete project"),
			fmt.Sprintf(tr("Remove “%s” and delete its saved conversations from Miya? Files on disk will not be deleted."), name),
			tr("Delete project"),
			func() { app.C.DeleteProject(p.Path) },
		)
	})
}

func (app *App) threadMenu(m *ui.Menu, t model.Thread) {
	m.Item(tr("Open in split pane")).OnClick(func() {
		app.OpenThreadInSplitPane(t)
	})
	if alts := app.alternateAgents(); len(alts) > 0 && t.ID != 0 {
		openReview := func(agentID string) {
			app.SelectThread(t)
			app.CrossReviewInSplitPaneWith(0, agentID)
		}
		if len(alts) == 1 {
			alt := alts[0]
			m.Item(fmt.Sprintf(tr("Cross-review in split pane (%s)"), model.AgentName(alt))).OnClick(func() {
				openReview(alt)
			})
		} else {
			m.Submenu(tr("Cross-review in split pane"), func(sub *ui.Menu) {
				for _, alt := range alts {
					alt := alt
					sub.Item(model.AgentName(alt)).OnClick(func() { openReview(alt) })
				}
			})
		}
	}
	m.Separator()
	if app.canTrackThread(t) {
		label := tr("Hand off to Miya")
		if cap := app.C.CollaborationCapabilities(); cap != nil && cap.TrackedID(app.C.State().ReferenceSource, t) != "" {
			label = tr("Update follow-through")
		}
		m.Item(label).OnClick(func() {
			defer app.Bump()
			app.SelectThread(t)
			app.openTrackThreadPopover(t)
		})
		m.Separator()
	}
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
		title := chattext.CleanDisplayTitle(appmodel.ThreadRefTitle(t))
		if title == "" {
			title = tr("this conversation")
		}
		app.confirmDestructive(
			tr("Delete conversation"),
			fmt.Sprintf(tr("Delete “%s”? This cannot be undone."), title),
			tr("Delete"),
			func() { app.C.DeleteThread(t) },
		)
	})
}

type sidebarRowOrigin uint8

const (
	sidebarRowProject sidebarRowOrigin = iota
	sidebarRowActivity
	sidebarRowRecent
)

func (app *App) threadVisibleInActivity(id int) bool {
	if id == 0 {
		return false
	}
	waiting, running, completed := app.SidebarActivityThreads()
	for _, list := range [][]model.Thread{waiting, running, completed} {
		for _, t := range list {
			if t.ID == id {
				return true
			}
		}
	}
	return false
}

func (app *App) threadVisibleInRecent(id int) bool {
	if id == 0 || app.RecentCollapsed {
		return false
	}
	for _, t := range app.SidebarRecentThreads() {
		if t.ID == id {
			return true
		}
	}
	return false
}

func (app *App) threadRow(thread func() model.Thread) { app.renderThreadRow(thread, sidebarRowProject) }

func (app *App) renderThreadRow(thread func() model.Thread, origin sidebarRowOrigin) {
	activity := origin == sidebarRowActivity
	id := ui.Untrack(thread).ID
	title := func() string {
		raw := thread().Title
		if cleaned := chattext.CleanDisplayTitle(raw); cleaned != "" {
			return cleaned
		}
		return raw
	}
	isCurrent := func() bool {
		app.revSignal().Get()
		return app.Section == "" && app.C.State().Active() == id
	}
	// Keep one primary blue selection highlight across the sidebar so the same
	// conversation never lights up in both Activity/Recent and Projects at once.
	selected := func() bool {
		if !isCurrent() {
			return false
		}
		switch origin {
		case sidebarRowRecent:
			return !app.threadVisibleInActivity(id)
		case sidebarRowProject:
			return !app.threadVisibleInActivity(id) && !app.threadVisibleInRecent(id)
		default:
			return true
		}
	}
	background := func(normal style.Color) style.Color {
		if selected() {
			return widgets.NavigationSelection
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
			// The "In progress" group already conveys running state, and the
			// currently open thread shows its primary running anchor in the main pane.
			if activity || isCurrent() {
				return ""
			}
			return "running"
		case !t.Busy && app.C.DesktopThreadUnread(t):
			return "unread"
		}
		return ""
	})

	detail := ui.NewMemo(func() string {
		if !activity {
			return ""
		}
		app.track()
		return app.C.WaitingThreads()[appmodel.DesktopUnreadKey(thread())]
	})
	wrap := ui.Box().Style(style.Width(style.Fill), widgets.RowMotion)
	hovered := ui.NewSignal(false)
	wrap.OnHover(hovered.Set)
	wrap.ContextMenu(func(m *ui.Menu) { app.threadMenu(m, thread()) })
	wrap.Children(func() {
		widgets.Quiet().Key("row").Label(title).Checked(selected).Style(style.Width(style.Fill), style.Height(func() float32 {
			if detail.Get() != "" {
				return 48
			}
			return 32
		}), style.FontSize(13), style.Overflow(style.Clip),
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
					widgets.Icon("clock", 15, widgets.Muted)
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
				ui.Column().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(2)).Children(func() {
					ui.Text(title).Style(style.SingleLine(true), style.Ellipsis("…"), style.TextColor(widgets.Ink), style.When(isCurrent, style.FontWeight(500))).TooltipTruncated()
					if activity {
						ui.Show(func() bool { return detail.Get() != "" }, func() {
							ui.Text(detail.Get).Style(style.SingleLine(true), style.Ellipsis("…"), style.FontSize(11), style.FontFeatures("tnum"), style.TextColor(widgets.Muted))
						})
					}
				})
			})
		}).OnClick(func() { app.SelectThread(thread()) })

		ui.Row().Key("status-actions").Style(style.Position(style.Absolute), style.Right(5), style.Top(4), style.Width(24), style.Height(24), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			ui.Show(func() bool { return !hovered.Get() }, func() {
				ui.DynamicOn(status.Get, func(value string) {
					switch value {
					case "waiting":
						widgets.SidebarWaitingDot(app.Dark, title())
					case "running":
						widgets.RunningDot(16, widgets.Accent).Key("running").Label(tr("Working…"))
					case "unread":
						widgets.SidebarUnreadDot(app.Dark, title())
					}
				})
			})
			more := widgets.Quiet().Key("more").Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Width(24), style.Height(24), style.PaddingX(4), style.Justify(style.Center),
				style.Background(func() style.Color { return background(widgets.Hover) })).Label(func() string {
				if hovered.Get() {
					return tr("Conversation actions")
				}
				return ""
			}).Tooltip(tr("More"))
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

// header is the title bar between the pane toggles: the title and the project
// shortcuts. It drags the window, and a double click zooms it.
// Each slot scopes its own reactivity so streaming tokens and state refreshes
// never unmount popovers anchored in the title bar.
func (app *App) header(side, tools workspacePane) {
	bar := ui.Current().TitleBar()
	ui.Row().Style(
		style.Height(func() float32 { return titleBarHeight(bar.Get()) }),
		style.NoShrink(true), style.Align(style.Center), style.Gap(6),
		style.PaddingLeft(func() float32 {
			closed := titleBarLeftInset(bar.Get()) + paneToggleSize + 8
			return 18 + (closed-18)*(1-side.fraction())
		}),
		style.PaddingRight(func() float32 {
			b := bar.Get()
			gap := float32(8)
			if b.Right > 0 {
				gap = captionControlsGap
			}
			return titleBarHeaderRightPadding(b, tools, gap)
		}),
	).DragWindow().Children(func() {
		ui.Text(func() string {
			app.track()
			if app.Section == "Bots" {
				switch app.Bots.Mode {
				case "items":
					return tr("Work items")
				case "messages":
					return tr("Messages")
				}
			}
			if app.Section != "" {
				return tr(app.Section)
			}
			if activeBot, inBot := app.chatBot(); inBot {
				return activeBot.Name
			}
			raw := strings.Join(strings.Fields(app.C.Current().Title), " ")
			if cleaned := chattext.CleanDisplayTitle(raw); cleaned != "" {
				return cleaned
			}
			return raw
		}).Style(style.FontSize(widgets.TypeTitle), style.FontWeight(600), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…")).TooltipTruncated()

		ui.DynamicOn(func() string {
			app.revSignal().Get()
			return app.Notice
		}, func(string) {
			app.headerNotice()
		})

		app.headerRightExtras()

		ui.Show(func() bool {
			app.revSignal().Get()
			return app.Section == "Bots" && (app.Bots.Mode == "items" || app.Bots.Mode == "messages")
		}, func() {
			ui.DynamicOn(func() struct {
				mode    string
				loading bool
			} {
				app.revSignal().Get()
				return struct {
					mode    string
					loading bool
				}{mode: app.Bots.Mode, loading: app.Bots.Feed.Loading()}
			}, func(st struct {
				mode    string
				loading bool
			}) {
				if st.mode == "items" {
					widgets.ToolButton("refresh", tr("Refresh")).Key("refresh-work").Disabled(st.loading).OnClick(func() {
						app.Bots.Feed.Reload()
						app.Bump()
					})
				}
				newBot := widgets.Quiet().Key("header-new-bot").Label(tr("New bot")).Style(
					style.Height(26), style.Padding(0, 9, 0, 8), style.Gap(4), style.Radius(7),
					style.BorderWidth(1), style.BorderColor(widgets.Border), style.Background(widgets.Panel),
					style.Hover(style.Background(widgets.Hover)), widgets.HoverColors, style.NoShrink(true),
				)
				newBot.Children(func() {
					widgets.Icon("plus", 13, widgets.Muted)
					ui.Text(tr("New bot")).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(widgets.Ink), style.SingleLine(true))
				}).OnClick(func() {
					app.ShowNewBot()
					app.Bump()
				})
			})
		})

		ui.Show(func() bool {
			app.revSignal().Get()
			return app.Section == ""
		}, func() {
			app.headerWaitingPill()
			app.headerTurnOutlineButton()
			widgets.ToolButton("search", tr("Search / Switch conversations")).Key("header-search").
				Tooltip(tr("Search / Switch conversations") + " · " + ShortcutKeys(ui.Cmd, "K")).
				OnClick(func() {
					app.openConversationSwitcher()
				})
			app.splitWorkspaceButton()
		})
	})
}

func (app *App) headerTurnOutlineButton() {
	ui.DynamicOn(func() int {
		app.track()
		t := app.C.Current()
		if t.ID == 0 {
			return 0
		}
		_, inBot := app.chatBot()
		return len(conversation.TurnOutlineFor(t, inBot))
	}, func(turns int) {
		if turns < 2 {
			return
		}
		widgets.ToolButton("book", tr("Conversation outline")).Key("header-outline").
			Tooltip(tr("Conversation outline") + " · " + ShortcutKeys(ui.Cmd|ui.Shift, "J")).
			OnClick(func() {
				app.openTurnOutline()
			})
	})
}

func (app *App) headerWaitingPill() {
	type waitingSummary struct {
		count     int
		otherNext bool
	}
	ui.DynamicOn(func() waitingSummary {
		app.track()
		waiting := app.allWaitingThreads()
		if len(waiting) == 0 {
			return waitingSummary{}
		}
		active := app.C.State().Active()
		other := false
		for _, t := range waiting {
			if t.ID != active {
				other = true
				break
			}
		}
		return waitingSummary{count: len(waiting), otherNext: other}
	}, func(w waitingSummary) {
		if w.count == 0 || !w.otherNext {
			return
		}
		label := fmt.Sprintf(tr("%d waiting"), w.count)
		btn := widgets.Quiet().Key("header-waiting").Label(tr("Next waiting conversation")).
			Tooltip(tr("Next waiting conversation") + " · " + ShortcutKeys(ui.Cmd, "J")).
			Style(
				style.Height(26), style.Padding(0, 9), style.Gap(6), style.Radius(13),
				style.Background(widgets.WarnBg), style.BorderWidth(1), style.BorderColor(widgets.WarnLine),
				style.NoShrink(true), widgets.HoverColors,
			)
		btn.Children(func() {
			widgets.SidebarWaitingDot(app.Dark, label)
			ui.Text(label).Style(style.FontSize(widgets.TypeCaption), style.FontWeight(500), style.TextColor(widgets.WarnInk), widgets.TabularNums, style.SingleLine(true))
		})
		btn.OnClick(func() {
			app.jumpToNextWaiting()
			app.Bump()
		})
	})
}

func (app *App) headerRightExtras() {
	type botBtnKey struct {
		show  bool
		botID string
	}
	ui.DynamicOn(func() botBtnKey {
		app.track()
		if app.Section != "" {
			return botBtnKey{}
		}
		if activeBot, inBot := app.chatBot(); inBot {
			return botBtnKey{show: true, botID: activeBot.ID}
		}
		return botBtnKey{}
	}, func(k botBtnKey) {
		if !k.show {
			return
		}
		widgets.ToolButton("settings", tr("Bot settings")).Key("bot-settings").OnClick(func() {
			defer app.Bump()
			app.ShowBotDetail(k.botID)
		})
	})

	app.headerTrackButtonSlot()
	app.headerRepoStatusSlot()
}

func (app *App) sectionView() {
	if app.Section == "Settings" {
		app.settingsView()
		return
	}

	scroll := ui.ScrollView().Key("section:"+app.Section).Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0))
	size := scroll.Size()
	scroll.Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(24, 28, 32, 28), style.Gap(20),
			style.When(func() bool {
				w := size.Get().Width
				return w > 0 && w < 620
			}, style.Padding(16, 16, 24, 16))).Children(func() {
			if app.Section != "Automations" && app.Section != "Bots" {
				ui.Text(tr(app.Section)).Style(widgets.DisplayTitle(26), style.SingleLine(true), style.Ellipsis("…"))
			}
			switch app.Section {
			case "Automations":
				ui.DynamicOn(func() [2]uint64 {
					app.track()
					return [2]uint64{app.revSignal().Get(), app.C.State().AutomationRevision}
				}, func([2]uint64) {
					app.automationsView()
				})
			case "Bots":
				ui.Dynamic(func() { app.track(); app.botsView() })
			case "Skills":
				ui.Dynamic(func() { app.track(); app.extensionSettings(true) })
			}
			if app.Section != "Automations" && app.Section != "Bots" {
				widgets.Quiet().Key("back").Style(style.AlignSelf(style.Start)).Children(func() { ui.Text(tr("Back to chat")) }).OnClick(func() {
					app.Section = ""
					app.Bump()
				})
			}
		})
	})
	widgets.ScrollbarsWhileScrolling(scroll)
}
