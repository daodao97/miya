package desktopui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	agentpolicy "miya/internal/agent/policy"
	"miya/internal/agent/profile"
	"miya/internal/appmodel"
	"miya/internal/bot"
	"miya/internal/chat/model"
	projectfiles "miya/internal/project/files"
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
	Feed          widgets.WorkFeed
	Mode          string // "", "create", "detail"
	Tab           int    // BotTabGeneral..BotTabChannels
	SelectedID    string
	loadSeq       uint64
	Loading       bool
	Saving        bool
	Err           string
	StatusNote    string
	ConfirmDelete string
	RemoveFiles   bool

	// Create form fields
	Group        widgets.GroupDraft
	NewName      string
	NewAvatar    string
	NewPurpose   string
	NewAgent     string
	NewProfileID string
	NewPolicy    string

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
	NewRuleText      string
	ModelMenuOpen    bool
	RevisionSeen     uint64

	// Channel editor fields
	bot.ChannelForm
}

func (app *App) ShowNewBot() {
	b := &app.Bots
	b.Mode = "create"
	b.Err = ""
	b.StatusNote = ""
	b.Group = widgets.GroupDraft{}
	b.NewName = ""
	b.NewAvatar = ""
	b.NewPurpose = ""
	agents := app.C.AvailableAgents()
	if !slices.Contains(agents, b.NewAgent) {
		b.NewAgent = textutil.FirstNonEmpty(agents...)
		if id := app.C.CurrentAgent(); slices.Contains(agents, id) {
			b.NewAgent = id
		}
	}
	b.NewProfileID = ""
	if b.NewAgent != "" && b.NewAgent == app.C.CurrentAgent() {
		b.NewProfileID = app.C.CurrentProfileID()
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
		b.Detail = nil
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
	b.loadSeq++
	seq := b.loadSeq
	b.Loading = true
	b.Err = ""
	go func() {
		detail, err := app.C.BotDetail(id)
		app.C.Dispatch(func() {
			if app.Bots.SelectedID != id || app.Bots.loadSeq != seq {
				return
			}
			defer app.Bump()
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

// A group can host read-only delegated sessions. Those are execution
// transcripts, so they keep their own title and development controls.
func (app *App) chatBot() (bot.View, bool) {
	if app.C.Current().IsDelegatedRun() {
		return bot.View{}, false
	}
	return app.workspaceBot()
}

func (app *App) workspaceBot() (bot.View, bool) {
	state := app.C.State()
	if state.Bots != nil {
		for _, v := range state.Bots() {
			if v.HomePath != "" && v.HomePath == state.Cwd {
				return v, true
			}
		}
	}
	return bot.View{}, false
}

func (app *App) openBotChat(id string, fresh bool) {
	if err := app.C.OpenBot(id, fresh); err != nil {
		app.Notice = err.Error()
		return
	}
	app.Workspace = app.C.State().Cwd
	app.ExpandedProject = ""
	app.Section = ""
	t := app.C.Current()
	if app.C.DesktopThreadUnread(t) && !t.Busy {
		app.RevealLatestReply(t.ID)
	}
	app.RequestDesktopRead(t)
	app.focusComposer = true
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

// sidebarBots renders the Bots section in the left sidebar. Clicking a bot
// opens its chat directly; bot settings are available from the chat header's
// top-right gear button and the row's context menu.
func (app *App) sidebarBots() {

	ui.Row().Key("bots-heading").Style(style.Align(style.Center), style.Margin(8, 0, 0, 0), style.Padding(0, 12, 0, 20), style.Gap(2)).Style(widgets.Follow).Children(func() {
		ui.Text(tr("Bots")).Style(style.FontSize(11), style.TextColor(widgets.Faint), style.Grow(1))
		ui.DynamicOn(func() string {
			app.revSignal().Get()
			if app.Section == "Bots" {
				return app.Bots.Mode
			}
			return ""
		}, func(activeMode string) {
			for _, entry := range []struct{ mode, icon, label string }{
				{"messages", "message-circle", tr("Messages")},
				{"items", "list-check", tr("Work items")},
			} {
				active := activeMode == entry.mode
				btn := widgets.Quiet().Key("inbox-"+entry.mode).Style(style.Width(32), style.Justify(style.Center), style.Padding(0), widgets.HoverColors).Label(entry.label).Tooltip(entry.label)
				if active {
					btn.Style(style.Background(widgets.Chosen))
				}
				btn.Children(func() {
					fg := widgets.Muted
					if active {
						fg = widgets.Ink
					}
					widgets.Icon(entry.icon, 16, fg)
				}).OnClick(func() {
					app.Bots.Mode = entry.mode
					app.Bots.Feed.Reset()
					app.Section = "Bots"
					app.closeMenus()
					app.Bump()
				})
			}
		})
		widgets.ToolButton("plus", tr("New bot")).Key("add-bot").OnClick(func() {
			defer app.Bump()
			app.ShowNewBot()
		})
	})
	// The sidebar outlives workspace changes and even the initial bot sync.
	// Only rebuild rows when a visible property or their menu version changes.
	type row struct {
		v                                    bot.View
		active, busy, waiting, unread, ready bool
	}
	rows := ui.NewMemoFunc(func() []row {
		app.track()
		state := app.C.State()
		if state.Bots == nil {
			return nil
		}
		bots := state.Bots()
		collaboration := app.C.CollaborationCapabilities()
		out := make([]row, 0, len(bots))
		for _, v := range bots {
			active := app.Section == "" && state.Cwd == v.HomePath && !app.C.Current().IsDelegatedRun() ||
				(app.Section == "Bots" && app.Bots.Mode == "detail" && app.Bots.SelectedID == v.ID)
			waiting, unread := app.projectAttention(v.HomePath)
			ready := slices.ContainsFunc(app.botThreads(v.HomePath), func(t model.Thread) bool {
				return collaboration.ResultReady(state.ReferenceSource, t)
			})
			out = append(out, row{v, active, app.C.ProjectBusy(v.HomePath), waiting, unread, ready})
		}
		return out
	}, func(a, b []row) bool {
		return slices.EqualFunc(a, b, func(a, b row) bool {
			return a.v.ID == b.v.ID && a.v.Version == b.v.Version && a.active == b.active &&
				a.busy == b.busy && a.waiting == b.waiting && a.unread == b.unread && a.ready == b.ready
		})
	})
	ui.Dynamic(func() {
		bots := rows.Get()
		if len(bots) == 0 {
			return
		}
		ui.Column().Key("bots-list").Style(style.Padding(0, 12, 0, 12), style.Gap(3)).Style(widgets.Follow).Children(func() {
			for _, item := range bots {
				v, active, busy, waiting, unread := item.v, item.active, item.busy, item.waiting, item.unread
				hasStatus := waiting || busy || unread

				wrap := ui.Box().Key("bot:" + v.ID).Style(style.Width(style.Fill)).Style(widgets.RowMotion)
				wrap.ContextMenu(func(m *ui.Menu) { app.botMenu(m, v) })
				wrap.Children(func() {
					row := widgets.Quiet().Key("open").Label(v.Name).Style(style.Width(style.Fill)).Style(style.Height(34)).Style(style.Gap(8)).Style(style.FontSize(13)).Style(style.Overflow(style.Clip)).Style(widgets.HoverColors)
					if active {
						row.Style(style.Background(widgets.Chosen))
					}
					rightClearance := float32(0)
					if hasStatus {
						rightClearance = 24
					}
					row.Children(func() {
						if v.Paused {
							widgets.Icon("player-pause", 16, widgets.Muted)
						} else {
							widgets.BotAvatarView(v, 24)
						}
						ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Gap(6), style.Overflow(style.Clip), style.Margin(0, rightClearance, 0, 0)).Children(func() {
							nameEl := ui.Text(v.Name).Style(style.SingleLine(true), style.Ellipsis("…"))
							if item.ready && !waiting && !busy {
								nameEl.Style(style.Grow(1), style.MinWidth(0))
								ui.Text(tr("Result ready")).Style(style.FontSize(11), style.TextColor(widgets.Muted), style.NoShrink(true), style.SingleLine(true))
							}
							if v.Paused {
								nameEl.Style(style.TextColor(widgets.Muted))
							} else if active {
								nameEl.Style(style.TextColor(widgets.Ink)).Style(style.FontWeight(500))
							} else {
								nameEl.Style(style.TextColor(widgets.Ink))
							}
						})
					})
					row.OnClick(func() {
						defer app.Bump()
						app.openBotChat(v.ID, false)
					})
					if hasStatus {
						ui.Row().Key("status").Style(style.Position(style.Absolute), style.Right(5), style.Top(1), style.Width(24), style.Height(32), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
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
				})
			}
		})
	})
}

func (app *App) botThreads(homePath string) []model.Thread {
	st := app.C.State()
	if homePath == st.Cwd {
		return st.Threads()
	}
	return st.ProjectCache[homePath]
}

func (app *App) botMenu(m *ui.Menu, v bot.View) {
	m.Item(tr("Open chat")).OnClick(func() {
		defer app.Bump()
		app.openBotChat(v.ID, false)
	})
	var dismissible []struct {
		thread  model.Thread
		version int64
	}
	for _, t := range app.botThreads(v.HomePath) {
		if version := app.C.WaitingVersion(t); version > 0 {
			dismissible = append(dismissible, struct {
				thread  model.Thread
				version int64
			}{t, version})
		}
	}
	if len(dismissible) > 0 {
		m.Separator()
		m.Item(tr("Clear waiting status")).OnClick(func() {
			defer app.Bump()
			for _, item := range dismissible {
				app.C.DismissWaiting(item.thread, item.version)
			}
		})
	}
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
				defer app.Bump()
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
	if b.Mode == "detail" && b.SelectedID != "" && !b.Loading && b.Err == "" && (b.Detail == nil || b.Detail.Bot.ID != b.SelectedID) {
		app.loadBotDetail(b.SelectedID)
	}
	switch b.Mode {
	case "messages", "items":
		app.botInbox()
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
			for i, v := range bots {
				if i > 0 {
					ui.Box().Key("sep:"+v.ID).Style(style.Width(style.Fill), style.Padding(0, 0, 0, 64)).Children(func() {
						ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(widgets.Line))
					})
				}
				ui.Row().Key("card:"+v.ID).Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(12), style.Align(style.Center)).Children(func() {
					if v.Paused {
						botTile(v.Agent, true, 36)
					} else {
						widgets.BotAvatarView(v, 36)
					}
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
						ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
							ui.Text(v.Name).Style(style.FontSize(14), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"))
							if v.Agent != "" {
								badge(model.AgentName(v.Agent))
							}
							if v.ProfileID != "" && v.ProfileID != profile.LegacyID(v.Agent) {
								badge(app.profileDisplayName(v.ProfileID))
							}
							if v.Paused {
								botStatusPill(tr("Paused"), autoWarn, autoWarnBg)
							}
						})
						if v.Purpose != "" {
							ui.Text(v.Purpose).Style(style.FontSize(12), style.TextColor(widgets.Muted), style.SingleLine(true), style.Ellipsis("…"))
						}
					})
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
			widgets.Quiet().Key("back-bots").Style(style.Height(30)).Style(style.PaddingX(8)).Style(style.Gap(4)).Children(func() {
				widgets.Icon("chevron-left", 14, widgets.Muted)
				ui.Text(tr("Bots")).Style(style.FontSize(12), style.TextColor(widgets.Muted))
			}).OnClick(func() {
				defer app.Bump()
				b.Mode = ""
			})
		})
		widgets.SettingsHeader(tr("New bot"), tr("Personal agents with Markdown SOUL.md and MEMORY.md that coordinate work across your registered projects."), nil)
		if b.Err != "" {
			ui.Text(b.Err).Style(style.FontSize(12), style.TextColor(widgets.Danger), style.Padding(0, 2, 0, 2))
		}
		if cap := app.C.CollaborationCapabilities(); cap != nil && cap.BotGroups {
			b.Group.Draw(app.C.BotViews(), &b.NewName, b.Saving, 13, app.Bump)
		}
		if b.Group.Mode == "" {
			widgets.SettingsGroup(tr("Starter templates"), tr("Optional presets to prefill name and mission."), func() {
				ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(8)).Children(func() {
					for _, tpl := range widgets.BotRoleTemplates() {
						tpl := tpl
						active := strings.TrimSpace(b.NewName) == tpl.Name && strings.TrimSpace(b.NewPurpose) == tpl.Purpose
						btn := widgets.Quiet().Key("tpl:"+tpl.ID).Label(tpl.Name).Disabled(b.Saving).Style(
							style.Height(30),
							style.Padding(0, 12, 0, 12),
							style.Radius(8),
							style.BorderWidth(1),
							style.BorderColor(widgets.Border),
							style.Background(widgets.Panel),
							widgets.HoverColors,
						)
						if active {
							btn.Style(style.Background(widgets.Chosen), style.BorderColor(widgets.Accent))
						}
						btn.Children(func() {
							ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
								widgets.BotAvatarBySpec(tpl.Avatar, tpl.Name, tpl.Name, false, false, 18, widgets.Chosen, widgets.Ink)
								ui.Text(tpl.Name).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(widgets.Ink), style.SingleLine(true))
							})
						}).OnClick(func() {
							defer app.Bump()
							b.NewName = tpl.Name
							b.NewPurpose = tpl.Purpose
							b.NewAvatar = tpl.Avatar
						})
					}
				})
			})
		}
		widgets.SettingsGroup(tr("Identity"), "",
			func() {
				widgets.SettingRow(tr("Name"), tr("Shown in the sidebar and used for its Markdown home folder."), func() {
					ui.TextInput(widgets.ValueSignal(&b.NewName)).Placeholder(tr("For example, Scout")).Key("bot-name").Label(tr("Name")).Style(style.Width(240)).AutoFocus()
				})
			},
			func() {
				ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
					widgets.SettingLabel(tr("Purpose"), tr("Written to SOUL.md as the bot's starting mission."))
					ui.TextArea(widgets.ValueSignal(&b.NewPurpose)).Lines(3, 6).Placeholder(tr("Optional: what this bot is for and how it should work")).Key("bot-purpose").Label(tr("Purpose")).Style(style.Width(style.Fill))
				})
			},
			func() {
				ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
					widgets.SettingLabel(tr("Avatar"), tr("Pick a built-in shape and color for this bot."))
					widgets.BotAvatarPicker(b.NewAvatar, b.NewName, b.NewName, b.Group.Mode != "", false, b.Saving, false, func(av string) {
						b.NewAvatar = av
						app.Bump()
					})
				})
			},
		)
		app.botAgentList(tr("Default agent"), b.NewAgent, func(id string) {
			b.NewAgent = id
			b.NewProfileID = ""
		})
		app.botProfileList(tr("Profile"), b.NewAgent, b.NewProfileID, func(pid string) {
			b.NewProfileID = pid
		})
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
			create := ui.PrimaryButton(b.Group.SubmitLabel()).Key("create-bot-submit").Disabled(b.Saving || !slices.Contains(app.C.AvailableAgents(), b.NewAgent) || b.Group.MissingMembers() || strings.TrimSpace(b.NewName) == "")
			create.OnClick(func() {
				defer app.Bump()
				b.Saving = true
				b.Err = ""
				in := bot.CreateInput{
					Name:    b.NewName,
					Avatar:  b.NewAvatar,
					Purpose: b.NewPurpose,
					Members: b.Group.Members, Starters: b.Group.Starters(b.NewName),
					Agent:     b.NewAgent,
					ProfileID: b.NewProfileID,
					Policy:    b.NewPolicy,
				}
				go func() {
					v, err := app.C.CreateBot(in)
					app.C.Dispatch(func() {
						defer app.Bump()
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
	for _, id := range agents {
		rows = append(rows, func() {
			b := ui.ButtonBase().Key("agent:"+id).Style(style.Direction(style.Horizontal), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(46), style.Align(style.Center), style.Gap(12), style.Padding(8, 14), style.Cursor(style.CursorPointer)).Label(model.AgentName(id))
			b.Style(style.Hover(style.Background(widgets.Hover)))
			b.Style(widgets.HoverColors)
			b.Children(func() {
				widgets.AgentIcon(id, 18)
				ui.Text(model.AgentName(id)).Style(style.FontSize(13), style.TextColor(widgets.Ink), style.Grow(1))
				if selected == id {
					widgets.Icon("check", 16, widgets.Ink)
				}
			})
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

func (app *App) botProfileList(title, agentID, selectedProfileID string, pick func(string)) {
	if agentID == "" {
		return
	}
	usable := app.usableProfilesForAgent(agentID)
	cur := strings.TrimSpace(selectedProfileID)
	show := len(usable) > 1 || (cur != "" && cur != profile.LegacyID(agentID))
	if !show {
		return
	}
	effective := cur
	if effective == "" {
		effective = app.defaultProfileForAgent(agentID)
	}
	rows := make([]func(), 0, len(usable)+1)
	listed := false
	for _, v := range usable {
		if v.ID == effective {
			listed = true
		}
		rows = append(rows, func() {
			label := textutil.FirstNonEmpty(v.Name, v.ID)
			b := ui.ButtonBase().Key("profile:"+v.ID).Style(style.Direction(style.Horizontal), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(46), style.Align(style.Center), style.Gap(12), style.Padding(8, 14), style.Cursor(style.CursorPointer)).Label(label)
			b.Style(style.Hover(style.Background(widgets.Hover)))
			b.Style(widgets.HoverColors)
			b.Children(func() {
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					ui.Text(label).Style(style.FontSize(13), style.TextColor(widgets.Ink))
					if sub := profileAuthSummary(v); sub != "" {
						ui.Text(sub).Style(style.FontSize(11), style.TextColor(widgets.Muted))
					}
				})
				if effective == v.ID {
					widgets.Icon("check", 16, widgets.Ink)
				}
			})
			b.OnClick(func() {
				defer app.Bump()
				if effective != v.ID {
					pick(v.ID)
				}
			})
		})
	}
	if !listed && effective != "" {
		label := app.profileDisplayName(effective)
		rows = append(rows, func() {
			ui.Row().Key("profile-missing:"+effective).Style(style.Width(style.Fill), style.MinHeight(44), style.Align(style.Center), style.Gap(12), style.Padding(8, 14)).Children(func() {
				ui.Text(label).Style(style.FontSize(13), style.TextColor(widgets.Danger), style.Grow(1))
				widgets.Icon("check", 16, widgets.Danger)
			})
		})
	}
	widgets.SettingsList(title, tr("Pins this bot to a specific profile so changing default profiles does not switch its account or provider."), rows...)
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
				widgets.ToolButton("chevron-left", tr("Bots")).Key("detail-back").OnClick(func() {
					defer app.Bump()
					b.Mode = ""
				})
				if b.Detail != nil {
					d := b.Detail
					if d.Bot.Paused {
						botTile(d.Bot.Agent, true, 38)
					} else {
						widgets.BotAvatarView(d.Bot, 38)
					}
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
							sub := model.AgentName(d.Bot.Agent)
							if d.Bot.ProfileID != "" && d.Bot.ProfileID != profile.LegacyID(d.Bot.Agent) {
								sub += " · " + app.profileDisplayName(d.Bot.ProfileID)
							}
							ui.Text(sub).Style(style.FontSize(12), style.TextColor(widgets.Muted), style.SingleLine(true))
						}
					})
					ui.PrimaryButton(tr("Open chat")).Key("open-chat").OnClick(func() {
						defer app.Bump()
						app.openBotChat(d.Bot.ID, false)
					})
				}
			})

			if b.Detail != nil {
				app.botToolbar(b.Detail)
			}
		})

		if b.Loading && b.Detail == nil {
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Spinner().Style(style.FontSize(12))
				ui.Text(tr("Loading…")).Style(style.TextColor(widgets.Muted))
			})
			return
		}
		if b.Detail == nil {
			if b.Err != "" {
				ui.Column().Style(style.Align(style.Center), style.Gap(10)).Children(func() {
					ui.Text(b.Err).Style(style.FontSize(12), style.TextColor(widgets.Danger))
					widgets.SmallButton(tr("Retry"), false).Key("bot-detail-retry").OnClick(func() {
						defer app.Bump()
						app.loadBotDetail(b.SelectedID)
					})
				})
			}
			return
		}
		d := b.Detail

		ui.Column().Key(fmt.Sprint("bot-pane:", d.Bot.ID, ":", b.Tab)).Style(style.Width(style.Fill), style.MaxWidth(680), style.MinWidth(0), style.Gap(22)).Style(widgets.CrossFade).Children(func() {
			if b.Err != "" {
				ui.Row().Key("bot-err").Style(style.Width(style.Fill), style.Padding(10, 14), style.Gap(8), style.Align(style.Center), style.Background(autoBadBg), style.Radius(10)).Style(widgets.Reveal).Children(func() {
					widgets.Icon("alert-circle", 15, widgets.Danger)
					ui.Text(b.Err).Style(style.FontSize(12), style.TextColor(widgets.Danger), style.Grow(1)).Selectable()
				})
			}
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
		for i, pane := range botPanes() {
			i, pane := i, pane
			chosen := app.Bots.Tab == i
			b := ui.ButtonBase().Key("tab:"+pane.icon).Style(style.Direction(style.Vertical), style.Align(style.Center), style.Justify(style.Center), style.Gap(3), style.MinWidth(84), style.Height(54), style.Padding(0, 12, 0, 12), style.Radius(8), style.Cursor(style.CursorPointer)).Label(pane.title)
			color, weight := widgets.Muted, 400
			switch {
			case chosen:
				b.Style(style.Background(widgets.Chosen))
				color, weight = widgets.Ink, 500
			default:
				b.Style(style.Hover(style.Background(widgets.Hover), style.TextColor(widgets.Ink)))
			}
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

	if len(d.Bot.Members) > 0 {
		widgets.GroupMembers(app.C.BotViews(), d.Bot.Members, b.Saving, 13, func(next []string) {
			if len(next) == 0 {
				b.Err = tr("Keep at least one group member.")
				app.Bump()
				return
			}
			app.updateBotField(d.Bot.ID, d.Bot.Version, bot.UpdateInput{Members: &next}, tr("Saved"))
		})
	}
	// Attention banner when waiting items exist
	if len(d.Attention) > 0 {
		app.botAttentionGroup(d)
	}

	// Identity & state
	widgets.SettingsGroup(tr("Profile & runtime"), "",
		func() {
			widgets.SettingRow(tr("Name"), tr("Display name shown in the sidebar and conversations."), func() {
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
		func() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
				widgets.SettingLabel(tr("Avatar"), tr("Pick a built-in shape and color for this bot."))
				widgets.BotAvatarPicker(d.Bot.Avatar, d.Bot.Name, d.Bot.Name, len(d.Bot.Members) > 0, d.Bot.Builtin, b.Saving, false, func(av string) {
					if b.Saving || d.Bot.Avatar == av {
						return
					}
					val := av
					app.updateBotField(d.Bot.ID, d.Bot.Version, bot.UpdateInput{Avatar: &val}, tr("Saved"))
				})
			})
		},
	)

	// Default agent picker
	app.botAgentList(tr("Default agent"), d.Bot.Agent, func(id string) {
		if b.Saving {
			return
		}
		b.EditAgent = id
		defPID := app.defaultProfileForAgent(id)
		app.updateBotField(d.Bot.ID, d.Bot.Version, bot.UpdateInput{Agent: &id, ProfileID: &defPID}, tr("Saved"))
	})
	app.botProfileList(tr("Profile"), d.Bot.Agent, d.Bot.ProfileID, func(pid string) {
		if b.Saving {
			return
		}
		app.updateBotField(d.Bot.ID, d.Bot.Version, bot.UpdateInput{ProfileID: &pid}, tr("Saved"))
	})
	app.botModelGroup(d)

	// Permission mode — reuses Miya's native Settings permissionList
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
									defer app.Bump()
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
			if soulDirty {
				ui.PrimaryButton(tr("Save")).Key("save-soul").Disabled(b.Saving).OnClick(func() {
					defer app.Bump()
					app.saveBotMarkdown(d.Bot.ID, &b.SoulText, nil)
				})
			} else {
				widgets.SmallButton(tr("Save"), b.Saving).Key("save-soul").OnClick(func() {
					defer app.Bump()
					app.saveBotMarkdown(d.Bot.ID, &b.SoulText, nil)
				})
			}
		},
		func() {
			ui.TextArea(widgets.ValueSignal(&b.SoulText)).Lines(8, 18).Key("soul-editor").Style(style.Width(style.Fill), style.Font(widgets.MonoFont), style.FontSize(12)).Label("SOUL.md")
		},
	)

	// Standing rules (RULES.md)
	ruleRows := make([]func(), 0, len(d.Rules)+1)
	for i, r := range d.Rules {
		i, r := i, r
		ruleRows = append(ruleRows, func() {
			ui.Row().Key(fmt.Sprintf("rule:%d:%s", i, r)).Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(10)).Children(func() {
				ui.Text(fmt.Sprintf("%d.", i+1)).Style(style.FontSize(12), style.TextColor(widgets.Faint), style.FontFeatures("tnum"), style.NoShrink(true))
				ui.Text(r).Style(style.FontSize(13), style.TextColor(widgets.Ink), style.Grow(1), style.MinWidth(0)).Selectable()
				widgets.ToolButton("x", tr("Remove")).Key(fmt.Sprintf("del-rule:%d", i)).Disabled(b.Saving).OnClick(func() {
					defer app.Bump()
					next := make([]string, 0, len(d.Rules)-1)
					next = append(next, d.Rules[:i]...)
					next = append(next, d.Rules[i+1:]...)
					app.saveBotRules(d.Bot.ID, next)
				})
			})
		})
	}
	ruleRows = append(ruleRows, func() {
		draft := ui.NewSignal(b.NewRuleText)
		add := func() {
			text := strings.TrimSpace(draft.Peek())
			if text == "" || b.Saving {
				return
			}
			b.NewRuleText = ""
			next := append(slices.Clone(d.Rules), text)
			app.saveBotRules(d.Bot.ID, next)
		}
		ui.Row().Key("add-rule-row").Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
			in := ui.TextInput(draft).Placeholder(tr("Add a standing preference (e.g. Always lead with conclusions)…"))
			in.OnChange(func() { b.NewRuleText = draft.Peek() })
			in.OnSubmit(add)
			in.Key("new-rule-input").Label(tr("Standing rules")).Style(style.Grow(1), style.MinWidth(0))
			widgets.SmallButton(tr("Add"), func() bool {
				app.revSignal().Get()
				return b.Saving || strings.TrimSpace(draft.Get()) == ""
			}).Key("add-rule-btn").OnClick(add)
		})
	})
	widgets.SettingsGroup(tr("Standing rules"), tr("Ongoing preferences saved in RULES.md. The bot can also add or remove rules during chat."), ruleRows...)

	// MEMORY.md
	memDirty := b.MemoryText != d.Memory
	memRows := []func(){
		func() {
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
						defer app.Bump()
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
							defer app.Bump()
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
			defer app.Bump()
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

func (app *App) saveBotRules(id string, rules []string) {
	b := &app.Bots
	b.Saving = true
	b.Err = ""
	b.StatusNote = ""
	copyRules := slices.Clone(rules)
	in := bot.FilesUpdate{ID: id, Rules: &copyRules}
	go func() {
		next, err := app.C.SaveBotFiles(in)
		app.C.Dispatch(func() {
			defer app.Bump()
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

func (app *App) botModelGroup(d *bot.Detail) {
	b := &app.Bots
	models, efforts := app.C.BotModelChoices(d.Bot.Agent, d.Bot.ProfileID)
	var cleanModels []string
	for _, m := range models {
		if strings.TrimSpace(m) != "" {
			cleanModels = append(cleanModels, m)
		}
	}
	var cleanEfforts []string
	for _, e := range efforts {
		if strings.TrimSpace(e) != "" {
			cleanEfforts = append(cleanEfforts, e)
		}
	}
	if len(cleanModels) == 0 && len(cleanEfforts) == 0 && d.Bot.Model == "" && d.Bot.Effort == "" {
		return
	}
	var rows []func()
	if len(cleanModels) > 0 || d.Bot.Model != "" {
		rows = append(rows, func() {
			widgets.SettingRow(tr("Model"), tr("Optional model override for this bot (for example, a faster model for routing and chat)."), func() {
				open := app.boundBool(func() bool { return b.ModelMenuOpen }, func(v bool) { b.ModelMenuOpen = v })
				curLabel := tr("Default")
				if d.Bot.Model != "" {
					curLabel = d.Bot.Model
				}
				trigger := widgets.Quiet().Key("bot-model-trigger").Label(curLabel).Disabled(b.Saving).Style(
					style.Height(28),
					style.Padding(0, 10, 0, 10),
					style.Gap(6),
					style.Radius(7),
					style.BorderWidth(1),
					style.BorderColor(widgets.Border),
					style.Background(widgets.Panel),
					widgets.HoverColors,
				)
				trigger.Children(func() {
					ui.Text(curLabel).Style(style.FontSize(12), style.TextColor(widgets.Ink), style.MaxWidth(200), style.SingleLine(true), style.Ellipsis("…"))
					widgets.Icon("chevron-down", 13, widgets.Muted)
				}).OnClick(func() {
					defer app.Bump()
					open.Set(!open.Peek())
				})
				ui.PopoverBase(trigger, open, func(panel ui.Element) {
					panel.Style(style.Width(240), style.Padding(6), style.Gap(2), style.Background(widgets.Canvas), style.BorderWidth(1), style.BorderColor(widgets.Border), style.Radius(12), style.Shadow(style.BoxShadow{Y: 10, Blur: 28, Color: widgets.Shadow}), widgets.PopoverMotion)
					ui.ScrollView().Key("bot-model-list").Style(style.Width(style.Fill), style.MaxHeight(240)).Children(func() {
						ui.Column().Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
							choices := append([]string{""}, cleanModels...)
							if d.Bot.Model != "" && !slices.Contains(choices, d.Bot.Model) {
								choices = append(choices, d.Bot.Model)
							}
							for _, id := range choices {
								id := id
								label := tr("Default")
								if id != "" {
									label = id
								}
								selected := d.Bot.Model == id
								item := widgets.Quiet().Key("bmod:"+id).Label(label).Style(style.Width(style.Fill), style.Height(32), style.PaddingX(8), style.Gap(8), widgets.HoverColors)
								if selected {
									item.Style(style.Background(widgets.SelectedBg))
								}
								item.Children(func() {
									ui.Text(label).Style(style.FontSize(12), style.TextColor(widgets.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
									if selected {
										widgets.Icon("check", 14, widgets.Accent)
									}
								}).OnClick(func() {
									defer app.Bump()
									open.Set(false)
									if d.Bot.Model != id {
										val := id
										app.updateBotField(d.Bot.ID, d.Bot.Version, bot.UpdateInput{Model: &val}, tr("Saved"))
									}
								})
							}
						})
					})
				}, ui.Placement{Side: ui.SideBottom, Offset: 6, Align: style.End})
			})
		})
	}
	if len(cleanEfforts) > 0 || d.Bot.Effort != "" {
		rows = append(rows, func() {
			widgets.SettingRow(tr("Thinking"), tr("Controls reasoning depth for this bot's own chat turns."), func() {
				opts := []widgets.Option[string]{{Value: "", Label: tr("Default")}}
				for _, e := range cleanEfforts {
					opts = append(opts, widgets.Option[string]{Value: e, Label: tr(e)})
				}
				if d.Bot.Effort != "" && !slices.Contains(cleanEfforts, d.Bot.Effort) {
					opts = append(opts, widgets.Option[string]{Value: d.Bot.Effort, Label: d.Bot.Effort})
				}
				widgets.SegmentedOption("bot-effort", d.Bot.Effort, opts, nil, func(next string) {
					if d.Bot.Effort != next && !b.Saving {
						val := next
						app.updateBotField(d.Bot.ID, d.Bot.Version, bot.UpdateInput{Effort: &val}, tr("Saved"))
					}
				})
			})
		})
	}
	widgets.SettingsGroup(tr("Model & thinking"), "", rows...)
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
			defer app.Bump()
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

func (app *App) botInbox() {
	b := &app.Bots
	ui.Column().Key("bot-inbox").Style(style.Width(style.Fill), style.MaxWidth(720), style.AlignSelf(style.Center), style.Gap(20)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(12)).Children(func() {
			ui.Row().Style(style.Basis(0), style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Justify(style.Start)).Children(func() {
				backLabel := tr("Back to chat")
				widgets.Quiet().Key("inbox-back").Label(backLabel).
					Style(style.Height(30), style.Padding(0, 10, 0, 6), style.Gap(4), style.Radius(8), widgets.HoverColors).
					Children(func() {
						widgets.Icon("chevron-left", 15, widgets.Muted)
						ui.Text(backLabel).Style(style.FontSize(12), style.TextColor(widgets.Muted), style.SingleLine(true))
					}).OnClick(func() {
					app.Section = ""
					app.Bump()
				})
			})
			ui.Row().Role(ui.RoleTabList).Style(
				style.Padding(3),
				style.Gap(2),
				style.Radius(10),
				style.Background(widgets.SegmentedTrack),
				style.BorderWidth(1),
				style.BorderColor(widgets.Line),
				style.Align(style.Center),
				style.NoShrink(true),
			).Children(func() {
				for _, tab := range []struct{ mode, label string }{{"messages", tr("Messages")}, {"items", tr("Work items")}} {
					active := b.Mode == tab.mode
					button := ui.ButtonBase().Key("tab-"+tab.mode).Role(ui.RoleTab).Checked(active).Label(tab.label).Style(
						style.Direction(style.Horizontal),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.MinWidth(104),
						style.Height(28),
						style.Padding(0, 14, 0, 14),
						style.Radius(7),
						style.Cursor(style.CursorPointer),
						widgets.HoverColors,
					)
					fg, weight := widgets.Muted, style.Weight(500)
					if active {
						fg, weight = widgets.Ink, 600
						button.Style(
							style.Background(widgets.SegmentedThumb),
							style.Shadow(style.BoxShadow{Y: 1, Blur: 3, Color: style.RGBA(0, 0, 0, 0.08)}),
						)
					} else {
						button.Style(
							style.Hover(style.Background(widgets.Hover)),
							style.Pressed(style.Background(widgets.Pressed)),
						)
					}
					button.Children(func() {
						ui.Text(tab.label).Style(style.FontSize(13), style.FontWeight(weight), style.TextColor(fg), style.SingleLine(true))
					}).OnClick(func() {
						if !active {
							b.Mode = tab.mode
							app.Bump()
						}
					})
				}
			})
			ui.Row().Style(style.Basis(0), style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Justify(style.End), style.Gap(6)).Children(func() {
				if b.Mode == "items" {
					widgets.ToolButton("refresh", tr("Refresh")).Key("refresh-work").Disabled(b.Feed.Loading()).OnClick(func() {
						b.Feed.Reload()
						app.Bump()
					})
				}
				newBot := widgets.Quiet().Key("inbox-new-bot").Label(tr("New bot")).Style(
					style.Height(28),
					style.Padding(0, 10, 0, 9),
					style.Gap(4),
					style.Radius(7),
					style.BorderWidth(1),
					style.BorderColor(widgets.Border),
					style.Background(widgets.Panel),
					style.Hover(style.Background(widgets.Hover)),
					widgets.HoverColors,
				)
				newBot.Children(func() {
					widgets.Icon("plus", 14, widgets.Muted)
					ui.Text(tr("New bot")).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(widgets.Ink), style.SingleLine(true))
				}).OnClick(func() {
					app.ShowNewBot()
					app.Bump()
				})
			})
		})
		st := app.C.State()
		pal := widgets.DesktopInboxPalette()
		waitingReason := func(t model.Thread) string {
			return app.C.WaitingThreads()[appmodel.DesktopUnreadKey(t)]
		}
		ui.Column().Key("pane:"+b.Mode).Style(style.Width(style.Fill), style.MinWidth(0), widgets.CrossFade).Children(func() {
			if b.Mode == "messages" {
				widgets.InboxView{
					Bots:          app.C.BotViews(),
					Threads:       app.botThreads,
					Source:        st.ReferenceSource,
					Collaboration: app.C.CollaborationCapabilities(),
					Waiting:       app.C.WaitingThreads().Has,
					WaitingReason: waitingReason,
					Unread:        app.C.DesktopThreadUnread,
					Open:          app.SelectThread,
					Start:         func(v bot.View) { app.openBotChat(v.ID, false); app.Bump() },
					Palette:       pal,
					Dark:          app.Dark,
					Font:          13.5,
				}.Messages()
				return
			}
			waiting := app.allWaitingThreads()
			b.Feed.Draw(widgets.WorkView{
				Source:             st.ReferenceSource,
				AutomationRevision: st.AutomationRevision,
				Capability:         app.C.CollaborationCapabilities(),
				Call:               app.CollaborationCall,
				Refresh:            app.Bump,
				OpenRef:            app.openCollaborationThread,
				OpenGit:            app.openWorkGit,
				OpenArtifact:       app.openWorkArtifact,
				Open:               app.SelectThread,
				Waiting:            waiting,
				WaitingReason:      waitingReason,
				Palette:            pal,
				Font:               13.5,
				OpenAutomation: func(id string) {
					app.ShowAutomations()
					app.Autos.Page, app.Autos.Detail, app.Autos.confirmDelete, app.Autos.err = "detail", id, "", ""
					app.Bump()
				},
			})
		})
	})
}

func (app *App) isAuthorizedProjectRoot(path string) bool {
	if path == "" {
		return false
	}
	clean := filepath.Clean(path)
	if !filepath.IsAbs(clean) || filepath.Dir(clean) == clean {
		return false
	}
	for _, b := range app.C.BotViews() {
		if b.HomePath != "" && filepath.Clean(b.HomePath) == clean {
			return false
		}
	}
	st := app.C.State()
	if st.Cwd != "" && filepath.Clean(st.Cwd) == clean {
		return true
	}
	if st.Projects != nil {
		for _, p := range st.Projects() {
			if p.Path != "" && filepath.Clean(p.Path) == clean {
				return true
			}
		}
	}
	return false
}

func (app *App) openWorkGit(project string) {
	if !app.isAuthorizedProjectRoot(project) {
		app.Notice = tr("Access denied")
		app.Bump()
		return
	}
	clean := filepath.Clean(project)
	if clean != filepath.Clean(app.C.State().Cwd) {
		if err := app.C.ChangeWorkspace(clean); err != nil {
			app.Notice = err.Error()
			app.Bump()
			return
		}
	}
	app.Section = ""
	app.openSurface(app.Panel(), surfaceDiff)
	app.Bump()
}

func (app *App) openWorkArtifact(art appmodel.WorkArtifact) error {
	if art.Status != "ready" {
		switch art.Status {
		case "missing":
			return errors.New(tr("File missing"))
		case "outside":
			return errors.New(tr("Outside workspace"))
		default:
			return errors.New(tr("Access denied"))
		}
	}
	if art.Project == "" || art.RelPath == "" || !app.isAuthorizedProjectRoot(art.Project) {
		return errors.New(tr("Access denied"))
	}
	rel := filepath.FromSlash(art.RelPath)
	if !filepath.IsLocal(rel) {
		return errors.New(tr("Outside workspace"))
	}
	clean := filepath.Clean(art.Project)
	if !app.C.RemoteHost() {
		if _, err := projectfiles.ProjectPath(clean, rel); err != nil {
			if os.IsNotExist(err) {
				return errors.New(tr("File missing"))
			}
			if os.IsPermission(err) {
				return errors.New(tr("Access denied"))
			}
			return errors.New(tr("Outside workspace"))
		}
		root, err := os.OpenRoot(clean)
		if err != nil {
			return errors.New(tr("Access denied"))
		}
		defer root.Close()
		info, err := root.Stat(rel)
		if err != nil {
			if os.IsNotExist(err) {
				return errors.New(tr("File missing"))
			}
			return errors.New(tr("Access denied"))
		}
		if !info.Mode().IsRegular() {
			return errors.New(tr("Access denied"))
		}
	}
	if clean != filepath.Clean(app.C.State().Cwd) {
		if err := app.C.ChangeWorkspace(clean); err != nil {
			return err
		}
	}
	app.Section = ""
	p := app.Panel()
	app.openSurface(p, SurfaceFiles)
	app.openFile(p.Project, filepath.ToSlash(rel))
	app.Bump()
	return nil
}
