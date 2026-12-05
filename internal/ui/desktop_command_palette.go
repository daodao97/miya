package desktopui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/i18n"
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

	source   paletteSource
	projects []projectmodel.Project
	spaces   []workspaces.Workspace
	threads  []paletteThread
	scratch  []paletteThread
	items    []desktopPaletteItem
	matches  []desktopPaletteItem
	query    string
	selected int
	list     ui.ListState
	pointer  [2]float32
}

type paletteSource struct {
	locale, workspace          string
	stop, attach, addWorkspace bool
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
			name = tr("Local")
		}
		return fmt.Sprintf(tr("Switch workspace: %s"), name)
	}
	if strings.HasPrefix(item.id, "project:") {
		return fmt.Sprintf(tr("New thread in %s"), strings.TrimPrefix(item.title, "New thread in "))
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
	app.CommandPalette = desktopCommandPalette{Open: true}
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
	p.list.ScrollIntoView(p.selected)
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
		add(desktopPaletteItem{
			id:    fmt.Sprintf("shortcut:%d:%d", binding.mods, binding.key),
			title: binding.title, detail: "Command", icon: "chevron-right",
			keys: ShortcutKeys(binding.mods, binding.name), run: binding.run,
		})
	}
	add(desktopPaletteItem{id: "automations", title: "Open automations", detail: "Command", icon: "clock", run: app.ShowAutomations})
	add(desktopPaletteItem{id: "skills", title: "Open skills", detail: "Command", icon: "stack-2", run: func() { app.Section = "Skills" }})
	add(desktopPaletteItem{id: "add-project", title: "Add project…", detail: "Command", icon: "folder-plus", run: app.OpenProjectDialog})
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
			hub.CancelConnection()
			hub.from = app
			hub.Open, hub.name, hub.link, hub.editID, hub.Err = true, "", "", "", ""
		}})
	}
	for _, workspace := range p.spaces {
		if workspace.ID == p.source.workspace {
			continue
		}
		add(desktopPaletteItem{id: "workspace:" + workspace.ID, title: "Switch workspace: " + workspace.Name, detail: "Workspace", icon: "device-desktop", run: func() {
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

func (app *App) commandPaletteView(c *ui.Context) {
	p := &app.CommandPalette
	if !p.Open {
		return
	}
	ran := false
	ui.DialogBase(c.Key("command-palette"), &p.Open, func(backdrop, box ui.Element) {
		widgets.DialogMotion(c, backdrop, box)
		backdrop.Background(ui.RGBA(0, 0, 0, 0.30)).Justify(ui.Start).Padding(78, 0, 0, 0)
		box.Width(640).MaxWidthPercent(90).MaxHeightPercent(80).Background(widgets.Panel).Border(1, widgets.Border).Radius(14).Clip().TextColor(widgets.Ink)
		var input ui.Element
		ui.Row(c).FillWidth().Padding(16, 20).Gap(12).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(widgets.Line).Children(func() {
			widgets.Icon(c, "search", 18, widgets.Muted)
			input = ui.TextInputBase(c.Key("command-query"), &p.Query).
				Grow(1).MinWidth(0).FontSize(15).Label(tr("Search commands")).Placeholder(tr("Search commands, conversations, or workspaces…")).AutoFocus().
				Role(ui.RoleComboBox).HasPopup(ui.PopupListBox)
			ui.Text(c, "Esc").FontSize(11).TextColor(widgets.Faint)
		})
		if input.Shortcut(ui.Cmd|ui.Shift, ui.KeyP) {
			p.Open = false
		}
		// Flush the field's bound edit before finding matches for this pass.
		input.Changed()
		app.refreshCommandPalette()
		items := p.matches
		input.Expanded(len(items) > 0)
		if p.Open && len(items) > 0 {
			before := p.selected
			switch {
			case input.Shortcut(0, ui.KeyDown):
				p.selected = min(p.selected+1, len(items)-1)
			case input.Shortcut(0, ui.KeyUp):
				p.selected = max(0, p.selected-1)
			}
			if p.selected != before {
				p.list.ScrollIntoView(p.selected)
			}
			if input.Submitted() {
				p.Open = false
				ran = true
				items[p.selected].run()
			}
		}
		if len(items) == 0 {
			ui.Column(c.Key("command-options")).Height(paletteRowHeight + 12).Padding(6).Children(func() {
				ui.Text(c, tr("No matching commands or conversations")).FontSize(13).TextColor(widgets.Muted).Padding(14)
			})
		} else {
			p.list.RowHeight = paletteRowHeight
			p.list.Key = func(i int) any { return items[i].id }
			list := ui.List(c.Key("command-options"), &p.list, len(items), func(i int) {
				item := items[i]
				row := ui.Row(c.Key(item.id)).Label(item.title).Tooltip(item.title+" · "+item.detail).
					Height(paletteRowHeight).PaddingX(12).Gap(10).Radius(7).AlignItems(ui.Center).Cursor(ui.CursorPointer).
					Role(ui.RoleOption).PositionInSet(i+1, len(items)).KeepFocus()
				if row.Hovered() {
					x, y, _ := row.PointerPosition()
					bounds := row.Bounds()
					point := [2]float32{bounds.X + x, bounds.Y + y}
					if p.pointer != point {
						p.pointer, p.selected = point, i
					}
					row.Background(widgets.Hover)
				}
				if i == p.selected {
					row.Background(widgets.Chosen).AccessSelected(true)
					input.ActiveDescendant(row)
				}
				row.Children(func() {
					widgets.Icon(c, item.icon, 16, widgets.Muted)
					ui.Text(c, item.title).FontSize(13).FontWeight(500).MinWidth(0).SingleLine().Ellipsis("…")
					ui.Text(c, item.detail).FontSize(11).TextColor(widgets.Faint).MinWidth(0).SingleLine().Ellipsis("…")
					ui.Spacer(c)
					if item.keys != "" {
						ui.Text(c, item.keys).FontSize(11).TextColor(widgets.Muted).Shrink(0)
					}
				})
				row.OnClick(func() {
					if p.Open {
						p.Open = false
						item.run()
					}
				})
			}).Role(ui.RoleListBox).Height(float32(min(len(items)*paletteRowHeight+12, 336))).Padding(6)
			input.Controls(list)
		}
		ui.Text(c, tr("↑ ↓ Navigate · Enter Run")).FontSize(11).TextColor(widgets.Muted).Padding(10, 20).BorderWidth(1, 0, 0, 0).BorderColor(widgets.Line)
	})
	if !p.Open && !ran && app.inConversation() {
		app.focusComposer = true
	}
}
