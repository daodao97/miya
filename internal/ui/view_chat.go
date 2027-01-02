package desktopui

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/bot"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

type composerMode struct {
	im, group, mentions bool
}

// Child menus (selected text, links, images and the composer) take precedence.
func (app *App) chatContextMenu(m *ui.Menu) {
	app.splitPaneItems(m, 0)
	m.Submenu(tr("Split workspace"), func(m *ui.Menu) { app.paneGridItems(m, 0) })
	m.Separator()
	m.Item(tr("New thread")).OnClick(app.newProjectThread)
	m.Item(tr("Switch conversations")).OnClick(app.openConversationSwitcher)
	if t := app.C.Current(); t.ID != 0 {
		m.Item(tr("Find in conversation")).OnClick(app.openFind)
		if link := app.C.ThreadRef(t).URL(); link != "" {
			m.Item(tr("Copy session link")).OnClick(func() { ui.Current().WriteClipboard(link) })
		}
	}
	m.Separator()
	sidebar := tr("Show sidebar")
	if app.sidebarVisible() {
		sidebar = tr("Hide sidebar")
	}
	m.Item(sidebar).OnClick(func() {
		app.toggleSidebar()
		app.Bump()
	})
	panel := tr("Show right panel")
	if app.AgentPanelVisible() || app.Panel().Visible {
		panel = tr("Hide right panel")
	}
	m.Item(panel).OnClick(app.toggleRightPanel)
}

func (app *App) chatView() {
	app.botSummaryBanner()
	ui.Show(func() bool { return app.C.Current().ID == 0 }, func() {
		type homeKey struct {
			cwd, project, agent, botID string
			device                     string
			workspaces                 int
			botsRevision               uint64
		}
		ui.DynamicOn(func() homeKey {
			app.track()
			key := homeKey{cwd: app.C.State().Cwd, project: app.project(), agent: app.C.CurrentAgent()}
			key.device = app.C.CurrentAgentDevice().ID
			if app.WorkspaceHub != nil {
				key.workspaces = len(app.WorkspaceHub.Store.Items)
			}
			if b, ok := app.chatBot(); ok {
				key.botID, key.botsRevision = b.ID, app.C.State().BotsRevision
			}
			return key
		}, func(homeKey) { app.home() })
	}, func() {
		app.MessageList(app.C.Current)
	})
	type composerKey struct {
		thread     int
		project    string
		agent      string
		profile    string
		profileSig string
		fontSize   float32
		mode       composerMode
	}
	ui.DynamicOn(func() composerKey {
		app.track()
		b, inBot := app.workspaceBot()
		inBot = inBot && !app.C.Current().IsDelegatedRun()
		key := composerKey{
			thread:     app.C.Current().ID,
			project:    app.C.State().Cwd,
			agent:      app.C.CurrentAgent(),
			profile:    app.C.CurrentProfileID(),
			profileSig: app.composerProfileSignature(),
			fontSize:   widgets.DesktopMessageFontSize(),
			mode:       composerMode{im: inBot, group: len(b.Members) > 0},
		}
		if inBot {
			cap := app.C.CollaborationCapabilities()
			key.mode.mentions = cap != nil && cap.BotGroups && len(bot.EligibleRoles(app.C.State().Bots(), b.HomePath)) > 0
		}
		return key
	}, func(key composerKey) { app.composerArea(key.mode) })
}

func (app *App) composerProfileSignature() string {
	if d := app.C.CurrentAgentDevice(); d.ID != "" {
		caps := app.C.CurrentAgentControls().Caps()
		return fmt.Sprintf("%s/%s/%t/%t", d.ID, d.ProfileID, caps.Models, caps.Effort)
	}
	agent := app.C.CurrentAgent()
	views := app.C.ProfileViews()
	if len(views) == 0 {
		return ""
	}
	var b strings.Builder
	for _, v := range views {
		if v.Agent != agent {
			continue
		}
		fmt.Fprintf(&b, "%s\x1f%s\x1f%t\x1f%t\x1f%t\x1f%s\x1f%s\x1f%s\x1e",
			v.ID, v.Name, v.Enabled, v.Archived, v.Usable, v.AuthMode, v.ProviderName, v.Reason)
	}
	return b.String()
}

func (app *App) home() {

	if b, ok := app.chatBot(); ok {
		widgets.BotWelcomeInteractive(b, app.C.State().Bots(), 14, false, func(prompt string) {
			app.C.RememberDraft(prompt)
			app.focusComposer = true
			app.Bump()
		})
		if len(b.Members) == 0 {
			widgets.Quiet().Key("open-bot-detail").Style(s.AlignSelf(s.Center), s.Height(32), s.Margin(0, 0, 12, 0), s.PaddingX(12), s.Gap(6)).Children(func() {
				widgets.Icon("file-text", 14, widgets.Muted)
				ui.Text(tr("SOUL.md & MEMORY.md")).Style(s.FontSize(12), s.TextColor(widgets.Muted))
			}).OnClick(func() { defer app.Bump(); app.ShowBotDetail(b.ID) })
		}
		return
	}
	// Keep the introduction and the project-specific actions together. A tall
	// composer (attachments, queue) leaves a scrollable region above it.
	intro := ui.ScrollView().Key("draft-intro").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
	intro.Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.MinHeight(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(10), s.Padding(20, 28, 32, 28)).Children(func() {
			if id := app.C.CurrentAgent(); id != "" {
				widgets.AgentIcon(id, 46)
			}
			ui.Text(tr("Let’s build")).Style(widgets.DisplayTitle(28), s.TextAlign(s.Center))
			app.homeProjectPicker()
			if !app.C.RemoteHost() && app.WorkspaceHub != nil && (len(app.WorkspaceHub.Store.Items) > 1 || app.C.CurrentAgentDevice().ID != "") {
				app.agentDevicePicker(true)
			}
			app.homeAttentionCard()
			if app.C.CurrentAgent() != "" {
				app.homeSuggestions()
			}
		})
	})
}

func (app *App) homeAttentionCard() {
	type item struct {
		id     int
		title  string
		agent  string
		kind   string
		detail string
	}
	items := ui.NewMemoFunc(func() []item {
		app.track()
		waiting, _, completed := app.SidebarActivityThreads()
		const maxItems = 3
		out := make([]item, 0, maxItems)
		add := func(list []model.Thread, kind, fallback string) {
			for _, t := range list {
				if len(out) >= maxItems {
					return
				}
				reason := app.C.WaitingThreads()[appmodel.DesktopUnreadKey(t)]
				detail := textutil.FirstNonEmpty(msgfmt.ActivityDetail(t, kind == "waiting", reason), fallback)
				out = append(out, item{
					id:     t.ID,
					title:  msgfmt.NativeText(textutil.FirstNonEmpty(t.Title, tr("Conversation"))),
					agent:  model.ThreadAgent(t),
					kind:   kind,
					detail: detail,
				})
			}
		}
		add(waiting, "waiting", tr("Waiting for you"))
		add(completed, "completed", tr("Completed"))
		return out
	}, nil)
	ui.Show(func() bool { return len(items.Get()) > 0 }, func() {
		ui.Column().Key("home-attention").Style(
			s.Width(s.Fill), s.MaxWidth(420), s.Margin(12, 0, 0, 0),
			s.Background(widgets.Panel), s.BorderWidth(1), s.BorderColor(widgets.Line), s.Radius(12), s.Overflow(s.Clip), widgets.Reveal,
		).Children(func() {
			ui.Dynamic(func() {
				for i, it := range items.Get() {
					if i > 0 {
						ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(widgets.Line))
					}
					it := it
					row := widgets.Quiet().Key(fmt.Sprintf("home-att:%d", it.id)).Label(it.title).Style(
						s.Width(s.Fill), s.Height(42), s.Padding(0, 12), s.Gap(9), s.Radius(0), widgets.HoverColors,
					)
					row.Children(func() {
						if it.kind == "waiting" {
							widgets.SidebarWaitingDot(app.Dark, it.title)
						} else {
							widgets.SidebarUnreadDot(app.Dark, it.title)
						}
						widgets.AgentIcon(it.agent, 14)
						ui.Text(it.title).Style(s.Grow(1), s.MinWidth(0), s.FontSize(widgets.TypeUI), s.FontWeight(500), s.TextColor(widgets.Ink), s.SingleLine(true), s.Ellipsis("…"))
						statusColor := widgets.Success
						if it.kind == "waiting" {
							statusColor = widgets.WarnInk
						}
						ui.Text(it.detail).Style(s.FontSize(widgets.TypeCaption), s.FontWeight(500), s.TextColor(statusColor), s.MaxWidth(150), s.SingleLine(true), s.Ellipsis("…"), widgets.TabularNums)
						widgets.Icon("chevron-right", 13, widgets.Faint)
					})
					row.OnClick(func() {
						if t := app.C.ThreadWithID(it.id); t.ID != 0 {
							app.SelectThread(t)
						}
					})
				}
			})
		})
	})
}

func (app *App) homeSuggestions() {
	ui.Column().Key("suggestions").Style(s.Width(s.Fill), s.MaxWidth(344), s.Margin(16, 0, 0, 0), s.Gap(2)).Children(func() {
		ui.DynamicOn(func() bool {
			app.revSignal().Get()
			st := app.currentRepoStatus(app.C.State().Cwd, false)
			return st.IsRepo && st.TotalChanges() > 0
		}, func(changes bool) {
			if changes {
				app.suggestion("file-diff", tr("Review uncommitted changes"), tr("Review my uncommitted changes for bugs, edge cases, and regressions."))
				app.suggestion("git-commit", tr("Draft a commit message"), tr("Inspect my current git changes and draft a concise commit message."))
				app.suggestion("bug", tr("Find and fix a bug in my code"), tr("Find and fix a bug in my code. Explain the root cause and verify the fix."))
			} else {
				app.suggestion("code", tr("Explain this codebase"), tr("Give me a concise architectural overview of this project and its key files."))
				app.suggestion("bug", tr("Find and fix a bug in my code"), tr("Find and fix a bug in my code. Explain the root cause and verify the fix."))
				app.suggestion("file-text", tr("Write tests for recent changes"), tr("Inspect recent changes in this project and write focused tests covering key edge cases."))
			}
		})
		ui.Show(func() bool {
			app.track()
			return len(app.C.AvailableAgents()) >= 2
		}, func() {
			b := widgets.Quiet().Key("home-compare-agents").Label(tr("Compare agents side by side…")).Style(
				s.Width(s.Fill), s.Height(s.Auto), s.MinHeight(40), s.Padding(9, 12), s.Gap(12), s.Radius(9), widgets.HoverColors,
			)
			b.Children(func() {
				widgets.Icon("apps", 17, widgets.LinkInk)
				ui.Text(tr("Compare agents side by side…")).Style(s.Grow(1), s.MinWidth(0), s.FontSize(widgets.TypeUI), s.TextColor(widgets.Ink), s.LineHeight(1.35))
				widgets.Icon("arrow-up-right", 14, widgets.Faint)
			})
			b.OnClick(app.OpenCompareAgents)
		})
	})
}

func (app *App) suggestion(symbol, text, prompt string) {
	b := widgets.Quiet().Key(symbol).Label(text).Tooltip(prompt).Style(
		s.Width(s.Fill), s.Height(s.Auto), s.MinHeight(40), s.Padding(9, 12), s.Gap(12), s.Radius(9), widgets.HoverColors,
	)
	b.Children(func() {
		widgets.Icon(symbol, 17, widgets.Muted)
		ui.Text(text).Style(s.Grow(1), s.MinWidth(0), s.FontSize(widgets.TypeUI), s.TextColor(widgets.Ink), s.LineHeight(1.35))
		widgets.Icon("arrow-up-right", 14, widgets.Faint)
	})
	b.OnClick(func() {
		defer app.Bump()
		app.C.RememberDraft(prompt)
		app.focusComposer = true
	})
}

func (app *App) homeProjectPicker() {

	open := app.boundBool(func() bool { return app.projectMenuOpen }, func(value bool) { app.projectMenuOpen = value })
	pick := widgets.Quiet().Key("pick-project").Label(app.project()).Tooltip(tr("Select project")).Style(s.Height(30), s.MaxWidth(s.Percent(100)), s.PaddingX(10), s.Gap(6), s.Radius(8), widgets.HoverColors)
	pick.Children(func() {
		widgets.Icon("folder", 16, widgets.Muted)
		ui.Text(app.project()).Style(s.MinWidth(0), s.FontSize(widgets.TypeTitle), s.FontWeight(500), s.TextColor(widgets.Muted), s.SingleLine(true), s.Ellipsis("…")).TooltipTruncated()
		widgets.Turn(widgets.Icon("chevron-down", 13, widgets.Muted).Key("chevron"), app.projectMenuOpen, 180)
	})
	pick.OnClick(func() {
		defer app.Bump()
		if len(app.C.State().Projects()) == 0 {
			app.OpenProjectDialog()
		} else {
			open.Set(!open.Peek())
		}
	})
	ui.PopoverBase(pick, open, func(panel ui.Element) {
		panel.Style(s.Width(260), s.Padding(6), s.Gap(2), s.Background(widgets.Canvas), s.BorderWidth(1), s.BorderColor(widgets.Border), s.Radius(12), s.Shadow(s.BoxShadow{Y: 10, Blur: 28, Color: widgets.Shadow}), widgets.PopoverMotion)
		ui.Text(tr("Projects")).Style(widgets.EyebrowLabel(11), s.FontWeight(600), s.TextColor(widgets.Faint), s.Padding(5, 9, 4, 9))
		ui.ScrollView().Key("home-project-list").Style(s.Width(s.Fill), s.MaxHeight(240)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				ui.Dynamic(func() {
					for _, p := range app.C.State().Projects() {
						selected := p.Path == app.Workspace
						item := widgets.Quiet().Key("pick:" + p.Path).Style(s.Width(s.Fill)).Style(s.Height(34)).Style(s.Gap(8)).Style(widgets.HoverColors)
						if selected {
							item.Style(s.Background(widgets.SelectedBg))
						}
						item.Children(func() {
							app.sidebarProjectIcon(p)
							ui.Text(p.Name).Style(s.FontSize(13), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
							if selected {
								widgets.Icon("check", 14, widgets.Accent)
							}
						})
						item.OnClick(func() {
							defer app.Bump()
							open.Set(false)
							if !selected {
								app.selectProject(p)
							}
						})
					}
				})
			})
		})
		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Margin(4, 4), s.Background(widgets.Line))
		add := widgets.Quiet().Key("add-project-item").Style(s.Width(s.Fill)).Style(s.Height(32)).Style(s.Gap(8)).Style(widgets.HoverColors)
		add.Children(func() {
			widgets.Icon("folder-plus", 15, widgets.Muted)
			ui.Text(tr("Add project…")).Style(s.FontSize(12), s.TextColor(widgets.Muted))
		})
		add.OnClick(func() {
			defer app.Bump()
			open.Set(false)
			app.OpenProjectDialog()
		})
	}, ui.Placement{Side: ui.SideBottom, Offset: 6, Align: s.Center})
}
