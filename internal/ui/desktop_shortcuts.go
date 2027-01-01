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
		{ui.Cmd, ui.KeyN, "N", "New thread", app.newProjectThread},
		{ui.Cmd, ui.KeyK, "K", "Search / Switch conversations", app.openConversationSwitcher},
		{ui.Cmd, ui.KeyF, "F", "Find in conversation", app.openFind},
		{ui.Cmd | ui.Shift, ui.KeyP, "P", "Command palette", app.openCommandPalette},
		{ui.Cmd, ui.KeyL, "L", "Focus message input", func() {
			app.Section = ""
			app.closeMenus()
			app.focusComposer = true
		}},
		{ui.Cmd, ui.KeyB, "B", "Show / Hide sidebar", app.toggleSidebar},
		{ui.Cmd | ui.Alt, ui.KeyB, "B", "Show / Hide right panel", app.toggleRightPanel},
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
		{ui.Cmd, ui.KeyD, "D", "Split pane right", func() { app.SplitActivePane(SplitHorizontal, 0) }},
		{ui.Cmd | ui.Shift, ui.KeyD, "D", "Split pane down", func() { app.SplitActivePane(SplitVertical, 0) }},
		{ui.Cmd | ui.Shift, ui.KeyW, "W", "Close active pane", app.CloseActivePane},
		{ui.Cmd, ui.KeyBracketRight, "]", "Focus next pane", func() { app.CyclePane(1) }},
		{ui.Cmd, ui.KeyBracketLeft, "[", "Focus previous pane", func() { app.CyclePane(-1) }},
		{0, ui.KeyF1, "F1", "Show shortcuts", func() { app.closeMenus(); app.ShortcutsOpen = true; app.Bump() }},
	}
}

func (app *App) toggleRightPanel() {
	p := app.Panel()
	if app.DismissAgentPage() || p.Visible {
		app.HidePanel(p)
	} else {
		app.openPanel(p)
	}
}

func (app *App) openFind() {
	if !app.inConversation() || app.C.Current().ID == 0 {
		return
	}
	app.closeMenus()
	app.Complete.Close()
	app.focusComposer = false
	app.FindInConversation()
}

func (app *App) registerDesktopShortcuts() {
	for _, shortcut := range app.desktopShortcuts() {
		ui.Shortcut(shortcut.mods, shortcut.key, func() { shortcut.run(); app.Bump() })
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

// platformShortcutText adapts shortcut hints written with macOS ⌘ to the
// active platform's command modifier (Ctrl+ on Windows and Linux).
func platformShortcutText(text string) string {
	if ui.Cmd == ui.Super {
		return text
	}
	return strings.ReplaceAll(text, "⌘", "Ctrl+")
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

type conversationSwitcher struct {
	Open     bool
	Query    string
	selected int
}

func (app *App) openConversationSwitcher() {
	app.closeMenus()
	app.Switcher = conversationSwitcher{Open: true}
	app.Bump()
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
	switcher := &app.Switcher
	open := app.boundBool(func() bool { return switcher.Open }, func(v bool) { switcher.Open = v })
	ui.DialogBase(open, func(backdrop, box ui.Element) {
		widgets.DialogMotion(backdrop, box)
		backdrop.Style(style.Background(style.RGBA(0, 0, 0, 0.30)))
		box.Key("conversation-switcher").Style(style.Direction(style.Vertical), style.Width(560), style.MaxWidth(style.Percent(90)), style.Padding(20), style.Gap(12), style.Background(widgets.Panel), style.BorderWidth(1), style.BorderColor(widgets.Border), style.Radius(14), style.TextColor(widgets.Ink))
		ui.Text(tr("Switch conversations")).Style(style.FontSize(18), style.FontWeight(600))

		query := ui.NewSignal(switcher.Query)
		selected := ui.NewSignal(0)
		choices := ui.NewMemoFunc(func() []appmodel.ThreadReference {
			app.track()
			return app.SwitcherChoices(query.Get())
		}, nil)
		input := ui.TextInput(query).Placeholder(tr("Search by title, project, or conversation ID"))
		input.Key("query").Style(style.Width(style.Fill)).Label(tr("Search all conversations")).AutoFocus()
		choose := func(choice appmodel.ThreadReference) {
			open.Set(false)
			app.SelectThread(choice.Thread)
		}
		input.OnSubmit(func() {
			results := choices.Get()
			if len(results) > 0 {
				choose(results[min(selected.Peek(), len(results)-1)])
			}
		})
		input.OnShortcut(ui.Cmd, ui.KeyK, func() { open.Set(false) })
		var list *ui.ListElement[appmodel.ThreadReference, int]
		for _, direction := range []struct {
			key  ui.Key
			step int
		}{{ui.KeyUp, -1}, {ui.KeyDown, 1}} {
			input.OnShortcut(0, direction.key, func() {
				if n := len(choices.Get()); n > 0 {
					index := (selected.Peek() + direction.step + n) % n
					selected.Set(index)
					if list != nil {
						list.ScrollTo(index, style.Center)
					}
				}
			})
		}
		input.OnChange(func() {
			switcher.Query = query.Peek()
			selected.Set(0)
			if list != nil {
				list.ScrollTo(0, style.Start)
			}
		})
		ui.Show(func() bool { return len(choices.Get()) > 0 }, func() {
			list = ui.List(choices, func(choice appmodel.ThreadReference) int { return choice.ID },
				func(choice appmodel.ThreadReference, r ui.ListRow) {
					row := widgets.Quiet().Key(choice.ID).Label(appmodel.ThreadRefTitle(choice.Thread)).
						Style(style.Direction(style.Vertical), style.Width(style.Fill), style.Height(56), style.Padding(8, 12), style.Gap(4), style.Align(style.Start),
							style.When(func() bool { return r.Index() == selected.Get() }, style.Background(widgets.Chosen)))
					row.Children(func() {
						ui.Text(appmodel.ThreadRefTitle(choice.Thread)).Style(style.Width(style.Fill), style.SingleLine(true), style.Ellipsis("…"))
						ui.Text(choice.ProjectName+" · "+model.AgentName(model.ThreadAgent(choice.Thread))).Style(style.FontSize(11), style.TextColor(widgets.Muted), style.SingleLine(true))
					})
					row.OnClick(func() { choose(choice) })
				}).RowHeight(56).Style(style.Width(style.Fill), style.Height(func() float32 { return float32(min(6, len(choices.Get())) * 56) }))
			list.Element.Key("results")
			ui.OnCleanup(func() { list = nil })
		}, func() {
			widgets.MutedText(tr("No matching conversations")).Style(style.Padding(16))
		})
		widgets.MutedText(tr("↑ ↓ Select · Enter Open · Esc Cancel")).Style(style.FontSize(11))
	})
}

func (app *App) shortcutHelpView() {
	open := app.boundBool(func() bool { return app.ShortcutsOpen }, func(v bool) { app.ShortcutsOpen = v })
	ui.DialogBase(open, func(backdrop, box ui.Element) {
		closeHelp := func() {
			app.ShortcutsOpen = false
			open.Set(false)
			app.Bump()
		}
		box.OnKey(func(k ui.KeyEvent) bool {
			if k.Key != ui.KeyEscape || k.Mods != 0 {
				return false
			}
			closeHelp()
			return true
		})
		widgets.DialogMotion(backdrop, box)
		backdrop.Style(style.Background(style.RGBA(0, 0, 0, 0.30)))
		box.Key("keyboard-shortcuts").Style(style.Direction(style.Vertical), style.Width(560), style.MaxWidth(style.Percent(90)), style.MaxHeight(style.Percent(85)), style.Padding(24), style.Gap(16), style.Background(widgets.Panel), style.BorderWidth(1), style.BorderColor(widgets.Border), style.Radius(14), style.TextColor(widgets.Ink))
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
			ui.Text(tr("Keyboard shortcuts")).Style(style.FontSize(18), style.FontWeight(600), style.Grow(1))
			widgets.ToolButton("x", tr("Close keyboard shortcuts")).Key("close").AutoFocus().OnClick(closeHelp)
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
	})

}
