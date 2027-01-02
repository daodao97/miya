package desktopui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	projectmodel "miya/internal/project/model"
	"miya/internal/service/workspaces"
	"miya/internal/widgets"
)

type desktopCommandPalette struct {
	Open  bool
	Query string

	source     paletteSource
	projects   []projectmodel.Project
	spaces     []workspaces.Workspace
	threads    []paletteThread
	scratch    []paletteThread
	items      []desktopPaletteItem
	matches    []desktopPaletteItem
	query      string
	selected   int
	queryInput *ui.Signal[string]
	list       *ui.ListElement[desktopPaletteItem, string]
}

type paletteSource struct {
	locale, workspace                string
	stop, attach, find, addWorkspace bool
}

// Compare only the conversation metadata that changes the results. A reply
// streaming into a conversation need not rebuild its search entry.
type paletteThread struct {
	id                                           int
	title, serverID, agent, project, projectName string
	activity                                     int64
}

const paletteRowHeight = 42

type desktopPaletteItem struct {
	id, title, detail, icon, keys string
	search, localizedSearch       string
	run                           func()
}

func (item desktopPaletteItem) displayTitle() string {
	if strings.HasPrefix(item.id, "thread:") {
		return item.title
	}
	if strings.HasPrefix(item.id, "workspace:") {
		name := strings.TrimPrefix(item.title, "Switch workspace: ")
		if item.id == "workspace:"+workspaces.Local {
			name = tr("This computer")
		}
		return fmt.Sprintf(tr("Switch workspace: %s"), name)
	}
	if strings.HasPrefix(item.id, "project:") {
		return fmt.Sprintf(tr("New thread in %s"), strings.TrimPrefix(item.title, "New thread in "))
	}
	if strings.HasPrefix(item.id, "cross-review:") {
		return fmt.Sprintf(tr("Cross-review in split pane (%s)"), strings.TrimPrefix(item.title, "Cross-review in split pane "))
	}
	if strings.HasPrefix(item.id, "handoff:") {
		return fmt.Sprintf(tr("Hand off to %s"), strings.TrimPrefix(item.title, "Hand off to "))
	}
	return tr(item.title)
}

func (item desktopPaletteItem) displayDetail() string {
	for _, kind := range []string{"Conversation", "Project"} {
		if suffix, ok := strings.CutPrefix(item.detail, kind+" · "); ok {
			return tr(kind) + " · " + suffix
		}
	}
	return tr(item.detail)
}

func (app *App) openCommandPalette() {
	app.closeMenus()
	app.focusComposer = false
	p := &app.CommandPalette
	if p.Open && p.queryInput != nil {
		p.queryInput.Set("")
		return
	}
	app.CommandPalette = desktopCommandPalette{Open: true}
	app.Bump()
}

// Match words independently, with ordered letters within each word, so both
// "open settings" and abbreviations such as "stng" find the same action.
func paletteMatches(text string, words [][]rune) bool {
	for _, letters := range words {
		i := 0
		for _, r := range text {
			if i < len(letters) && r == letters[i] {
				i++
			}
		}
		if i != len(letters) {
			return false
		}
	}
	return true
}

func (app *App) refreshCommandPalette() {
	p := &app.CommandPalette
	hub := app.EnsureDesktopWorkspaces()
	current := app.C.Current()
	inConversation := app.inConversation()
	source := paletteSource{
		locale: i18n.Locale(), workspace: hub.shownID(app),
		stop:         inConversation && current.Busy && !current.StopRequested,
		attach:       inConversation && !current.ReadOnly && !current.Loading,
		find:         inConversation && current.ID != 0,
		addWorkspace: hub.loadErr == nil,
	}
	projects := app.C.State().Projects()
	snapshots := app.C.ThreadRefProjects()
	p.scratch = p.scratch[:0]
	for _, project := range snapshots {
		for i := range project.Threads {
			t := &project.Threads[i]
			if t.ID != 0 {
				p.scratch = append(p.scratch, paletteThread{t.ID, t.Title, t.ServerID, t.Agent, project.Path, project.Name, t.LastActivityAt})
			}
		}
	}
	changed := p.items == nil || p.source != source || !slices.Equal(p.projects, projects) ||
		!slices.Equal(p.spaces, hub.Store.Items) || !slices.Equal(p.threads, p.scratch)
	if changed {
		p.source = source
		p.projects = append(p.projects[:0], projects...)
		p.spaces = append(p.spaces[:0], hub.Store.Items...)
		p.threads, p.scratch = p.scratch, p.threads
		app.buildCommandPalette(hub, switcherChoices(snapshots, ""))
	}
	if !changed && p.query == p.Query {
		return
	}
	var selectedID string
	if p.query == p.Query && p.selected < len(p.matches) {
		selectedID = p.matches[p.selected].id
	}
	p.query = p.Query
	clear(p.matches)
	p.matches = p.matches[:0]
	p.selected = 0
	var words [][]rune
	for _, word := range strings.Fields(strings.ToLower(p.query)) {
		words = append(words, []rune(word))
	}
	for _, item := range p.items {
		if paletteMatches(item.search, words) || paletteMatches(item.localizedSearch, words) {
			if item.id == selectedID {
				p.selected = len(p.matches)
			}
			p.matches = append(p.matches, item)
		}
	}
}

func (app *App) buildCommandPalette(hub *DesktopWorkspaces, threads []appmodel.ThreadReference) {
	p := &app.CommandPalette
	clear(p.items)
	p.items = p.items[:0]
	add := func(item desktopPaletteItem) {
		item.search = strings.ToLower(item.title + " " + item.detail + " " + item.search)
		item.title, item.detail = item.displayTitle(), item.displayDetail()
		item.localizedSearch = strings.ToLower(item.title + " " + item.detail + " " + item.localizedSearch)
		p.items = append(p.items, item)
	}
	for _, binding := range app.desktopShortcuts() {
		if binding.mods == ui.Cmd|ui.Shift && binding.key == ui.KeyP {
			continue
		}
		if binding.key == ui.KeyPeriod && !p.source.stop {
			continue
		}
		if binding.key == ui.KeyO && !p.source.attach {
			continue
		}
		if binding.key == ui.KeyF && !p.source.find {
			continue
		}
		add(desktopPaletteItem{
			id:    fmt.Sprintf("shortcut:%d:%d", binding.mods, binding.key),
			title: binding.title, detail: "Command", icon: "chevron-right",
			keys: ShortcutKeys(binding.mods, binding.name), run: binding.run,
		})
	}
	add(desktopPaletteItem{id: "automations", title: "Open automations", detail: "Command", icon: "clock", run: app.ShowAutomations})
	add(desktopPaletteItem{id: "skills", title: "Open skills", detail: "Command", icon: "stack-2", run: func() { app.extensions.invalidate(); app.Section = "Skills" }})
	add(desktopPaletteItem{id: "add-project", title: "Add project…", detail: "Command", icon: "folder-plus", run: app.OpenProjectDialog})
	if len(app.C.AvailableAgents()) >= 2 {
		add(desktopPaletteItem{
			id: "compare-agents", title: "Compare agents side by side…", detail: "Command", icon: "apps",
			search: "arena compare parallel dual split agents", localizedSearch: tr("Compare agents side by side…"),
			run: app.OpenCompareAgents,
		})
	}
	for _, alt := range app.alternateAgents() {
		alt := alt
		name := model.AgentName(alt)
		add(desktopPaletteItem{
			id: "cross-review:" + alt, title: "Cross-review in split pane " + name, detail: "Command", icon: "file-diff",
			search: name + " cross review split", localizedSearch: name,
			run: func() { app.CrossReviewInSplitPaneWith(0, alt) },
		})
		if p.source.find {
			add(desktopPaletteItem{
				id: "handoff:" + alt, title: "Hand off to " + name, detail: "Command", icon: "arrow-up-right",
				search: name + " handoff reference", localizedSearch: name,
				run: func() { app.HandoffToAgent(alt) },
			})
		}
	}
	for _, kind := range []surfaceKind{SurfaceFiles, surfaceDiff, surfaceBrowser, SurfaceRuntime} {
		title := map[surfaceKind]string{SurfaceFiles: "Open files", surfaceDiff: "Git", surfaceBrowser: "Open browser", SurfaceRuntime: "Open background tasks"}[kind]
		item := desktopPaletteItem{id: fmt.Sprintf("panel:%d", kind), title: title, detail: "Panel", icon: kind.icon(), run: func() {
			app.openSurface(app.Panel(), kind)
		}}
		if kind == surfaceDiff {
			item.search, item.localizedSearch = "Open review Worktrees", tr("Open review")+" "+tr("Worktrees")
		}
		add(item)
	}
	if p.source.addWorkspace {
		add(desktopPaletteItem{id: "add-workspace", title: "Add remote workspace…", detail: "Workspace", icon: "server", run: func() {
			hub.openAddWorkspace(app)
		}})
		add(desktopPaletteItem{id: "manage-computers", title: "Manage paired computers…", detail: "Workspace", icon: "settings", run: func() {
			app.manageComputers(hub.shownID(app))
		}})
	}
	for _, workspace := range p.spaces {
		if workspace.ID == p.source.workspace || workspace.AgentOnly() {
			continue
		}
		add(desktopPaletteItem{id: "workspace:" + workspace.ID, title: "Switch workspace: " + workspace.Name, detail: "Workspace", icon: workspaceIcon(workspace), run: func() {
			hub.ChooseWorkspace(app, workspace)
		}})
	}
	for _, project := range p.projects {
		add(desktopPaletteItem{id: "project:" + project.Path, title: "New thread in " + project.Name, detail: "Project · " + project.Path, icon: "folder", run: func() { app.newThreadIn(project) }})
	}
	for _, choice := range threads {
		id := choice.ID
		add(desktopPaletteItem{id: fmt.Sprintf("thread:%d", id), title: appmodel.ThreadRefTitle(choice.Thread), detail: "Conversation · " + choice.ProjectName + " · " + model.AgentName(model.ThreadAgent(choice.Thread)), icon: "message-circle", run: func() {
			if thread := app.C.ThreadWithID(id); thread.ID != 0 {
				app.SelectThread(thread)
			}
		}})
	}
}

func (app *App) commandPaletteView() {
	p := &app.CommandPalette
	open := app.boundBool(func() bool { return p.Open }, func(v bool) { p.Open = v })
	closePalette := func() { open.Set(false) }
	ui.Watch(open.Get, func(on, wasOpen bool) {
		if !on && wasOpen && app.inConversation() && !app.Finding() && !app.ProjectDialog && !app.WorkspaceHub.Open && app.WorkspaceHub.computers == nil {
			app.focusComposer = true
			app.Bump()
		}
	})
	ui.DialogBase(open, func(backdrop, box ui.Element) {
		widgets.DialogMotion(backdrop, box)
		backdrop.Style(s.Background(s.RGBA(0, 0, 0, 0.30)), s.Justify(s.Start), s.Padding(78, 0, 0, 0))
		box.Key("command-palette").Style(s.Width(640), s.MaxWidth(s.Percent(90)), s.MaxHeight(s.Percent(80)), s.Background(widgets.Panel), s.BorderWidth(1), s.BorderColor(widgets.Border), s.Radius(14), s.Overflow(s.Clip), s.TextColor(widgets.Ink))

		query := ui.NewSignal(p.Query)
		p.queryInput = query
		ui.OnCleanup(func() {
			if p.queryInput == query {
				p.queryInput = nil
			}
		})
		items := ui.NewSignalFunc([]desktopPaletteItem(nil), nil)
		selected := ui.NewSignal(0)
		var input *ui.TextInputElement

		ui.Row().Style(s.Width(s.Fill), s.Padding(16, 20), s.Gap(12), s.Align(s.Center), s.BorderColor(widgets.Line), s.BorderWidth(0, 0, 1, 0)).Children(func() {
			widgets.Icon("search", 18, widgets.Muted)
			input = ui.TextInputBase(query).Placeholder(tr("Search commands, conversations, or workspaces…"))
			input.Key("command-query").Style(s.Grow(1), s.MinWidth(0), s.FontSize(15)).Label(tr("Search commands")).AutoFocus().
				Role(ui.RoleComboBox).HasPopup(ui.PopupListBox).Expanded(func() bool { return len(items.Get()) > 0 })
			ui.Text("Esc").Style(s.FontSize(11), s.TextColor(widgets.Faint))
		})
		run := func(item desktopPaletteItem) {
			closePalette()
			item.run()
			app.Bump()
		}
		choose := func(index int) {
			p.selected = index
			selected.Set(index)
			if p.list != nil {
				p.list.ScrollTo(index, s.Center)
			}
		}
		input.OnSubmit(func() {
			results := items.Peek()
			if len(results) != 0 {
				run(results[selected.Peek()])
			}
		})
		input.OnShortcut(ui.Cmd|ui.Shift, ui.KeyP, closePalette)
		for _, direction := range []struct {
			key  ui.Key
			step int
		}{{ui.KeyUp, -1}, {ui.KeyDown, 1}} {
			input.OnShortcut(0, direction.key, func() {
				if n := len(items.Peek()); n != 0 {
					choose(max(0, min(n-1, selected.Peek()+direction.step)))
				}
			})
		}
		ui.WatchFunc(func() []desktopPaletteItem {
			app.track()
			// Refresh uses ordinary model fields in its cache. The result
			// handed to the retained list must own its backing array.
			return paletteResults(app, query.Get())
		}, func(results, _ []desktopPaletteItem) {
			items.Set(results)
			selected.Set(p.selected)
		}, func(a, b []desktopPaletteItem) bool {
			return slices.EqualFunc(a, b, func(a, b desktopPaletteItem) bool {
				return a.id == b.id && a.title == b.title && a.detail == b.detail && a.icon == b.icon && a.keys == b.keys
			})
		})
		ui.Show(func() bool { return len(items.Get()) == 0 }, func() {
			ui.Column().Key("command-options").Style(s.Height(paletteRowHeight+12), s.Padding(6)).Children(func() {
				ui.Text(tr("No matching commands or conversations")).Style(s.FontSize(13), s.TextColor(widgets.Muted), s.Padding(14))
			})
		}, func() {
			p.list = ui.List(items, func(it desktopPaletteItem) string { return it.id }, func(item desktopPaletteItem, r ui.ListRow) {
				isSelected := func() bool { return r.Index() == selected.Get() }
				row := ui.Row().Key(item.id).Label(item.title).Tooltip(item.title+" · "+item.detail).
					Style(s.Height(paletteRowHeight), s.Padding(0, 12), s.Gap(10), s.Radius(7), s.Align(s.Center), s.Cursor(s.CursorPointer),
						s.Hover(s.Background(widgets.Hover)), s.When(isSelected, s.Background(widgets.Chosen))).
					Role(ui.RoleOption).KeepFocus().AccessSelected(isSelected)
				row.OnPointerMove(func(_, _ float32) {
					index := r.Index()
					p.selected = index
					selected.Set(index)
				})
				ui.Watch(isSelected, func(on, _ bool) {
					if on {
						input.ActiveDescendant(row)
					}
				})
				row.Children(func() {
					widgets.Icon(item.icon, 16, widgets.Muted)
					ui.Text(item.title).Style(s.FontSize(13), s.FontWeight(500), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
					ui.Text(item.detail).Style(s.FontSize(11), s.TextColor(widgets.Faint), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
					ui.Spacer()
					if item.keys != "" {
						ui.Text(item.keys).Style(s.FontSize(11), s.TextColor(widgets.Muted), s.NoShrink(true))
					}
				})
				row.OnClick(func() { run(item) })
			}).RowHeight(paletteRowHeight).Role(ui.RoleListBox).
				Style(s.Height(func() float32 { return float32(min(len(items.Get())*paletteRowHeight+12, 336)) }), s.Padding(6))
			p.list.Element.Key("command-options")
			input.Controls(p.list.Element)
			ui.OnCleanup(func() { p.list = nil })
		})
		ui.Text(tr("↑ ↓ Navigate · Enter Run")).Style(s.FontSize(11), s.TextColor(widgets.Muted), s.Padding(10, 20), s.BorderColor(widgets.Line), s.BorderWidth(1, 0, 0, 0))
	})
}

func paletteResults(app *App, query string) []desktopPaletteItem {
	p := &app.CommandPalette
	p.Query = query
	app.refreshCommandPalette()
	return slices.Clone(p.matches)
}
