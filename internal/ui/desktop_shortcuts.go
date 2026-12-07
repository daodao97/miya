package desktopui

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

type desktopShortcut struct {
	mods  ui.Modifiers
	key   ui.Key
	name  string
	title string
	run   func()
}

// The help panel and keyboard handlers use the same bindings. Editing keys
// (copy, paste, undo, save, selection) stay with the focused input/editor.
func (app *App) desktopShortcuts() []desktopShortcut {
	return []desktopShortcut{
		{ui.Cmd, ui.KeyN, "N", "New thread", app.newThread},
		{ui.Cmd, ui.KeyK, "K", "Search / Switch conversations", app.openConversationSwitcher},
		{ui.Cmd | ui.Shift, ui.KeyP, "P", "Command palette", app.openCommandPalette},
		{ui.Cmd, ui.KeyL, "L", "Focus message input", func() {
			app.Section = ""
			app.closeMenus()
			app.focusComposer = true
		}},
		{ui.Cmd, ui.KeyB, "B", "Show / Hide sidebar", func() { app.Sidebar = !app.Sidebar }},
		{ui.Cmd | ui.Alt, ui.KeyB, "B", "Show / Hide right panel", func() {
			p := app.Panel()
			if p.Visible {
				app.HidePanel(p)
			} else {
				app.openPanel(p)
			}
		}},
		{ui.Cmd, ui.KeyComma, ",", "Open settings", func() { app.openSettings(-1) }},
		{ui.Cmd | ui.Shift, ui.KeyT, "T", "Open terminal", func() {
			app.closeMenus()
			app.Section = ""
			app.openSurface(app.Panel(), SurfaceTerminal)
		}},
		{ui.Cmd | ui.Shift, ui.KeyO, "O", "Add attachment", func() {
			if app.inConversation() && !app.C.Current().ReadOnly && !app.C.Current().Loading {
				app.attachFiles()
			}
		}},
		{ui.Ctrl, ui.KeyTab, "Tab", "Next conversation in project", func() { app.cycleConversation(1) }},
		{ui.Ctrl | ui.Shift, ui.KeyTab, "Tab", "Previous conversation in project", func() { app.cycleConversation(-1) }},
		{ui.Cmd, ui.KeyPeriod, ".", "Stop current response", func() {
			if t := app.C.Current(); app.inConversation() && t.Busy && !t.StopRequested {
				app.C.Stop()
			}
		}},
		{0, ui.KeyF1, "F1", "Show shortcuts", func() { app.closeMenus(); app.ShortcutsOpen = true }},
	}
}

func (app *App) registerDesktopShortcuts() {
	c := ui.Current()
	for _, shortcut := range app.desktopShortcuts() {
		// TODO(mygo 1.0): c.OnShortcut is gone: ui.Shortcut(mods, key, fn), for as long as the component is shown; for the keys while the focus is inside an element, el.OnShortcut(mods, key, fn)
		c.OnShortcut(shortcut.mods, shortcut.key, shortcut.run)
	}
}

func ShortcutKeys(mods ui.Modifiers, key string) string {
	var parts []string
	if mods&ui.Ctrl != 0 {
		parts = append(parts, "Ctrl")
	}
	if mods&ui.Alt != 0 {
		if ui.Cmd == ui.Super {
			parts = append(parts, "Option")
		} else {
			parts = append(parts, "Alt")
		}
	}
	if mods&ui.Shift != 0 {
		parts = append(parts, "Shift")
	}
	if mods&ui.Super != 0 {
		parts = append(parts, "⌘")
	}
	return strings.Join(append(parts, key), "+")
}

func (app *App) cycleConversation(step int) {
	threads := msgfmt.DisplayedThreads(app.C.State().Threads(), true)
	if len(threads) == 0 {
		return
	}
	index := -1
	for i, thread := range threads {
		if thread.ID == app.C.State().Active() {
			index = i
			break
		}
	}
	if index < 0 {
		index = 0
		if step < 0 {
			index = len(threads) - 1
		}
	} else {
		index = (index + step + len(threads)) % len(threads)
	}
	app.SelectThread(threads[index])
}

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
type conversationSwitcher struct {
	Open     bool
	Query    string
	selected int
	list     ui.ListState
}

func (app *App) openConversationSwitcher() {
	app.closeMenus()
	app.Switcher = conversationSwitcher{Open: true}
}

// Search only metadata, including conversations whose first send is still
// starting and has not received a backend session ID yet.
func (app *App) SwitcherChoices(query string) []appmodel.ThreadReference {
	return switcherChoices(app.C.ThreadRefProjects(), query)
}

func switcherChoices(projects []model.ProjectSnapshot, query string) []appmodel.ThreadReference {
	query = strings.ToLower(strings.TrimSpace(query))
	var choices []appmodel.ThreadReference
	seen := map[int]bool{}
	for _, project := range projects {
		name := textutil.FirstNonEmpty(project.Name, filepath.Base(project.Path))
		for _, thread := range project.Threads {
			if thread.ID == 0 || seen[thread.ID] {
				continue
			}
			seen[thread.ID] = true
			if query != "" && !strings.Contains(strings.ToLower(appmodel.ThreadRefTitle(thread)+"\n"+thread.ServerID+"\n"+name), query) {
				continue
			}
			choices = append(choices, appmodel.ThreadReference{Thread: thread, ProjectName: name})
		}
	}
	sort.SliceStable(choices, func(i, j int) bool { return choices[i].LastActivityAt > choices[j].LastActivityAt })
	return choices
}

func (app *App) conversationSwitcherView() {
	c := ui.Current()
	s := &app.Switcher
	// TODO(mygo 1.0): ui.DialogBase takes a signal in 1.0, not a pointer: keep s.Open in a *ui.Signal and pass it
	ui.DialogBase(&s.Open, func(backdrop, box ui.Element) {
		widgets.DialogMotion(backdrop, box)
		backdrop.Background(style.RGBA(0, 0, 0, 0.30))
		box.Column().Width(560).MaxWidthPercent(90).Padding(20).Gap(12).Background(widgets.Panel).Border(1, widgets.Border).Radius(14).TextColor(widgets.Ink)
		ui.Text(tr("Switch conversations")).Style(style.FontSize(18), style.FontWeight(600))
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep s.Query in a *ui.Signal and pass it
		input := ui.TextInput(&s.Query).Placeholder(tr("Search by title, project, or conversation ID")).Key("query").Style(style.Width(style.Fill)).Label(tr("Search all conversations")).AutoFocus()
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		if input.Changed() {
			s.selected = 0
			s.list.ScrollTo(0, style.Start)
		}
		choices := app.SwitcherChoices(s.Query)
		s.selected = max(0, min(s.selected, len(choices)-1))
		choose := func(index int) {
			s.Open = false
			app.SelectThread(choices[index].Thread)
		}
		// TODO(mygo 1.0): an element's shortcuts are .OnShortcut(mods, key, fn) in 1.0, or .OnKey(func(ev ui.KeyEvent) bool { … }) returning whether it took the key; window-wide, ui.Shortcut(mods, key, fn)
		if input.Shortcut(ui.Cmd, ui.KeyK) {
			s.Open = false
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(choices) > 0 {
			for _, key := range []ui.Key{ui.KeyUp, ui.KeyDown} {
				if input.Shortcut(0, key) {
					step := 1
					if key == ui.KeyUp {
						step = -1
					}
					s.selected = (s.selected + step + len(choices)) % len(choices)
					s.list.ScrollIntoView(s.selected)
				}
			}
			input.OnSubmit(func() {
				choose(s.selected)
			})
			s.list.Key = func(i int) any { return choices[i].ID }
			// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
			// TODO(mygo 1.0): .Height(float32(min(6, len(choices)) * 56)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.List(&s.list, len(choices), func(i int) {
				choice := choices[i]
				// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
				row := widgets.Quiet(c.Key(choice.ID)).Column().FillWidth().Height(56).Padding(8, 12).Gap(4).AlignItems(style.Start).Label(appmodel.ThreadRefTitle(choice.Thread))
				if i == s.selected {
					row.Background(widgets.Chosen)
				}
				row.Children(func() {
					ui.Text(appmodel.ThreadRefTitle(choice.Thread)).Style(style.Width(style.Fill), style.SingleLine(true), style.Ellipsis("…"))
					ui.Text(choice.ProjectName+" · "+model.AgentName(model.ThreadAgent(choice.Thread))).Style(style.FontSize(11), style.TextColor(widgets.Muted), style.SingleLine(true))
				})
				if row.Clicked() {
					choose(i)
				}
			}).Key("results").
				Style(style.Width(style.Fill), style.Height(float32(min(6, len(choices))*56)))
		} else {
			widgets.MutedText(tr("No matching conversations")).Padding(16)
		}
		widgets.MutedText(tr("↑ ↓ Select · Enter Open · Esc Cancel")).FontSize(11)
	}).Key("conversation-switcher")

}

func (app *App) shortcutHelpView() {
	c := ui.Current()
	// TODO(mygo 1.0): ui.DialogBase takes a signal in 1.0, not a pointer: keep app.ShortcutsOpen in a *ui.Signal and pass it
	ui.DialogBase(&app.ShortcutsOpen, func(backdrop, box ui.Element) {
		widgets.DialogMotion(backdrop, box)
		backdrop.Background(style.RGBA(0, 0, 0, 0.30))
		box.Column().Width(560).MaxWidthPercent(90).MaxHeightPercent(85).Padding(24).Gap(16).Background(widgets.Panel).Border(1, widgets.Border).Radius(14).TextColor(widgets.Ink)
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
			ui.Text(tr("Keyboard shortcuts")).Style(style.FontSize(18), style.FontWeight(600), style.Grow(1))
			// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
			if widgets.ToolButton(c.Key("close"), "x", tr("Close keyboard shortcuts")).Clicked() {
				app.ShortcutsOpen = false
			}
		})
		ui.ScrollView().Key("bindings").Style(style.Width(style.Fill), style.MaxHeight(440), style.MinHeight(0)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(12)).Children(func() {
				row := func(title, keys string) {
					ui.Row().Style(style.Width(style.Fill), style.Gap(16)).Children(func() {
						ui.Text(title).Style(style.Grow(1))
						ui.Text(keys).Style(style.TextColor(widgets.Muted), style.NoShrink(true))
					})
				}
				for _, shortcut := range app.desktopShortcuts() {
					row(tr(shortcut.title), ShortcutKeys(shortcut.mods, shortcut.name))
				}
				row(tr("Send / Add to queue"), "Enter")
				row(tr("Insert a new line"), "Shift+Enter")
				row(tr("Send / Steer current response"), ShortcutKeys(ui.Cmd, "Enter"))
				row(tr("Close dialog / Dismiss suggestions"), "Esc")
			})
		})
	}).Key("keyboard-shortcuts")

}
