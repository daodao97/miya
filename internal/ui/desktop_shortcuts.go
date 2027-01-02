package desktopui

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	conversation "miya/internal/chat/view"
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
		{ui.Cmd, ui.KeyJ, "J", "Next waiting conversation", app.jumpToNextWaiting},
		{ui.Cmd | ui.Shift, ui.KeyJ, "J", "Jump to turn", app.openTurnOutline},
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

func (app *App) jumpToNextWaiting() {
	waiting := app.allWaitingThreads()
	if len(waiting) == 0 {
		if cap := app.C.CollaborationCapabilities(); cap != nil && len(cap.Operations) > 0 {
			app.Bots.Mode = "items"
			app.Section = "Bots"
			app.closeMenus()
		}
		return
	}
	active := app.C.State().Active()
	next := waiting[0]
	for i, t := range waiting {
		if t.ID == active {
			next = waiting[(i+1)%len(waiting)]
			break
		}
	}
	app.Section = ""
	app.closeMenus()
	app.SelectThread(next)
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

func (app *App) openTurnOutline() {
	if !app.inConversation() || app.C.Current().ID == 0 {
		return
	}
	_, inBot := app.chatBot()
	if len(conversation.TurnOutlineFor(app.C.Current(), inBot)) == 0 {
		return
	}
	app.closeMenus()
	app.TurnOutlineOpen = true
	app.Bump()
}

// Search metadata and loaded message content so users can find conversations
// by discussed errors, symbols, or decisions as well as titles and projects.
func (app *App) SwitcherChoices(query string) []appmodel.ThreadReference {
	matches := switcherMatches(app.C.ThreadRefProjects(), query)
	out := make([]appmodel.ThreadReference, len(matches))
	for i, m := range matches {
		out[i] = m.Ref
	}
	return out
}

type switcherMatch struct {
	Ref     appmodel.ThreadReference
	Snippet string
	score   int
}

func switcherChoices(projects []model.ProjectSnapshot, query string) []appmodel.ThreadReference {
	matches := switcherMatches(projects, query)
	out := make([]appmodel.ThreadReference, len(matches))
	for i, m := range matches {
		out[i] = m.Ref
	}
	return out
}

func containsAllTokens(lower string, tokens []string) bool {
	if len(tokens) == 0 {
		return false
	}
	for _, tok := range tokens {
		if !strings.Contains(lower, tok) {
			return false
		}
	}
	return true
}

func switcherMatches(projects []model.ProjectSnapshot, query string) []switcherMatch {
	query = strings.ToLower(strings.TrimSpace(query))
	tokens := strings.Fields(query)
	var choices []switcherMatch
	seen := map[int]bool{}
	for _, project := range projects {
		name := textutil.FirstNonEmpty(project.Name, filepath.Base(project.Path))
		for _, thread := range project.Threads {
			if thread.ID == 0 || seen[thread.ID] {
				continue
			}
			seen[thread.ID] = true
			if query == "" {
				choices = append(choices, switcherMatch{Ref: appmodel.ThreadReference{Thread: thread, ProjectName: name}, score: 4})
				continue
			}
			meta := strings.ToLower(appmodel.ThreadRefTitle(thread) + "\n" + thread.Title + "\n" + thread.ServerID + "\n" + name)
			if strings.Contains(meta, query) {
				choices = append(choices, switcherMatch{Ref: appmodel.ThreadReference{Thread: thread, ProjectName: name}, score: 4})
				continue
			}
			if len(tokens) > 1 && containsAllTokens(meta, tokens) {
				choices = append(choices, switcherMatch{Ref: appmodel.ThreadReference{Thread: thread, ProjectName: name}, score: 3})
				continue
			}
			if snippet, exact := matchThreadMessageSnippetRanked(thread, query, tokens); snippet != "" {
				sc := 1
				if exact {
					sc = 2
				}
				choices = append(choices, switcherMatch{Ref: appmodel.ThreadReference{Thread: thread, ProjectName: name}, Snippet: snippet, score: sc})
			}
		}
	}
	sort.SliceStable(choices, func(i, j int) bool {
		if choices[i].score != choices[j].score {
			return choices[i].score > choices[j].score
		}
		return choices[i].Ref.LastActivityAt > choices[j].Ref.LastActivityAt
	})
	return choices
}

func matchThreadMessageSnippetRanked(t model.Thread, queryLower string, tokens []string) (string, bool) {
	var tokenFallback string
	for i := len(t.Messages) - 1; i >= 0; i-- {
		m := t.Messages[i]
		if m.Role != "user" && m.Role != "assistant" {
			continue
		}
		text := strings.TrimSpace(m.Content)
		if text == "" {
			continue
		}
		flat := strings.Join(strings.Fields(text), " ")
		lower := strings.ToLower(flat)
		if idx := strings.Index(lower, queryLower); idx >= 0 {
			return sliceSnippetAround(flat, lower, idx, queryLower), true
		}
		if tokenFallback == "" && len(tokens) > 1 && containsAllTokens(lower, tokens) {
			anchor := longestToken(tokens)
			if idx := strings.Index(lower, anchor); idx >= 0 {
				tokenFallback = sliceSnippetAround(flat, lower, idx, anchor)
			}
		}
	}
	if tokenFallback != "" {
		return tokenFallback, false
	}
	// Multi-token match across separate messages of the same conversation.
	if len(tokens) > 1 {
		var combined strings.Builder
		for _, m := range t.Messages {
			if m.Role == "user" || m.Role == "assistant" {
				combined.WriteString(strings.ToLower(m.Content))
				combined.WriteByte(' ')
			}
		}
		if containsAllTokens(combined.String(), tokens) {
			anchor := longestToken(tokens)
			for i := len(t.Messages) - 1; i >= 0; i-- {
				m := t.Messages[i]
				if m.Role != "user" && m.Role != "assistant" {
					continue
				}
				flat := strings.Join(strings.Fields(m.Content), " ")
				lower := strings.ToLower(flat)
				if idx := strings.Index(lower, anchor); idx >= 0 {
					return sliceSnippetAround(flat, lower, idx, anchor), false
				}
			}
		}
	}
	return "", false
}

func longestToken(tokens []string) string {
	best := tokens[0]
	for _, tok := range tokens[1:] {
		if len(tok) > len(best) {
			best = tok
		}
	}
	return best
}

func sliceSnippetAround(flat, lower string, idx int, anchor string) string {
	runes := []rune(flat)
	startRune := len([]rune(lower[:idx]))
	if startRune > len(runes) {
		startRune = len(runes)
	}
	from := max(0, startRune-24)
	to := min(len(runes), startRune+len([]rune(anchor))+56)
	snippet := string(runes[from:to])
	if from > 0 {
		snippet = "…" + snippet
	}
	if to < len(runes) {
		snippet += "…"
	}
	return snippet
}

type omnibarRow struct {
	key        string
	thread     *switcherMatch
	fromDisk   bool
	memoryHit  *appmodel.OmnibarMemoryHit
}

func mergeOmnibarRows(projects []model.ProjectSnapshot, query string, remote appmodel.OmnibarSearchResult) []omnibarRow {
	base := switcherMatches(projects, query)
	rows := make([]omnibarRow, 0, len(base)+len(remote.Threads)+len(remote.Memories))
	seenThread := map[int]bool{}
	for i := range base {
		m := base[i]
		seenThread[m.Ref.ID] = true
		rows = append(rows, omnibarRow{key: fmt.Sprintf("t:%d", m.Ref.ID), thread: &m})
	}
	if strings.EqualFold(strings.TrimSpace(remote.Query), strings.TrimSpace(query)) {
		byID := map[int]appmodel.ThreadReference{}
		for _, proj := range projects {
			name := textutil.FirstNonEmpty(proj.Name, filepath.Base(proj.Path))
			for _, t := range proj.Threads {
				if t.ID != 0 {
					byID[t.ID] = appmodel.ThreadReference{Thread: t, ProjectName: name}
				}
			}
		}
		for _, hit := range remote.Threads {
			if seenThread[hit.ThreadID] {
				continue
			}
			ref, ok := byID[hit.ThreadID]
			if !ok {
				continue
			}
			seenThread[hit.ThreadID] = true
			m := switcherMatch{Ref: ref, Snippet: hit.Snippet}
			rows = append(rows, omnibarRow{key: fmt.Sprintf("t:%d", hit.ThreadID), thread: &m, fromDisk: true})
		}
		for i := range remote.Memories {
			mem := remote.Memories[i]
			rows = append(rows, omnibarRow{key: "m:" + mem.ID, memoryHit: &mem})
		}
	}
	return rows
}

func (app *App) conversationSwitcherView() {
	switcher := &app.Switcher
	open := app.boundBool(func() bool { return switcher.Open }, func(v bool) { switcher.Open = v })
	ui.DialogBase(open, func(backdrop, box ui.Element) {
		c := ui.Current()
		widgets.DialogMotion(backdrop, box)
		backdrop.Style(style.Background(style.RGBA(0, 0, 0, 0.30)))
		box.Key("conversation-switcher").Style(style.Direction(style.Vertical), style.Width(600), style.MaxWidth(style.Percent(90)), style.Padding(20), style.Gap(12), style.Background(widgets.Panel), style.BorderWidth(1), style.BorderColor(widgets.Border), style.Radius(14), style.TextColor(widgets.Ink))
		ui.Text(tr("Switch conversations")).Style(style.FontSize(18), style.FontWeight(600))

		query := ui.NewSignal(switcher.Query)
		selected := ui.NewSignal(0)
		remoteResult := ui.NewSignalFunc(appmodel.OmnibarSearchResult{}, nil)
		searching := ui.NewSignal(false)
		searchGen := 0
		var cancelDebounce func()

		triggerDeepSearch := func(q string) {
			if cancelDebounce != nil {
				cancelDebounce()
				cancelDebounce = nil
			}
			trimmed := strings.TrimSpace(q)
			searchGen++
			gen := searchGen
			if len([]rune(trimmed)) < 2 {
				searching.Set(false)
				remoteResult.Set(appmodel.OmnibarSearchResult{})
				return
			}
			searching.Set(true)
			cancelDebounce = c.After(90*time.Millisecond, func() {
				if searchGen != gen {
					return
				}
				app.C.SearchOmnibarAsync(trimmed, func(res appmodel.OmnibarSearchResult, _ error) {
					if searchGen != gen {
						return
					}
					searching.Set(false)
					remoteResult.Set(res)
				})
			})
		}
		ui.OnCleanup(func() {
			searchGen++
			if cancelDebounce != nil {
				cancelDebounce()
				cancelDebounce = nil
			}
		})
		if len([]rune(strings.TrimSpace(switcher.Query))) >= 2 {
			triggerDeepSearch(switcher.Query)
		}

		choices := ui.NewMemoFunc(func() []omnibarRow {
			app.track()
			return mergeOmnibarRows(app.C.ThreadRefProjects(), query.Get(), remoteResult.Get())
		}, nil)
		input := ui.TextInput(query).Placeholder(tr("Search conversations, history, or memory…"))
		input.Key("query").Style(style.Width(style.Fill)).Label(tr("Search all conversations")).AutoFocus()
		choose := func(row omnibarRow, split bool) {
			open.Set(false)
			if row.memoryHit != nil {
				hit := *row.memoryHit
				if split {
					existing := strings.TrimSpace(app.C.State().Draft())
					next := hit.Content
					if existing != "" {
						next = existing + "\n" + next
					}
					app.Section = ""
					app.C.RememberDraft(next)
					app.focusComposer = true
					app.Notice = tr("Inserted memory into message")
					app.Bump()
					return
				}
				app.Memories.Scope = hit.Scope
				app.Memories.filter = hit.Content
				app.Memories.LoadedAt = time.Time{}
				app.openSettings(MemorySettingsTab)
				app.Bump()
				return
			}
			if row.thread == nil {
				return
			}
			jumpQuery := ""
			if row.thread.Snippet != "" {
				trimmed := strings.TrimSpace(query.Peek())
				if toks := strings.Fields(trimmed); len(toks) > 0 {
					if strings.Contains(strings.ToLower(row.thread.Snippet), strings.ToLower(trimmed)) {
						jumpQuery = trimmed
					} else {
						jumpQuery = longestToken(toks)
					}
				}
			}
			if split {
				app.OpenThreadInSplitPane(row.thread.Ref.Thread)
				return
			}
			app.SelectThread(row.thread.Ref.Thread)
			if jumpQuery != "" {
				app.FindQueryInThread(row.thread.Ref.ID, jumpQuery)
			}
		}
		input.OnSubmit(func() {
			results := choices.Get()
			if len(results) > 0 {
				choose(results[min(selected.Peek(), len(results)-1)], false)
			}
		})
		input.OnShortcut(ui.Cmd, ui.KeyEnter, func() {
			results := choices.Get()
			if len(results) > 0 {
				choose(results[min(selected.Peek(), len(results)-1)], true)
			}
		})
		input.OnShortcut(ui.Cmd, ui.KeyK, func() { open.Set(false) })
		var list *ui.ListElement[omnibarRow, string]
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
			q := query.Peek()
			switcher.Query = q
			selected.Set(0)
			if list != nil {
				list.ScrollTo(0, style.Start)
			}
			triggerDeepSearch(q)
		})
		ui.Show(searching, func() {
			ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
				ui.Spinner().Style(style.FontSize(11))
				widgets.MutedText(tr("Searching history and memory…")).Style(style.FontSize(11))
			})
		})
		ui.Show(func() bool { return len(choices.Get()) > 0 }, func() {
			list = ui.List(choices, func(row omnibarRow) string { return row.key },
				func(row omnibarRow, r ui.ListRow) {
					if row.memoryHit != nil {
						hit := *row.memoryHit
						scopeLabel := tr("User memory")
						if hit.Scope == "project" && hit.ProjectName != "" {
							scopeLabel = hit.ProjectName
						}
						meta := tr("Memory") + " · " + scopeLabel
						if hit.Kind != "" {
							meta += " · " + widgets.MemoryKindLabel(hit.Kind)
						}
						btn := widgets.Quiet().Key(row.key).Label(hit.Snippet).
							Style(style.Direction(style.Horizontal), style.Width(style.Fill), style.Height(56), style.Padding(8, 12), style.Gap(10), style.Align(style.Center),
								style.When(func() bool { return r.Index() == selected.Get() }, style.Background(widgets.Chosen)))
						btn.Children(func() {
							widgets.Icon("bulb", 16, widgets.LinkInk)
							ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
								ui.Text(hit.Snippet).Style(style.Width(style.Fill), style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"))
								ui.Text(meta).Style(style.Width(style.Fill), style.FontSize(11), style.TextColor(widgets.Muted), style.SingleLine(true), style.Ellipsis("…"))
							})
						})
						btn.OnClick(func() { choose(row, false) })
						return
					}
					choice := *row.thread
					agentID := model.ThreadAgent(choice.Ref.Thread)
					btn := widgets.Quiet().Key(row.key).Label(appmodel.ThreadRefTitle(choice.Ref.Thread)).
						Style(style.Direction(style.Horizontal), style.Width(style.Fill), style.Height(56), style.Padding(8, 12), style.Gap(10), style.Align(style.Center),
							style.When(func() bool { return r.Index() == selected.Get() }, style.Background(widgets.Chosen)))
					btn.Children(func() {
						widgets.AgentIcon(agentID, 16)
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
							ui.Text(appmodel.ThreadRefTitle(choice.Ref.Thread)).Style(style.Width(style.Fill), style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"))
							meta := choice.Ref.ProjectName + " · " + model.AgentName(agentID)
							if row.fromDisk {
								meta += " · " + tr("History")
							}
							if choice.Snippet != "" {
								meta += " · " + choice.Snippet
							}
							ui.Text(meta).Style(style.Width(style.Fill), style.FontSize(11), style.TextColor(widgets.Muted), style.SingleLine(true), style.Ellipsis("…"))
						})
					})
					btn.OnClick(func() { choose(row, false) })
				}).RowHeight(56).Style(style.Width(style.Fill), style.Height(func() float32 { return float32(min(6, len(choices.Get())) * 56) }))
			list.Element.Key("results")
			ui.OnCleanup(func() { list = nil })
		}, func() {
			widgets.MutedText(tr("No matching conversations")).Style(style.Padding(16))
		})
		widgets.MutedText(platformShortcutText(tr("↑ ↓ Select · Enter Open · ⌘Enter Split / Insert · Esc Cancel"))).Style(style.FontSize(11))
	})
}

func (app *App) turnOutlineView() {
	open := app.boundBool(func() bool { return app.TurnOutlineOpen }, func(v bool) { app.TurnOutlineOpen = v })
	ui.DialogBase(open, func(backdrop, box ui.Element) {
		widgets.DialogMotion(backdrop, box)
		backdrop.Style(style.Background(style.RGBA(0, 0, 0, 0.30)))
		box.Key("turn-outline").Style(style.Direction(style.Vertical), style.Width(540), style.MaxWidth(style.Percent(90)), style.Padding(20), style.Gap(12), style.Background(widgets.Panel), style.BorderWidth(1), style.BorderColor(widgets.Border), style.Radius(14), style.TextColor(widgets.Ink))
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
			ui.Text(tr("Conversation outline")).Style(style.FontSize(18), style.FontWeight(600), style.Grow(1))
			widgets.ToolButton("x", tr("Close")).Key("close-outline").OnClick(func() { open.Set(false) })
		})

		query := ui.NewSignal("")
		selected := ui.NewSignal(0)
		entries := ui.NewMemoFunc(func() []conversation.TurnOutlineEntry {
			app.track()
			t := app.C.Current()
			_, inBot := app.chatBot()
			all := conversation.TurnOutlineFor(t, inBot)
			q := strings.ToLower(strings.TrimSpace(query.Get()))
			if q == "" {
				return all
			}
			out := make([]conversation.TurnOutlineEntry, 0, len(all))
			for _, e := range all {
				if strings.Contains(strings.ToLower(e.Preview), q) || strings.Contains(fmt.Sprintf("#%d", e.Turn), q) {
					out = append(out, e)
				}
			}
			return out
		}, nil)

		jump := func(entry conversation.TurnOutlineEntry) {
			t := app.C.Current()
			open.Set(false)
			if t.ID != 0 {
				app.ListFor(t.ID).ScrollTo(entry.GroupIndex, style.Start)
			}
		}

		input := ui.TextInput(query).Placeholder(tr("Filter turns…"))
		input.Key("outline-query").Style(style.Width(style.Fill)).Label(tr("Filter turns")).AutoFocus()
		input.OnSubmit(func() {
			items := entries.Get()
			if len(items) > 0 {
				jump(items[min(selected.Peek(), len(items)-1)])
			}
		})
		input.OnShortcut(0, ui.KeyEscape, func() { open.Set(false) })
		input.OnShortcut(ui.Cmd|ui.Shift, ui.KeyJ, func() { open.Set(false) })
		var list *ui.ListElement[conversation.TurnOutlineEntry, int]
		for _, dir := range []struct {
			key  ui.Key
			step int
		}{{ui.KeyUp, -1}, {ui.KeyDown, 1}} {
			input.OnShortcut(0, dir.key, func() {
				if n := len(entries.Get()); n > 0 {
					idx := (selected.Peek() + dir.step + n) % n
					selected.Set(idx)
					if list != nil {
						list.ScrollTo(idx, style.Center)
					}
				}
			})
		}
		input.OnChange(func() {
			selected.Set(0)
			if list != nil {
				list.ScrollTo(0, style.Start)
			}
		})

		ui.Show(func() bool { return len(entries.Get()) > 0 }, func() {
			list = ui.List(entries, func(e conversation.TurnOutlineEntry) int { return e.Turn },
				func(e conversation.TurnOutlineEntry, r ui.ListRow) {
					row := widgets.Quiet().Key(e.Turn).Label(e.Preview).
						Style(style.Direction(style.Horizontal), style.Width(style.Fill), style.Height(46), style.Padding(6, 12), style.Gap(10), style.Align(style.Center),
							style.When(func() bool { return r.Index() == selected.Get() }, style.Background(widgets.Chosen)))
					row.Children(func() {
						ui.Textf("#%d", e.Turn).Style(style.Width(28), style.FontSize(12), style.FontWeight(600), style.TextColor(widgets.Muted), widgets.TabularNums, style.NoShrink(true))
						ui.Text(e.Preview).Style(style.Grow(1), style.MinWidth(0), style.FontSize(13), style.TextColor(widgets.Ink), style.SingleLine(true), style.Ellipsis("…"))
						if e.Added > 0 || e.Deleted > 0 {
							ui.Row().Style(style.Align(style.Center), style.Gap(4), style.FontSize(11), widgets.TabularNums, style.NoShrink(true)).Children(func() {
								ui.Textf("+%d", e.Added).Style(style.TextColor(widgets.Success))
								ui.Textf("−%d", e.Deleted).Style(style.TextColor(widgets.Danger))
							})
						}
					})
					row.OnClick(func() { jump(e) })
				}).RowHeight(46).Style(style.Width(style.Fill), style.Height(func() float32 { return float32(min(7, len(entries.Get())) * 46) }))
			list.Element.Key("outline-results")
			ui.OnCleanup(func() { list = nil })
		}, func() {
			widgets.MutedText(tr("No matching turns")).Style(style.Padding(16))
		})
		widgets.MutedText(tr("↑ ↓ Select · Enter Jump · Esc Cancel")).Style(style.FontSize(11))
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
