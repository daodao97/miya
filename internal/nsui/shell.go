package nsui

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"

	"miya/internal/agentui"
	"miya/internal/appmodel"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/interaction"
	"miya/internal/nschat"
	"miya/internal/nswidgets"
	"miya/internal/prefs"
	svcproto "miya/internal/service/protocol"
	"miya/internal/translate"
	"miya/locales"
)

func tr(english string) string { return locales.T(english) }

// root is the window: the conversations in a sidebar beside the selected
// one, on an inset card, as Agio's window is.
// sidebarFooter goes at the sidebar's end, as the workspace selector.
func root(cx *core.Scope, c Host, sidebarFooter ...core.Node) core.Node {
	// page is the main area: "chat" or "automations". Choosing a
	// conversation always goes back to chat.
	usage := usageFor(cx, c)
	page := core.NewSignal(cx, "chat")
	var automationStart automationShortcut
	// expanded is the project whose conversations the sidebar lists.
	expanded := core.NewSignal(cx, c.State().Cwd)
	reads := &readTracker{c: c}
	c = chatHost{Host: c, page: page, expanded: expanded, reads: reads}
	st := c.State()
	threads := Live(func() []model.Thread {
		if st.Threads == nil {
			return nil
		}
		return st.Threads()
	})
	current := Live(c.Current)
	refProjects := Live(c.ThreadRefProjects)
	shortcutsOpen := core.NewSignal(cx, false)
	open := core.NewSignal(cx, true)
	width := core.NewSignal(cx, core.Points(260))
	// panelOpen shows the right panel; see panel.go.
	panelOpen := core.NewSignal(cx, false)
	panelWidth := core.NewSignal(cx, core.Points(460))
	cx.OnKey("mod+alt+b", func() { panelOpen.Update(func(b bool) bool { return !b }) })
	// settingsOpen shows the settings dialog; see settings.go.
	settingsOpen := core.NewSignal(cx, false)
	paletteOpen := core.NewSignal(cx, false)
	openSettings := func() {
		switch cx.Env().OS() {
		case core.OSMacOS, core.OSWindows, core.OSLinux:
			if openSettingsWindow(cx, c, usage) {
				return
			}
		}
		settingsOpen.Set(true)
	}
	usage.openSettings = func(category string) { usage.category.Set(category); openSettings() }
	cx.Cleanup(func() { usage.openSettings = nil })
	cmd := commands{
		openPalette:   func() { paletteOpen.Set(true) },
		shortcuts:     func() { shortcutsOpen.Set(true) },
		newThread:     c.NewThread,
		openSettings:  openSettings,
		toggleSidebar: func() { open.Update(func(b bool) bool { return !b }) },
		stop: func() {
			if c.Current().Busy {
				c.Stop()
			}
		},
		step: func(step int) {
			all := core.Untracked(cx, threads)
			id := stepThread(all, c.Current().ID, step)
			for _, t := range all {
				if t.ID == id {
					c.SelectThread(t)
				}
			}
		},
	}
	bindCommands(cx, cmd)
	colors := nswidgets.ColorsOf(cx)
	convState := chat.NewConversationState(cx)
	conversationKey := core.NewMemo(cx, Live(func() string {
		return fmt.Sprintf("%s:%s:%d", c.State().ReferenceSource, c.State().Cwd, c.Current().ID)
	}))
	type translationEntry struct {
		text  string
		busy  bool
		shown bool
	}
	translations := map[int]*translationEntry{}
	translationRev := core.NewSignal(cx, 0)
	agentPages := &nschat.AgentPages{
		Connection: func() any { return c.State().Remote },
		Dark: func() bool {
			return cx.Env().Dark()
		},
		List: Live(func() []agentui.Meta {
			if page.Get() != "chat" {
				return nil
			}
			st := c.State()
			return agentui.ForThread(st.AgentUIs, st.ReferenceSource, c.Current())
		}),
		Call: func() nschat.PageCall {
			client := c.State().Remote
			return func(q agentui.Request) (agentui.Reply, error) {
				var reply agentui.Reply
				if client == nil {
					return reply, svcproto.ErrClosed
				}
				err := client.Call("agentUI", q, &reply)
				return reply, err
			}
		},
	}
	conversation := nschat.View{TestID: "conversation", Thread: current, State: convState,
		Pages:           agentPages,
		ComposerOwner:   conversationKey.Get,
		MessageFontSize: Live(func() core.Points { return core.Points(prefs.LoadMessageFontSize()) }),
		OnQuote: func(text string) {
			lines := strings.Split(strings.TrimSpace(text), "\n")
			for i, l := range lines {
				lines[i] = "> " + l
			}
			quoted := strings.Join(lines, "\n") + "\n\n"
			if getDraft := c.State().Draft; getDraft != nil {
				if cur := getDraft(); cur != "" {
					quoted += cur
				}
			}
			c.RememberDraft(quoted)
		},
		Translation: func(m model.Message) (string, bool, bool) {
			translationRev.Get()
			if e := translations[m.ID]; e != nil {
				return e.text, e.busy, e.shown
			}
			return "", false, false
		},
		OnTranslate: func(m model.Message) {
			if e := translations[m.ID]; e != nil {
				if e.busy {
					return
				}
				if e.text != "" {
					e.shown = !e.shown
					translationRev.Update(func(n int) int { return n + 1 })
					return
				}
			}
			e := &translationEntry{busy: true, shown: true}
			translations[m.ID] = e
			translationRev.Update(func(n int) int { return n + 1 })
			ts := c.State().Translation.Normalize()
			agentID := ts.Agent
			if agentID == "" {
				agentID = c.Current().Agent
			}
			req := translate.Request{
				Text:      m.Content,
				Lang:      translate.TargetFor(ts.Target).Tag,
				Agent:     agentID,
				ProfileID: ts.ProfileID,
				Model:     ts.Model,
				Project:   c.State().Cwd,
			}
			go func() {
				out, err := c.Translate(req)
				cx.Post(func() {
					e.busy = false
					if err != nil {
						e.text = tr("Translation failed: ") + err.Error()
					} else {
						e.text = out
					}
					translationRev.Update(func(n int) int { return n + 1 })
				})
			}()
		},
		OnRetry:  func(r appmodel.RetryRequest) { _ = c.RetryResponse(r) },
		OnReload: func() { c.SelectThread(c.Current()) },
		OnStop:   c.Stop,
		MemoryNotice: func(cx *core.Scope, notice model.MemoryNotice) core.Node {
			return desktopMemoryNotice(cx, c, notice)
		},
		WaitingApproval: Live(func() bool { return c.TaskWaitingApproval(c.Current()) }),
		Requests: pendingRequests(cx, c, Live(func() []interaction.Request {
			if st.Approvals == nil {
				return nil
			}
			return st.Approvals()
		})),
	}
	// The conversation counts as seen while it shows in a focused window.
	cx.Effect(func() {
		current()
		showing, atLatest := page.Get() == "chat", convState.AtLatest()
		cx.Untrack(func() { reads.markVisible(showing, atLatest) })
	})
	projectNode, openProject := projectDialog(cx, c, expanded)
	conversation.NewConversation = newConversationIntro(cx, c, openProject)
	desktopComposer := newDesktopComposer(cx, c)
	desktopComposer.active = func() bool { return page.Get() == "chat" && !settingsOpen.Get() && !paletteOpen.Get() }
	desktopComposer.wire(&conversation)
	conversation.OnOpenUIPrompt = func(text string, _ any) {
		text = strings.TrimSpace(text)
		if text == "" {
			return
		}
		c.RememberDraft(text)
		desktopComposer.send(false)
	}
	conversation.OnComposerShortcut = func(key string) bool {
		// NSGo's rich editor owns modified keys while focused. Forward shell
		// actions explicitly so typing in the composer does not swallow them.
		switch key {
		case "Mod-k", "Mod-Shift-p":
			cmd.openPalette()
		case "Mod-b":
			cmd.toggleSidebar()
		case "Mod-.":
			cmd.stop()
		case "Mod-,":
			cmd.openSettings()
		case "Mod-n":
			cmd.newThread()
		case "Ctrl-Tab":
			cmd.step(1)
		case "Ctrl-Shift-Tab", "Shift-Ctrl-Tab":
			cmd.step(-1)
		case "Mod-Alt-b", "Alt-Mod-b":
			panelOpen.Update(func(v bool) bool { return !v })
		case "Mod-Shift-o":
			desktopComposer.pickFiles()
		default:
			return false
		}
		return true
	}

	cx.Effect(func() {
		conversationKey.Get()
		cx.Untrack(func() {
			desktopComposer.complete.close()
			desktopComposer.menu.Set("")
			desktopComposer.diffOpen.Set(false)
		})
	})
	repoStatus := newRepoStatusBar(cx, c)
	var messagePanel *panel
	panelHead, panelNode := filePanel(cx, c, panelOpen, func(p *panel) {
		messagePanel = p
		p.onRepoChanged = repoStatus.forceRefresh
	})
	rightOpen := func() bool {
		return panelOpen.Get() || agentPages.PanelVisible(true)
	}
	rightBody := core.Dynamic(func(cx *core.Scope) core.Node {
		if agentPages.PanelVisible(true) {
			return agentPages.PanelView(cx)
		}
		return panelNode
	})
	rightHead := core.Dynamic(func(cx *core.Scope) core.Node {
		if agentPages.PanelVisible(true) {
			return core.Group(nil)
		}
		return panelHead
	})
	conversation.OnLink = func(raw string) {
		if _, ok := model.ParseThreadURL(raw); ok {
			openCollaborationThread(c, raw, desktopComposer.notice)
			return
		}
		if rel, ok := msgfmt.LocalFileLink(c.State().Cwd, raw); ok && messagePanel != nil {
			panelOpen.Set(true)
			messagePanel.openSurface(surfaceFiles)
			messagePanel.openFile(rel)
			return
		}
		cx.OpenURL(raw, nil)
	}
	return ui.SidebarShell{TestID: "window", Variant: ui.SidebarShellInset,
		Open: open.Get, OnOpenChange: open.Set, ToggleLabel: tr("Toggle sidebar"),
		Width: width.Get, OnWidthChange: width.Set, ResizeLabel: tr("Resize sidebar"),
		DefaultWidth: 260, MinWidth: 220, MaxWidth: 420,
		Right: []core.Node{rightBody}, RightHeader: []core.Node{rightHead}, RightOpen: rightOpen, OnRightOpenChange: func(v bool) {
			if !v && agentPages.PanelVisible(true) {
				agentPages.Dismiss()
			}
			panelOpen.Set(v)
		},
		RightToggleLabel: tr("Show / Hide right panel"), RightResizeLabel: tr("Resize right panel"),
		RightWidth: panelWidth.Get, OnRightWidthChange: panelWidth.Set, RightDefaultWidth: 460, RightMinWidth: 320, RightMaxWidth: 960,
		Sidebar: []core.Node{sidebar(cx, c, shellNav{page: page, expanded: expanded, settings: cmd.openSettings, project: func() { openProject("") }, footer: sidebarFooter})},
		Header: []core.Node{
			core.Text{TestID: "current-title", MaxLines: 1,
				ContentFunc: func() string {
					switch page.Get() {
					case "automations":
						return tr("Automations")
					case "bots":
						return tr("Bots")
					}
					if name := Live(func() string {
						if b, ok := c.BotForPath(c.State().Cwd); ok {
							return b.Name
						}
						return ""
					})(); name != "" {
						return name
					}
					t := current()
					if t.ID == 0 {
						return tr("New thread")
					}
					return threadTitle(t)
				},
				Style:     core.Style{FontSize: 13, FontWeight: ui.Semibold, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
				StyleFunc: func() core.Style { return core.Style{Color: colors.Ink()} }},
			core.Show{When: func() bool { return page.Get() == "chat" }, Then: func(cx *core.Scope) core.Node {
				return repoStatus.view(cx, func() {
					panelOpen.Set(true)
					if messagePanel != nil {
						messagePanel.openSurface(surfaceReview)
					}
				})
			}},
		},
		Content: []core.Node{
			// The conversation stays built while hidden so it keeps its scroll;
			// automations exist only while shown, so they poll only then.
			core.View{StyleFunc: func() core.Style {
				return ui.FillRest.Merge(core.Style{Display: displayIf(page.Get() == "chat")})
			}, Children: []core.Node{conversation}},
			core.Show{When: func() bool { return page.Get() == "automations" }, Then: func(cx *core.Scope) core.Node {
				entry := automationStart
				automationStart = automationShortcut{}
				return automationsPage(cx, c, entry)
			}},
			core.Show{When: func() bool { return page.Get() == "bots" }, Then: func(cx *core.Scope) core.Node {
				return botsPage(cx, c, func() { page.Set("chat") }, func(entry automationShortcut) {
					automationStart = entry
					page.Set("automations")
				})
			}},
			commandPalette(cx, paletteOpen, func() []paletteEntry {
				return paletteEntries(cmd, current(), threadChoices(refProjects()), c.SelectThread)
			}), settingsDialog(cx, c, settingsOpen), projectNode, shortcutsDialog(cx, shortcutsOpen)},
	}
}

func threadTitle(t model.Thread) string {
	if t.Title != "" {
		return t.Title
	}
	return tr("New conversation")
}

// chatHost returns to the conversation whenever one is chosen or started.
// A conversation in another project opens that project first, and choosing
// one marks it read once its history shows.
type chatHost struct {
	Host
	page     *core.Signal[string]
	expanded *core.Signal[string]
	reads    *readTracker
}

func (h chatHost) SelectThread(t model.Thread) {
	h.page.Set("chat")
	st := h.State()
	if path := h.ThreadWorkspace(t.ID); path != "" && path != st.Cwd {
		if err := h.ChangeWorkspace(path); err != nil {
			if st.SetStatus != nil {
				st.SetStatus("Project selection failed: " + err.Error())
			}
			return
		}
		h.expanded.Set(path)
	}
	h.Host.SelectThread(t)
	h.reads.request(t)
}

func (h chatHost) NewThread() {
	h.page.Set("chat")
	h.Host.NewThread()
}
