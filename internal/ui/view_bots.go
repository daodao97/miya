package desktopui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	agentpolicy "miya/internal/agent/policy"
	"miya/internal/bot"
	"miya/internal/chat/model"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

const (
	BotTabGeneral = iota
	BotTabMemory
	BotTabRoutines
	BotTabChannels
)

type botPaneSpec struct {
	title string
	icon  string
}

func botPanes() []botPaneSpec {
	return []botPaneSpec{
		BotTabGeneral:  {tr("General"), "settings"},
		BotTabMemory:   {tr("Memory"), "file-text"},
		BotTabRoutines: {tr("Automations"), "clock"},
		BotTabChannels: {tr("Channels"), "webhook"},
	}
}

type botsUI struct {
	Mode          string // "", "create", "detail"
	Tab           int    // BotTabGeneral..BotTabChannels
	SelectedID    string
	Loading       bool
	Saving        bool
	Err           string
	StatusNote    string
	ConfirmDelete string
	RemoveFiles   bool

	// Create form fields
	NewName    string
	NewPurpose string
	NewAgent   string
	NewPolicy  string

	// Detail fields
	Detail           *bot.Detail
	EditName         string
	EditAgent        string
	EditPolicy       string
	EditMemoryTidy   bool
	EditLookOn       bool
	EditLookSchedule string
	EditLookFocus    string
	SoulText         string
	MemoryText       string
	RevisionSeen     uint64

	// Channel editor fields
	ChannelEditing  bool
	ChanID          string
	ChanKind        string
	ChanLabel       string
	ChanBaseURL     string
	ChanEnabled     bool
	ChanChats       string
	ChanUsers       string
	ChanAccess      string
	ChanSessionMode string
	ChanBotToken    string
	ChanAppToken    string
}

func (app *App) ShowNewBot() {
	b := &app.Bots
	b.Mode = "create"
	b.Err = ""
	b.StatusNote = ""
	b.NewName = ""
	b.NewPurpose = ""
	agents := app.C.AvailableAgents()
	if !slices.Contains(agents, b.NewAgent) {
		b.NewAgent = textutil.FirstNonEmpty(agents...)
		if id := app.C.CurrentAgent(); slices.Contains(agents, id) {
			b.NewAgent = id
		}
	}
	if b.NewPolicy == "" {
		b.NewPolicy = app.C.SelectedPermissionPolicy()
	}
	app.Section = "Bots"
	app.closeMenus()
}

func (app *App) ShowBotDetail(id string) {
	b := &app.Bots
	if b.SelectedID != id {
		b.Tab = BotTabGeneral
		b.ChannelEditing = false
	}
	b.Mode = "detail"
	b.SelectedID = id
	b.Err = ""
	b.StatusNote = ""
	b.ConfirmDelete = ""
	b.RemoveFiles = false
	app.Section = "Bots"
	app.closeMenus()
	app.loadBotDetail(id)
}

func (app *App) loadBotDetail(id string) {
	if id == "" {
		return
	}
	b := &app.Bots
	b.Loading = true
	b.Err = ""
	go func() {
		detail, err := app.C.BotDetail(id)
		app.C.Dispatch(func() {
			if app.Bots.SelectedID != id {
				return
			}
			app.Bots.Loading = false
			if err != nil {
				app.Bots.Err = err.Error()
				return
			}
			app.applyBotDetail(detail)
		})
	}()
}

func (app *App) applyBotDetail(detail bot.Detail) {
	b := &app.Bots
	copyDetail := detail
	b.Detail = &copyDetail
	b.EditName = detail.Bot.Name
	b.EditAgent = detail.Bot.Agent
	b.EditPolicy = detail.Bot.Policy
	b.EditMemoryTidy = detail.MemoryTidy.Enabled
	b.EditLookOn = detail.LookAround.Enabled
	b.EditLookSchedule = detail.LookAround.Schedule
	if b.EditLookSchedule == "" {
		b.EditLookSchedule = bot.DefaultLookAroundCron
	}
	b.EditLookFocus = detail.LookAround.Focus
	b.SoulText = detail.Soul
	b.MemoryText = detail.Memory
	b.RevisionSeen = app.C.State().BotsRevision
}

func (app *App) openBotChat(id string, fresh bool) {
	if err := app.C.OpenBot(id, fresh); err != nil {
		app.Notice = err.Error()
		return
	}
	app.Workspace = app.C.State().Cwd
	app.ExpandedProject = ""
	app.Section = ""
	app.closeMenus()
}

func botTile(agent string, paused bool, size float32) {
	bg := agentTint(agent)
	icon := "user-circle"
	if paused {
		bg = widgets.Muted
		icon = "player-pause"
	}
	ui.Box().Style(style.Width(size), style.Height(size), style.NoShrink(true), style.Radius(size*0.28), style.Background(bg), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		widgets.Icon(icon, size*0.48, style.Hex("#ffffff"))
	})
}

func botStatusPill(label string, fg, bg style.Color) {
	ui.Row().Style(style.Height(22), style.Padding(0, 9, 0, 9), style.Radius(11), style.Align(style.Center), style.NoShrink(true), style.Background(bg)).Children(func() {
		ui.Text(label).Style(style.FontSize(11), style.FontWeight(500), style.TextColor(fg), style.SingleLine(true))
	})
}

// sidebarBots renders the Bots section in the left sidebar. The trailing
// settings button sits flush at Right(0) inside the 12px-padded list so its
// center aligns pixel-for-pixel with the "+" button above and "folder-plus"
// button in Projects below.
func (app *App) sidebarBots() {

	bots := app.C.BotViews()
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	ui.Row().Key("bots-heading").Style(style.Align(style.Center), style.Margin(20, 0, 4, 0), style.Padding(0, 12, 0, 20)).Style(widgets.Follow).Children(func() {
		ui.Text(tr("Bots")).Style(style.FontSize(11), style.TextColor(widgets.Faint), style.Grow(1))
		// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
		widgets.ToolButton("plus", tr("New bot")).Key("add-bot").OnClick(func() {
			defer app.Bump()
			app.ShowNewBot()
		})
	})
	if len(bots) == 0 {
		return
	}
	ui.Column().Key("bots-list").Style(style.Padding(0, 12, 0, 12), style.Gap(3)).Style(widgets.Follow).Children(func() {
		cwd := app.C.State().Cwd
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, v := range bots {
			v := v
			active := app.Section == "" && cwd == v.HomePath || (app.Section == "Bots" && app.Bots.Mode == "detail" && app.Bots.SelectedID == v.ID)
			busy := app.C.ProjectBusy(v.HomePath)
			waiting, unread := app.projectAttention(v.HomePath)
			hasStatus := waiting || busy || unread

			wrap := ui.Box().Key("bot:" + v.ID).Style(style.Width(style.Fill)).Style(widgets.RowMotion)
			wrap.ContextMenu(func(m *ui.Menu) { app.botMenu(m, v) })
			wrap.Children(func() {
				row := widgets.Quiet().Key("open").Style(style.Width(style.Fill)).Style(style.Height(34)).Style(style.Gap(8)).Style(style.FontSize(13)).Style(style.Overflow(style.Clip)).Style(widgets.HoverColors)
				if active {
					row.Style(style.Background(widgets.Chosen))
				}
				iconName := "user-circle"
				iconColor := widgets.Muted
				if v.Paused {
					iconName = "player-pause"
				} else if active {
					iconColor = widgets.Ink
				}
				rightClearance := float32(26)
				if hasStatus {
					rightClearance = 46
				}
				row.Children(func() {
					widgets.Icon(iconName, 16, iconColor)
					ui.Box().Style(style.Grow(1), style.MinWidth(0), style.Overflow(style.Clip), style.Margin(0, rightClearance, 0, 0)).Children(func() {
						nameEl := ui.Text(v.Name).Style(style.SingleLine(true), style.Ellipsis("…"))
						if v.Paused {
							// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
							nameEl.Style(style.TextColor(widgets.Muted))
						} else if active {
							// TODO(mygo 1.0): .FontWeight is an attribute now: put s.FontWeight(…) in the element's Style, given a signal or a function of the state
							// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
							nameEl.Style(style.TextColor(widgets.Ink)).Style(style.FontWeight(500))
						} else {
							// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
							nameEl.Style(style.TextColor(widgets.Ink))
						}
					})
				})
				row.OnClick(func() {
					defer app.Bump()
					app.openBotChat(v.ID, false)
				})
				if hasStatus {
					ui.Row().Key("status").Style(style.Position(style.Absolute), style.Right(34), style.Top(1), style.Width(16), style.Height(32), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
						switch {
						case waiting:
							widgets.SidebarWaitingDot(app.Dark, v.Name)
						case busy:
							ui.Spinner().Key("busy").Style(style.Width(14), style.Height(14), style.FontSize(12)).Label(tr("Working…"))
						case unread:
							widgets.SidebarUnreadDot(app.Dark, v.Name)
						}
					})
				}
				cfg := widgets.ToolButton("settings", tr("Bot settings")).Key("cfg").Style(style.Position(style.Absolute)).Style(style.Right(0)).Style(style.Top(1))
				cfg.OnClick(func() {
					defer app.Bump()
					app.ShowBotDetail(v.ID)
				})
			})
		}
	})
}

func (app *App) botMenu(m *ui.Menu, v bot.View) {
	m.Item(tr("Open chat")).OnClick(func() {
		defer app.Bump()
		app.openBotChat(v.ID, false)
	})
	m.Separator()
	m.Item(tr("Bot settings")).OnClick(func() {
		defer app.Bump()
		app.ShowBotDetail(v.ID)
	})
	pauseLabel := tr("Pause")
	if v.Paused {
		pauseLabel = tr("Resume")
	}
	m.Item(pauseLabel).OnClick(func() {
		defer app.Bump()
		nextPaused := !v.Paused
		id, ver := v.ID, v.Version
		go func() {
			_, err := app.C.UpdateBot(bot.UpdateInput{ID: id, Version: ver, Paused: &nextPaused})
			app.C.Dispatch(func() {
				if err != nil {
					app.Notice = err.Error()
					return
				}
				if app.Section == "Bots" && app.Bots.SelectedID == id {
					app.loadBotDetail(id)
				}
			})
		}()
	})
}

func (app *App) botsView() {
	b := &app.Bots
	if b.Mode == "detail" && b.SelectedID != "" && !b.Loading && (b.Detail == nil || b.Detail.Bot.ID != b.SelectedID) {
		app.loadBotDetail(b.SelectedID)
	}
	switch b.Mode {
	case "create":
		app.botCreateView()
	case "detail":
		app.botDetailView()
	default:
		app.botsListView()
	}
}

func (app *App) botsListView() {
	bots := app.C.BotViews()
	ui.Column().Style(style.Width(style.Fill), style.MaxWidth(760), style.AlignSelf(style.Center), style.Gap(20)).Children(func() {
		label := tr("Back to chat")
		widgets.Quiet().Key("back-to-chat").Label(label).
			Style(style.AlignSelf(style.Start), style.Height(30), style.PaddingX(0), style.Gap(4)).
			Children(func() {
				widgets.Icon("chevron-left", 14, widgets.Muted)
				ui.Text(label).Style(style.FontSize(12), style.TextColor(widgets.Muted))
			}).OnClick(func() {
			app.Section = ""
			app.Bump()
		})
		ui.Row().Style(style.Width(style.Fill), style.Align(style.End), style.Gap(16)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(6)).Children(func() {
				ui.Text(tr("Bots")).Style(style.FontSize(28), style.FontWeight(600))
				ui.Text(tr("Personal agents with Markdown SOUL.md and MEMORY.md that coordinate work across your registered projects.")).Style(style.TextColor(widgets.Muted), style.LineHeight(1.5))
			})
			ui.PrimaryButton(tr("New bot")).Key("new-bot-btn").OnClick(func() {
				defer app.Bump()
				app.ShowNewBot()
			})
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(bots) == 0 {
			ui.Column().Style(style.Width(style.Fill), style.Padding(48, 28), style.Gap(10), style.Align(style.Center), style.Background(widgets.Side), style.BorderWidth(1), style.BorderColor(widgets.Line), style.Radius(16)).Children(func() {
				ui.Box().Style(style.Width(48), style.Height(48), style.Radius(14), style.Background(widgets.Panel), style.BorderWidth(1), style.BorderColor(widgets.Line), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					widgets.Icon("user-circle", 22, widgets.Muted)
				})
				ui.Text(tr("No bots yet")).Style(style.FontSize(15), style.FontWeight(600), style.Margin(4, 0, 0, 0))
				ui.Text(tr("Create a bot to keep persistent instructions and memory in Markdown and delegate tasks across all registered projects.")).Style(style.FontSize(12), style.TextColor(widgets.Muted), style.TextAlign(style.Center))
			})
			return
		}
		ui.Column().Style(style.Width(style.Fill), style.Background(widgets.Panel), style.BorderWidth(1), style.BorderColor(widgets.Line), style.Radius(14), style.Overflow(style.Clip)).Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for i, v := range bots {
				v := v
				if i > 0 {
					ui.Box().Key("sep:"+v.ID).Style(style.Width(style.Fill), style.Padding(0, 0, 0, 64)).Children(func() {
						ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(widgets.Line))
					})
				}
				ui.Row().Key("card:"+v.ID).Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(12), style.Align(style.Center)).Children(func() {
					// TODO(mygo 1.0): botTile no longer takes a context: give the key to the element it makes with .Key
					botTile(v.Agent, v.Paused, 36)
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
						ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
							ui.Text(v.Name).Style(style.FontSize(14), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"))
							if v.Agent != "" {
								badge(model.AgentName(v.Agent))
							}
							if v.Paused {
								botStatusPill(tr("Paused"), autoWarn, autoWarnBg)
							}
						})
						if v.Purpose != "" {
							ui.Text(v.Purpose).Style(style.FontSize(12), style.TextColor(widgets.Muted), style.SingleLine(true), style.Ellipsis("…"))
						}
					})
					// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
					widgets.SmallButton(tr("Open chat"), false).Key("chat:" + v.ID).OnClick(func() {
						defer app.Bump()
						app.openBotChat(v.ID, false)
					})
					widgets.SmallButton(tr("Manage"), false).Key("edit:" + v.ID).OnClick(func() {
						defer app.Bump()
						app.ShowBotDetail(v.ID)
					})
				})
			}
		})
	})
}

func (app *App) botCreateView() {

	b := &app.Bots
	ui.Column().Style(style.Width(style.Fill), style.MaxWidth(680), style.AlignSelf(style.Center), style.Gap(22)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
			// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			widgets.Quiet().Key("back-bots").Style(style.Height(30)).Style(style.PaddingX(8)).Style(style.Gap(4)).Children(func() {
				widgets.Icon("chevron-left", 14, widgets.Muted)
				ui.Text(tr("Bots")).Style(style.FontSize(12), style.TextColor(widgets.Muted))
			}).OnClick(func() {
				defer app.Bump()
				b.Mode = ""
			})
		})
		widgets.SettingsHeader(tr("New bot"), tr("Personal agents with Markdown SOUL.md and MEMORY.md that coordinate work across your registered projects."), nil)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if b.Err != "" {
			ui.Text(b.Err).Style(style.FontSize(12), style.TextColor(widgets.Danger), style.Padding(0, 2, 0, 2))
		}
		widgets.SettingsGroup(tr("Identity"), "",
			func() {
				widgets.SettingRow(tr("Name"), tr("Shown in the sidebar and used for its Markdown home folder."), func() {
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep b.NewName in a *ui.Signal and pass it
					ui.TextInput(widgets.ValueSignal(&b.NewName)).Placeholder(tr("For example, Scout")).Key("bot-name").Label(tr("Name")).Style(style.Width(240)).AutoFocus()
				})
			},
			func() {
				ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
					widgets.SettingLabel(tr("Purpose"), tr("Written to SOUL.md as the bot's starting mission."))
					// TODO(mygo 1.0): ui.TextArea takes a signal in 1.0, not a pointer: keep b.NewPurpose in a *ui.Signal and pass it
					ui.TextArea(widgets.ValueSignal(&b.NewPurpose)).Lines(3, 6).Placeholder(tr("Optional: what this bot is for and how it should work")).Key("bot-purpose").Label(tr("Purpose")).Style(style.Width(style.Fill))
				})
			},
		)
		// TODO(mygo 1.0): botAgentList no longer takes a context: give the key to the element it makes with .Key
		app.botAgentList(tr("Default agent"), b.NewAgent, func(id string) {
			b.NewAgent = id
		})
		// TODO(mygo 1.0): permissionList no longer takes a context: give the key to the element it makes with .Key
		permissionList(tr("Permission mode"),
			tr("Controls whether this bot asks for approval before running commands or editing files."),
			agentpolicy.Normalize(b.NewPolicy), func(v string) {
				b.NewPolicy = v
			})
		ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8), style.Align(style.Center)).Children(func() {
			widgets.SmallButton(tr("Cancel"), b.Saving).Key("cancel-create").OnClick(func() {
				defer app.Bump()
				b.Mode = ""
			})
			create := ui.PrimaryButton(tr("Create bot")).Key("create-bot-submit").Disabled(b.Saving || !slices.Contains(app.C.AvailableAgents(), b.NewAgent) || strings.TrimSpace(b.NewName) == "")
			// TODO(mygo 1.0): this handler changes b.Saving, b.Err, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			create.OnClick(func() {
				defer app.Bump()
				b.Saving = true
				b.Err = ""
				in := bot.CreateInput{
					Name:    b.NewName,
					Purpose: b.NewPurpose,
					Agent:   b.NewAgent,
					Policy:  b.NewPolicy,
				}
				go func() {
					v, err := app.C.CreateBot(in)
					app.C.Dispatch(func() {
						app.Bots.Saving = false
						if err != nil {
							app.Bots.Err = err.Error()
							return
						}
						app.openBotChat(v.ID, false)
					})
				}()
			})
		})
	})
}

func (app *App) botAgentList(title, selected string, pick func(string)) {
	agents := app.C.AvailableAgents()
	rows := make([]func(), 0, len(agents))
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	for _, id := range agents {
		id := id
		rows = append(rows, func() {
			b := ui.ButtonBase().Key("agent:"+id).Style(style.Direction(style.Horizontal), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(46), style.Align(style.Center), style.Gap(12), style.Padding(8, 14), style.Cursor(style.CursorPointer)).Label(model.AgentName(id))
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			b.Style(style.Hover(style.Background(widgets.Hover)))
			// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
			b.Style(widgets.HoverColors)
			b.Children(func() {
				widgets.AgentIcon(id, 18)
				ui.Text(model.AgentName(id)).Style(style.FontSize(13), style.TextColor(widgets.Ink), style.Grow(1))
				if selected == id {
					widgets.Icon("check", 16, widgets.Ink)
				}
			})
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			b.OnClick(func() {
				defer app.Bump()
				if selected != id {
					pick(id)
				}
			})
		})
	}
	widgets.SettingsList(title, "", rows...)
}

// botDetailView follows Miya's macOS System Settings visual language: an
// identity header and centered icon-over-label toolbar over one 680px column
// of grouped SettingsGroup panes.
func (app *App) botDetailView() {

	b := &app.Bots
	ui.Column().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(22)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.MaxWidth(680), style.MinWidth(0), style.Gap(16)).Children(func() {
			// Top identity bar
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(12)).Children(func() {
				// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
				widgets.ToolButton("chevron-left", tr("Bots")).Key("detail-back").OnClick(func() {
					defer app.Bump()
					b.Mode = ""
				})
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if b.Detail != nil {
					d := b.Detail
					// TODO(mygo 1.0): botTile no longer takes a context: give the key to the element it makes with .Key
					botTile(d.Bot.Agent, d.Bot.Paused, 38)
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
						ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
							ui.Text(d.Bot.Name).Style(style.FontSize(18), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"))
							if d.Bot.Paused {
								botStatusPill(tr("Paused"), autoWarn, autoWarnBg)
							} else {
								botStatusPill(tr("Active"), autoOK, autoOKBg)
							}
						})
						if d.Bot.Agent != "" {
							ui.Text(model.AgentName(d.Bot.Agent)).Style(style.FontSize(12), style.TextColor(widgets.Muted), style.SingleLine(true))
						}
					})
					ui.PrimaryButton(tr("Open chat")).Key("open-chat").OnClick(func() {
						defer app.Bump()
						app.openBotChat(d.Bot.ID, false)
					})
				}
			})

			if b.Detail != nil {
				// TODO(mygo 1.0): botToolbar no longer takes a context: give the key to the element it makes with .Key
				app.botToolbar(b.Detail)
			}
		})

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if b.Loading && b.Detail == nil {
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Spinner().Style(style.FontSize(12))
				ui.Text(tr("Loading…")).Style(style.TextColor(widgets.Muted))
			})
			return
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if b.Detail == nil {
			if b.Err != "" {
				ui.Text(b.Err).Style(style.FontSize(12), style.TextColor(widgets.Danger))
			}
			return
		}
		d := b.Detail

		// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
		ui.Column().Key(fmt.Sprint("bot-pane:", d.Bot.ID, ":", b.Tab)).Style(style.Width(style.Fill), style.MaxWidth(680), style.MinWidth(0), style.Gap(22)).Style(widgets.CrossFade).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if b.Err != "" {
				ui.Row().Key("bot-err").Style(style.Width(style.Fill), style.Padding(10, 14), style.Gap(8), style.Align(style.Center), style.Background(autoBadBg), style.Radius(10)).Style(widgets.Reveal).Children(func() {
					widgets.Icon("alert-circle", 15, widgets.Danger)
					ui.Text(b.Err).Style(style.FontSize(12), style.TextColor(widgets.Danger), style.Grow(1)).Selectable()
				})
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if b.StatusNote != "" {
				ui.Row().Key("bot-note").Style(style.Width(style.Fill), style.Padding(10, 14), style.Gap(8), style.Align(style.Center), style.Background(autoOKBg), style.Radius(10)).Style(widgets.Reveal).Children(func() {
					widgets.Icon("check", 15, autoOK)
					ui.Text(b.StatusNote).Style(style.FontSize(12), style.TextColor(autoOK), style.Grow(1))
				})
			}

			switch b.Tab {
			case BotTabMemory:
				app.botMemoryPane(d)
			case BotTabRoutines:
				app.botRoutinesPane(d)
			case BotTabChannels:
				app.botChannelsPane(d)
			default:
				app.botGeneralPane(d)
			}
		})
	})
}

func (app *App) botToolbar(d *bot.Detail) {
	ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Justify(style.Center), style.Gap(4), style.Padding(3)).Role(ui.RoleTabList).Children(func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for i, pane := range botPanes() {
			i, pane := i, pane
			chosen := app.Bots.Tab == i
			b := ui.ButtonBase().Key("tab:"+pane.icon).Style(style.Direction(style.Vertical), style.Align(style.Center), style.Justify(style.Center), style.Gap(3), style.MinWidth(84), style.Height(54), style.Padding(0, 12, 0, 12), style.Radius(8), style.Cursor(style.CursorPointer)).Label(pane.title)
			color, weight := widgets.Muted, 400
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			switch {
			case chosen:
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				b.Style(style.Background(widgets.Chosen))
				color, weight = widgets.Ink, 500
			default:
				b.Style(style.Hover(style.Background(widgets.Hover), style.TextColor(widgets.Ink)))
			}
			// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
			b.Style(widgets.HoverColors)
			b.Children(func() {
				widgets.Icon(pane.icon, 21, color)
				ui.Row().Style(style.Align(style.Center), style.Gap(4)).Children(func() {
					ui.Text(pane.title).Style(style.FontSize(11), style.FontWeight(style.Weight(weight)), style.TextColor(color), style.SingleLine(true))
					if i == BotTabRoutines && len(d.Attention) > 0 {
						ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(autoWarn), style.NoShrink(true))
					} else if i == BotTabChannels && d.Bot.EnabledChannels > 0 {
						ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(autoOK), style.NoShrink(true))
					}
				})
			})
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			b.OnClick(func() {
				defer app.Bump()
				if !chosen {
					app.Bots.Tab = i
					app.Bots.StatusNote = ""
					app.Bots.Err = ""
				}
			})
		}
	})
}

func (app *App) botGeneralPane(d *bot.Detail) {

	b := &app.Bots

	// Attention banner when waiting items exist
	if len(d.Attention) > 0 {
		app.botAttentionGroup(d)
	}

	// Identity & state
	widgets.SettingsGroup(tr("Profile & runtime"), "",
		func() {
			widgets.SettingRow(tr("Name"), tr("Display name shown in the sidebar and conversations."), func() {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep b.EditName in a *ui.Signal and pass it
				draft := ui.NewSignal(b.EditName)
				in := ui.TextInput(draft)
				in.OnChange(func() { b.EditName = draft.Peek() })
				in.Key("edit-name").Label(tr("Name")).Style(style.Width(220))
				disabled := func() bool {
					app.revSignal().Get()
					name := strings.TrimSpace(draft.Get())
					return b.Saving || name == "" || name == d.Bot.Name
				}
				save := func() {
					if !disabled() {
						name := strings.TrimSpace(draft.Peek())
						app.updateBotField(d.Bot.ID, d.Bot.Version, bot.UpdateInput{Name: &name}, tr("Saved"))
					}
				}
				widgets.SmallButton(tr("Save"), disabled).Key("save-name").OnClick(save)
				in.OnSubmit(save)
			})
		},
		func() {
			widgets.SettingRow(tr("Home folder"), tr("Stores SOUL.md, MEMORY.md, topic notes, and bot skills."), func() {
				ui.Text(d.Bot.HomePath).Style(style.Font(widgets.MonoFont), style.FontSize(11), style.TextColor(widgets.Muted), style.MaxWidth(320), style.SingleLine(true), style.Ellipsis("…")).Selectable()
			})
		},
		func() {
			widgets.SettingSwitch("pause-bot", tr("Pause bot"),
				tr("Temporarily stops new turns, Look around checks, and external channels for this bot."),
				d.Bot.Paused, b.Saving, func(next bool) {
					app.updateBotField(d.Bot.ID, d.Bot.Version, bot.UpdateInput{Paused: &next}, "")
				})
		},
	)

	// Default agent picker
	// TODO(mygo 1.0): botAgentList no longer takes a context: give the key to the element it makes with .Key
	app.botAgentList(tr("Default agent"), d.Bot.Agent, func(id string) {
		if b.Saving {
			return
		}
		b.EditAgent = id
		app.updateBotField(d.Bot.ID, d.Bot.Version, bot.UpdateInput{Agent: &id}, tr("Saved"))
	})

	// Permission mode — reuses Miya's native Settings permissionList
	// TODO(mygo 1.0): permissionList no longer takes a context: give the key to the element it makes with .Key
	permissionList(tr("Permission mode"),
		tr("Controls whether this bot asks for approval before running commands or editing files."),
		agentpolicy.Normalize(d.Bot.Policy), func(pol string) {
			if b.Saving {
				return
			}
			b.EditPolicy = pol
			app.updateBotField(d.Bot.ID, d.Bot.Version, bot.UpdateInput{Policy: &pol}, tr("Saved"))
		})

	// Danger zone
	widgets.SettingsGroup(tr("Danger zone"), "",
		func() {
			widgets.SettingRow(tr("Reset conversation"),
				tr("Clear the current chat context and start fresh. Keeps SOUL.md and MEMORY.md."), func() {
					widgets.SmallButton(tr("Reset conversation"), b.Saving).Key("reset-bot-chat").OnClick(func() {
						defer app.Bump()
						app.openBotChat(d.Bot.ID, true)
					})
				})
		},
		func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if b.ConfirmDelete == d.Bot.ID {
				widgets.SettingRow(tr("Delete this bot and its home folder?"),
					tr("Removes SOUL.md, MEMORY.md, channel secrets, and linked Look around automation."), func() {
						widgets.SmallButton(tr("Cancel"), b.Saving).Key("cancel-delete-bot").OnClick(func() {
							defer app.Bump()
							b.ConfirmDelete = ""
						})
						del := widgets.Quiet().Key("confirm-delete-bot").Style(style.Height(26)).Style(style.PaddingX(10)).Style(style.Radius(6)).Style(style.BorderWidth(1), style.BorderColor(widgets.Danger)).Style(style.Background(autoBadBg)).Disabled(b.Saving)
						del.Children(func() {
							ui.Text(tr("Confirm delete")).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(widgets.Danger))
						})
						del.OnClick(func() {
							defer app.Bump()
							id := d.Bot.ID
							b.Saving = true
							go func() {
								err := app.C.DeleteBot(id, true)
								app.C.Dispatch(func() {
									app.Bots.Saving = false
									if err != nil {
										app.Bots.Err = err.Error()
										return
									}
									app.Bots.ConfirmDelete = ""
									app.Bots.Detail = nil
									app.Bots.Mode = ""
								})
							}()
						})
					})
			} else {
				widgets.SettingRow(tr("Delete bot"),
					tr("Permanently remove this bot and its Markdown files."), func() {
						btn := widgets.Quiet().Key("delete-bot").Style(style.Height(26)).Style(style.PaddingX(10)).Style(style.Radius(6)).Style(style.BorderWidth(1), style.BorderColor(widgets.Border)).Style(style.Background(widgets.Panel)).Disabled(b.Saving)
						btn.Children(func() { ui.Text(tr("Delete bot")).Style(style.FontSize(12), style.TextColor(widgets.Danger)) })
						btn.OnClick(func() {
							defer app.Bump()
							b.ConfirmDelete = d.Bot.ID
						})
					})
			}
		},
	)
}

func (app *App) botMemoryPane(d *bot.Detail) {

	b := &app.Bots

	// SOUL.md
	soulDirty := b.SoulText != d.Soul
	widgets.SettingsGroupActions("SOUL.md",
		tr("Loaded at the start of every chat and whenever it changes on disk."),
		func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if soulDirty {
				ui.PrimaryButton(tr("Save")).Key("save-soul").Disabled(b.Saving).OnClick(func() {
					defer app.Bump()
					app.saveBotMarkdown(d.Bot.ID, &b.SoulText, nil)
				})
			} else {
				// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
				widgets.SmallButton(tr("Save"), b.Saving).Key("save-soul").OnClick(func() {
					defer app.Bump()
					app.saveBotMarkdown(d.Bot.ID, &b.SoulText, nil)
				})
			}
		},
		func() {
			// TODO(mygo 1.0): ui.TextArea takes a signal in 1.0, not a pointer: keep b.SoulText in a *ui.Signal and pass it
			ui.TextArea(widgets.ValueSignal(&b.SoulText)).Lines(8, 18).Key("soul-editor").Style(style.Width(style.Fill), style.Font(widgets.MonoFont), style.FontSize(12)).Label("SOUL.md")
		},
	)

	// MEMORY.md
	memDirty := b.MemoryText != d.Memory
	memRows := []func(){
		func() {
			// TODO(mygo 1.0): ui.TextArea takes a signal in 1.0, not a pointer: keep b.MemoryText in a *ui.Signal and pass it
			ui.TextArea(widgets.ValueSignal(&b.MemoryText)).Lines(8, 18).Key("memory-editor").Style(style.Width(style.Fill), style.Font(widgets.MonoFont), style.FontSize(12)).Label("MEMORY.md")
		},
		func() {
			help := tr("Deduplicate repeated facts and redact secret-like lines overnight when idle.")
			if d.MemoryTidy.LastSummary != "" {
				help = d.MemoryTidy.LastSummary
			}
			widgets.SettingSwitch("toggle-auto-tidy", tr("Nightly auto-tidy"), help, d.MemoryTidy.Enabled, b.Saving, func(next bool) {
				app.updateBotField(d.Bot.ID, d.Bot.Version, bot.UpdateInput{MemoryTidy: &next}, "")
			})
		},
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(d.MemoryTopics) > 0 {
		memRows = append(memRows, func() {
			widgets.SettingRow(tr("Topic files"), tr("Additional notes stored in memory/."), func() {
				ui.Row().Style(style.Wrap(true), style.Gap(6), style.Justify(style.End), style.MaxWidth(340)).Children(func() {
					for _, topic := range d.MemoryTopics {
						badge(topic)
					}
				})
			})
		})
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(d.Skills) > 0 {
		memRows = append(memRows, func() {
			widgets.SettingRow(tr("Bot skills"), tr("Reusable instructions stored in skills/."), func() {
				ui.Row().Style(style.Wrap(true), style.Gap(6), style.Justify(style.End), style.MaxWidth(340)).Children(func() {
					for _, sk := range d.Skills {
						badge(sk)
					}
				})
			})
		})
	}

	widgets.SettingsGroupActions("MEMORY.md",
		tr("Durable dated facts maintained across chats. Never store API keys or passwords here."),
		func() {
			widgets.SmallButton(tr("Tidy now"), b.Saving).Key("tidy-memory").OnClick(func() {
				defer app.Bump()
				b.Saving = true
				b.Err = ""
				b.StatusNote = ""
				id := d.Bot.ID
				go func() {
					next, res, err := app.C.TidyBotMemory(id)
					app.C.Dispatch(func() {
						app.Bots.Saving = false
						if err != nil {
							app.Bots.Err = err.Error()
							return
						}
						if res.Changed {
							app.Bots.StatusNote = tr("Tidied MEMORY.md")
						} else {
							app.Bots.StatusNote = tr("MEMORY.md is already tidy")
						}
						app.applyBotDetail(next)
					})
				}()
			})
			if d.Bot.CanUndoMem {
				widgets.SmallButton(tr("Undo"), b.Saving).Key("undo-memory").OnClick(func() {
					defer app.Bump()
					b.Saving = true
					b.Err = ""
					id := d.Bot.ID
					go func() {
						next, err := app.C.UndoBotMemory(id)
						app.C.Dispatch(func() {
							app.Bots.Saving = false
							if err != nil {
								app.Bots.Err = err.Error()
								return
							}
							app.Bots.StatusNote = tr("Restored previous MEMORY.md")
							app.applyBotDetail(next)
						})
					}()
				})
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if memDirty {
				ui.PrimaryButton(tr("Save")).Key("save-memory").Disabled(b.Saving).OnClick(func() {
					defer app.Bump()
					app.saveBotMarkdown(d.Bot.ID, nil, &b.MemoryText)
				})
			} else {
				widgets.SmallButton(tr("Save"), b.Saving).Key("save-memory").OnClick(func() {
					defer app.Bump()
					app.saveBotMarkdown(d.Bot.ID, nil, &b.MemoryText)
				})
			}
		},
		memRows...,
	)
}

func (app *App) updateBotField(id string, version uint64, in bot.UpdateInput, note string) {
	b := &app.Bots
	b.Saving = true
	b.Err = ""
	if note != "" {
		b.StatusNote = ""
	}
	in.ID = id
	in.Version = version
	go func() {
		_, err := app.C.UpdateBot(in)
		app.C.Dispatch(func() {
			app.Bots.Saving = false
			if err != nil {
				app.Bots.Err = err.Error()
				return
			}
			if note != "" {
				app.Bots.StatusNote = note
			}
			app.loadBotDetail(id)
		})
	}()
}

func (app *App) saveBotMarkdown(id string, soul, mem *string) {
	b := &app.Bots
	b.Saving = true
	b.Err = ""
	b.StatusNote = ""
	in := bot.FilesUpdate{ID: id}
	if soul != nil {
		s := *soul
		in.Soul = &s
	}
	if mem != nil {
		m := *mem
		in.Memory = &m
	}
	go func() {
		next, err := app.C.SaveBotFiles(in)
		app.C.Dispatch(func() {
			app.Bots.Saving = false
			if err != nil {
				app.Bots.Err = err.Error()
				return
			}
			app.Bots.StatusNote = tr("Saved")
			app.applyBotDetail(next)
		})
	}()
}
