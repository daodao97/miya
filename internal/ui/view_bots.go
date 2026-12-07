package desktopui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	agentpolicy "miya/internal/agent/policy"
	"miya/internal/bot"
	"miya/internal/chat/model"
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
	ChannelEditing bool
	ChanID         string
	ChanKind       string
	ChanLabel      string
	ChanEnabled    bool
	ChanUsers      string
	ChanAccess     string
	ChanBotToken   string
	ChanAppToken   string
}

func (app *App) ShowNewBot() {
	b := &app.Bots
	b.Mode = "create"
	b.Err = ""
	b.StatusNote = ""
	b.NewName = ""
	b.NewPurpose = ""
	if b.NewAgent == "" {
		b.NewAgent = app.C.CurrentAgent()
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

func botTile(c *ui.Context, agent string, paused bool, size float32) {
	bg := agentTint(agent)
	icon := "user-circle"
	if paused {
		bg = widgets.Muted
		icon = "player-pause"
	}
	ui.Box(c).Size(size, size).Shrink(0).Radius(size * 0.28).Background(bg).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
		widgets.Icon(c, icon, size*0.48, ui.Hex("#ffffff"))
	})
}

func botStatusPill(c *ui.Context, label string, fg, bg ui.Color) {
	ui.Row(c).Height(22).PaddingX(9).Radius(11).AlignItems(ui.Center).Shrink(0).Background(bg).Children(func() {
		ui.Text(c, label).FontSize(11).FontWeight(500).TextColor(fg).SingleLine()
	})
}

// sidebarBots renders the Bots section in the left sidebar. The trailing
// settings button sits flush at Right(0) inside the 12px-padded list so its
// center aligns pixel-for-pixel with the "+" button above and "folder-plus"
// button in Projects below.
func (app *App) sidebarBots(c *ui.Context) {
	bots := app.C.BotViews()
	ui.Row(c.Key("bots-heading")).AlignItems(ui.Center).Margin(20, 0, 4, 0).Padding(0, 12, 0, 20).Transition(widgets.Follow).Children(func() {
		ui.Text(c, tr("Bots")).FontSize(11).TextColor(widgets.Faint).Grow(1)
		if widgets.ToolButton(c.Key("add-bot"), "plus", tr("New bot")).Clicked() {
			app.ShowNewBot()
		}
	})
	if len(bots) == 0 {
		return
	}
	ui.Column(c.Key("bots-list")).PaddingX(12).Gap(3).Transition(widgets.Follow).Children(func() {
		cwd := app.C.State().Cwd
		for _, v := range bots {
			v := v
			active := app.Section == "" && cwd == v.HomePath || (app.Section == "Bots" && app.Bots.Mode == "detail" && app.Bots.SelectedID == v.ID)
			busy := app.C.ProjectBusy(v.HomePath)
			waiting, unread := app.projectAttention(v.HomePath)
			hasStatus := waiting || busy || unread

			wrap := ui.Box(c.Key("bot:" + v.ID)).FillWidth().Transition(widgets.RowMotion)
			wrap.ContextMenu(func(m *ui.Menu) { app.botMenu(m, v) })
			wrap.Children(func() {
				row := widgets.Quiet(c.Key("open")).FillWidth().Height(34).Gap(8).FontSize(13).Clip().Transition(widgets.HoverColors)
				if active {
					row.Background(widgets.Chosen)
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
					widgets.Icon(c, iconName, 16, iconColor)
					ui.Box(c).Grow(1).MinWidth(0).Clip().Margin(0, rightClearance, 0, 0).Children(func() {
						nameEl := ui.Text(c, v.Name).SingleLine().Ellipsis("…")
						if v.Paused {
							nameEl.TextColor(widgets.Muted)
						} else if active {
							nameEl.TextColor(widgets.Ink).FontWeight(500)
						} else {
							nameEl.TextColor(widgets.Ink)
						}
					})
				})
				if row.Clicked() {
					app.openBotChat(v.ID, false)
				}
				if hasStatus {
					ui.Row(c.Key("status")).Absolute().Right(34).Top(1).Size(16, 32).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
						switch {
						case waiting:
							widgets.SidebarWaitingDot(c.Key("waiting"), app.Dark, v.Name)
						case busy:
							ui.Spinner(c.Key("busy")).Size(14, 14).FontSize(12).Label(tr("Working…"))
						case unread:
							widgets.SidebarUnreadDot(c.Key("unread"), app.Dark, v.Name)
						}
					})
				}
				cfg := widgets.ToolButton(c.Key("cfg"), "settings", tr("Bot settings")).Absolute().Right(0).Top(1)
				if cfg.Clicked() {
					app.ShowBotDetail(v.ID)
				}
			})
		}
	})
}

func (app *App) botMenu(m *ui.Menu, v bot.View) {
	if m.Item(tr("Open chat")).Chosen() {
		app.openBotChat(v.ID, false)
	}
	if m.Item(tr("New chat")).Chosen() {
		app.openBotChat(v.ID, true)
	}
	m.Separator()
	if m.Item(tr("Bot settings")).Chosen() {
		app.ShowBotDetail(v.ID)
	}
	pauseLabel := tr("Pause")
	if v.Paused {
		pauseLabel = tr("Resume")
	}
	if m.Item(pauseLabel).Chosen() {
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
	}
}

func (app *App) botsView(c *ui.Context) {
	b := &app.Bots
	if b.Mode == "detail" && b.SelectedID != "" && !b.Loading && (b.Detail == nil || b.Detail.Bot.ID != b.SelectedID) {
		app.loadBotDetail(b.SelectedID)
	}
	switch b.Mode {
	case "create":
		app.botCreateView(c)
	case "detail":
		app.botDetailView(c)
	default:
		app.botsListView(c)
	}
}

func (app *App) botsListView(c *ui.Context) {
	bots := app.C.BotViews()
	ui.Column(c).FillWidth().MaxWidth(760).AlignSelf(ui.Center).Gap(20).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.End).Gap(16).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(6).Children(func() {
				ui.Text(c, tr("Bots")).FontSize(28).FontWeight(600)
				ui.Text(c, tr("Personal agents with Markdown SOUL.md and MEMORY.md that coordinate work across your registered projects.")).TextColor(widgets.Muted).LineHeight(1.5)
			})
			if ui.PrimaryButton(c.Key("new-bot-btn"), tr("New bot")).Clicked() {
				app.ShowNewBot()
			}
		})
		if len(bots) == 0 {
			ui.Column(c).FillWidth().Padding(48, 28).Gap(10).AlignItems(ui.Center).Background(widgets.Side).Border(1, widgets.Line).Radius(16).Children(func() {
				ui.Box(c).Size(48, 48).Radius(14).Background(widgets.Panel).Border(1, widgets.Line).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					widgets.Icon(c, "user-circle", 22, widgets.Muted)
				})
				ui.Text(c, tr("No bots yet")).FontSize(15).FontWeight(600).Margin(4, 0, 0, 0)
				ui.Text(c, tr("Create a bot to keep persistent instructions and memory in Markdown and delegate tasks across all registered projects.")).FontSize(12).TextColor(widgets.Muted).TextAlign(ui.Center)
			})
			return
		}
		ui.Column(c).FillWidth().Background(widgets.Panel).Border(1, widgets.Line).Radius(14).Clip().Children(func() {
			for i, v := range bots {
				v := v
				if i > 0 {
					ui.Box(c.Key("sep:" + v.ID)).FillWidth().Padding(0, 0, 0, 64).Children(func() {
						ui.Box(c).FillWidth().Height(1).Background(widgets.Line)
					})
				}
				ui.Row(c.Key("card:"+v.ID)).FillWidth().Padding(14, 16).Gap(12).AlignItems(ui.Center).Children(func() {
					botTile(c.Key("tile"), v.Agent, v.Paused, 36)
					ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
						ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
							ui.Text(c, v.Name).FontSize(14).FontWeight(600).SingleLine().Ellipsis("…")
							if v.Agent != "" {
								badge(c, model.AgentName(v.Agent))
							}
							if v.Paused {
								botStatusPill(c, tr("Paused"), autoWarn, autoWarnBg)
							}
						})
						if v.Purpose != "" {
							ui.Text(c, v.Purpose).FontSize(12).TextColor(widgets.Muted).SingleLine().Ellipsis("…")
						}
					})
					if widgets.SmallButton(c.Key("chat:"+v.ID), tr("Open chat"), false).Clicked() {
						app.openBotChat(v.ID, false)
					}
					if widgets.SmallButton(c.Key("edit:"+v.ID), tr("Manage"), false).Clicked() {
						app.ShowBotDetail(v.ID)
					}
				})
			}
		})
	})
}

func (app *App) botCreateView(c *ui.Context) {
	b := &app.Bots
	ui.Column(c).FillWidth().MaxWidth(680).AlignSelf(ui.Center).Gap(22).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			if widgets.Quiet(c.Key("back-bots")).Height(30).PaddingX(8).Gap(4).Children(func() {
				widgets.Icon(c, "chevron-left", 14, widgets.Muted)
				ui.Text(c, tr("Bots")).FontSize(12).TextColor(widgets.Muted)
			}).Clicked() {
				b.Mode = ""
			}
		})
		widgets.SettingsHeader(c, tr("New bot"), tr("Personal agents with Markdown SOUL.md and MEMORY.md that coordinate work across your registered projects."), nil)
		if b.Err != "" {
			ui.Text(c, b.Err).FontSize(12).TextColor(widgets.Danger).PaddingX(2)
		}
		widgets.SettingsGroup(c, tr("Identity"), "",
			func() {
				widgets.SettingRow(c, tr("Name"), tr("Shown in the sidebar and used for its Markdown home folder."), func() {
					ui.TextInput(c.Key("bot-name"), &b.NewName).Placeholder(tr("For example, Scout")).Label(tr("Name")).Width(240).AutoFocus()
				})
			},
			func() {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					widgets.SettingLabel(c, tr("Purpose"), tr("Written to SOUL.md as the bot's starting mission."))
					ui.TextArea(c.Key("bot-purpose"), &b.NewPurpose).Lines(3, 6).Placeholder(tr("Optional: what this bot is for and how it should work")).Label(tr("Purpose")).FillWidth()
				})
			},
		)
		app.botAgentList(c.Key("create-agents"), tr("Default agent"), b.NewAgent, func(id string) {
			b.NewAgent = id
		})
		permissionList(c.Key("create-permissions"), tr("Permission mode"),
			tr("Controls whether this bot asks for approval before running commands or editing files."),
			agentpolicy.Normalize(b.NewPolicy), func(v string) {
				b.NewPolicy = v
			})
		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).AlignItems(ui.Center).Children(func() {
			if widgets.SmallButton(c.Key("cancel-create"), tr("Cancel"), b.Saving).Clicked() {
				b.Mode = ""
			}
			create := ui.PrimaryButton(c.Key("create-bot-submit"), tr("Create bot")).Disabled(b.Saving || strings.TrimSpace(b.NewName) == "")
			if create.Clicked() {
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
			}
		})
	})
}

func (app *App) botAgentList(c *ui.Context, title, selected string, pick func(string)) {
	agents := app.C.EnabledAgents()
	rows := make([]func(), 0, len(agents))
	for _, id := range agents {
		id := id
		rows = append(rows, func() {
			b := ui.ButtonBase(c.Key("agent:" + id)).Row().FillWidth().MinWidth(0).MinHeight(46).AlignItems(ui.Center).
				Gap(12).Padding(8, 14).Cursor(ui.CursorPointer).Label(model.AgentName(id))
			if b.Hovered() {
				b.Background(widgets.Hover)
			}
			b.Transition(widgets.HoverColors)
			b.Children(func() {
				widgets.AgentIcon(c, id, 18)
				ui.Text(c, model.AgentName(id)).FontSize(13).TextColor(widgets.Ink).Grow(1)
				if selected == id {
					widgets.Icon(c, "check", 16, widgets.Ink)
				}
			})
			if b.Clicked() && selected != id {
				pick(id)
			}
		})
	}
	widgets.SettingsList(c, title, "", rows...)
}

// botDetailView follows Miya's macOS System Settings visual language: an
// identity header and centered icon-over-label toolbar over one 680px column
// of grouped SettingsGroup panes.
func (app *App) botDetailView(c *ui.Context) {
	b := &app.Bots
	ui.Column(c).FillWidth().AlignItems(ui.Center).Gap(22).Children(func() {
		ui.Column(c).FillWidth().MaxWidth(680).MinWidth(0).Gap(16).Children(func() {
			// Top identity bar
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
				if widgets.ToolButton(c.Key("detail-back"), "chevron-left", tr("Bots")).Clicked() {
					b.Mode = ""
				}
				if b.Detail != nil {
					d := b.Detail
					botTile(c.Key("detail-tile"), d.Bot.Agent, d.Bot.Paused, 38)
					ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
						ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
							ui.Text(c, d.Bot.Name).FontSize(18).FontWeight(600).SingleLine().Ellipsis("…")
							if d.Bot.Paused {
								botStatusPill(c, tr("Paused"), autoWarn, autoWarnBg)
							} else {
								botStatusPill(c, tr("Active"), autoOK, autoOKBg)
							}
						})
						if d.Bot.Agent != "" {
							ui.Text(c, model.AgentName(d.Bot.Agent)).FontSize(12).TextColor(widgets.Muted).SingleLine()
						}
					})
					newChatBtn := widgets.Quiet(c.Key("new-chat")).Height(32).PaddingX(12).Radius(7).Border(1, widgets.Border).Background(widgets.Panel).Transition(widgets.HoverColors)
					newChatBtn.Children(func() { ui.Text(c, tr("New chat")).FontSize(12).FontWeight(500) })
					if newChatBtn.Clicked() {
						app.openBotChat(d.Bot.ID, true)
					}
					if ui.PrimaryButton(c.Key("open-chat"), tr("Open chat")).Clicked() {
						app.openBotChat(d.Bot.ID, false)
					}
				}
			})

			if b.Detail != nil {
				app.botToolbar(c.Key("bot-tabs"), b.Detail)
			}
		})

		if b.Loading && b.Detail == nil {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spinner(c).FontSize(12)
				ui.Text(c, tr("Loading…")).TextColor(widgets.Muted)
			})
			return
		}
		if b.Detail == nil {
			if b.Err != "" {
				ui.Text(c, b.Err).FontSize(12).TextColor(widgets.Danger)
			}
			return
		}
		d := b.Detail

		ui.Column(c.Key(fmt.Sprint("bot-pane:", d.Bot.ID, ":", b.Tab))).FillWidth().MaxWidth(680).MinWidth(0).Gap(22).Transition(widgets.CrossFade).Children(func() {
			if b.Err != "" {
				ui.Row(c.Key("bot-err")).FillWidth().Padding(10, 14).Gap(8).AlignItems(ui.Center).Background(autoBadBg).Radius(10).Transition(widgets.Reveal).Children(func() {
					widgets.Icon(c, "alert-circle", 15, widgets.Danger)
					ui.Text(c, b.Err).FontSize(12).TextColor(widgets.Danger).Grow(1).Selectable()
				})
			}
			if b.StatusNote != "" {
				ui.Row(c.Key("bot-note")).FillWidth().Padding(10, 14).Gap(8).AlignItems(ui.Center).Background(autoOKBg).Radius(10).Transition(widgets.Reveal).Children(func() {
					widgets.Icon(c, "check", 15, autoOK)
					ui.Text(c, b.StatusNote).FontSize(12).TextColor(autoOK).Grow(1)
				})
			}

			switch b.Tab {
			case BotTabMemory:
				app.botMemoryPane(c, d)
			case BotTabRoutines:
				app.botRoutinesPane(c, d)
			case BotTabChannels:
				app.botChannelsPane(c, d)
			default:
				app.botGeneralPane(c, d)
			}
		})
	})
}

func (app *App) botToolbar(c *ui.Context, d *bot.Detail) {
	ui.Row(c).FillWidth().Wrap().Justify(ui.Center).Gap(4).Padding(3).Role(ui.RoleTabList).Children(func() {
		for i, pane := range botPanes() {
			i, pane := i, pane
			chosen := app.Bots.Tab == i
			b := ui.ButtonBase(c.Key("tab:" + pane.icon)).Column().AlignItems(ui.Center).Justify(ui.Center).Gap(3).
				MinWidth(84).Height(54).PaddingX(12).Radius(8).Cursor(ui.CursorPointer).Label(pane.title)
			color, weight := widgets.Muted, 400
			switch {
			case chosen:
				b.Background(widgets.Chosen)
				color, weight = widgets.Ink, 500
			case b.Hovered():
				b.Background(widgets.Hover)
				color = widgets.Ink
			}
			b.Transition(widgets.HoverColors)
			b.Children(func() {
				widgets.Icon(c, pane.icon, 21, color)
				ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
					ui.Text(c, pane.title).FontSize(11).FontWeight(weight).TextColor(color).SingleLine()
					if i == BotTabRoutines && len(d.Attention) > 0 {
						ui.Box(c).Size(6, 6).Radius(3).Background(autoWarn).Shrink(0)
					} else if i == BotTabChannels && d.Bot.EnabledChannels > 0 {
						ui.Box(c).Size(6, 6).Radius(3).Background(autoOK).Shrink(0)
					}
				})
			})
			if b.Clicked() && !chosen {
				app.Bots.Tab = i
				app.Bots.StatusNote = ""
				app.Bots.Err = ""
			}
		}
	})
}

func (app *App) botGeneralPane(c *ui.Context, d *bot.Detail) {
	b := &app.Bots

	// Attention banner when waiting items exist
	if len(d.Attention) > 0 {
		app.botAttentionGroup(c, d)
	}

	// Identity & state
	nameDirty := strings.TrimSpace(b.EditName) != "" && strings.TrimSpace(b.EditName) != d.Bot.Name
	widgets.SettingsGroup(c, tr("Profile & runtime"), "",
		func() {
			widgets.SettingRow(c, tr("Name"), tr("Display name shown in the sidebar and conversations."), func() {
				in := ui.TextInput(c.Key("edit-name"), &b.EditName).Label(tr("Name")).Width(220)
				saveClicked := widgets.SmallButton(c.Key("save-name"), tr("Save"), b.Saving || !nameDirty).Clicked()
				if (saveClicked || (in.Submitted() && nameDirty)) && !b.Saving {
					name := strings.TrimSpace(b.EditName)
					app.updateBotField(d.Bot.ID, d.Bot.Version, bot.UpdateInput{Name: &name}, tr("Saved"))
				}
			})
		},
		func() {
			widgets.SettingRow(c, tr("Home folder"), tr("Stores SOUL.md, MEMORY.md, topic notes, and bot skills."), func() {
				ui.Text(c, d.Bot.HomePath).Font(widgets.MonoFont).FontSize(11).TextColor(widgets.Muted).MaxWidth(320).SingleLine().Ellipsis("…").Selectable()
			})
		},
		func() {
			if next, changed := widgets.SettingSwitch(c, "pause-bot", tr("Pause bot"),
				tr("Temporarily stops new turns, Look around checks, and external channels for this bot."),
				d.Bot.Paused, b.Saving); changed {
				app.updateBotField(d.Bot.ID, d.Bot.Version, bot.UpdateInput{Paused: &next}, "")
			}
		},
	)

	// Default agent picker
	app.botAgentList(c.Key("detail-agents"), tr("Default agent"), d.Bot.Agent, func(id string) {
		if b.Saving {
			return
		}
		b.EditAgent = id
		app.updateBotField(d.Bot.ID, d.Bot.Version, bot.UpdateInput{Agent: &id}, tr("Saved"))
	})

	// Permission mode — reuses Miya's native Settings permissionList
	permissionList(c.Key("detail-permissions"), tr("Permission mode"),
		tr("Controls whether this bot asks for approval before running commands or editing files."),
		agentpolicy.Normalize(d.Bot.Policy), func(pol string) {
			if b.Saving {
				return
			}
			b.EditPolicy = pol
			app.updateBotField(d.Bot.ID, d.Bot.Version, bot.UpdateInput{Policy: &pol}, tr("Saved"))
		})

	// Danger zone
	widgets.SettingsGroup(c, tr("Danger zone"), "",
		func() {
			if b.ConfirmDelete == d.Bot.ID {
				widgets.SettingRow(c, tr("Delete this bot and its home folder?"),
					tr("Removes SOUL.md, MEMORY.md, channel secrets, and linked Look around automation."), func() {
						if widgets.SmallButton(c.Key("cancel-delete-bot"), tr("Cancel"), b.Saving).Clicked() {
							b.ConfirmDelete = ""
						}
						del := widgets.Quiet(c.Key("confirm-delete-bot")).Height(26).PaddingX(10).Radius(6).Border(1, widgets.Danger).Background(autoBadBg).Disabled(b.Saving)
						del.Children(func() { ui.Text(c, tr("Confirm delete")).FontSize(12).FontWeight(500).TextColor(widgets.Danger) })
						if del.Clicked() {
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
						}
					})
			} else {
				widgets.SettingRow(c, tr("Delete bot"),
					tr("Permanently remove this bot and its Markdown files."), func() {
						btn := widgets.Quiet(c.Key("delete-bot")).Height(26).PaddingX(10).Radius(6).Border(1, widgets.Border).Background(widgets.Panel).Disabled(b.Saving)
						btn.Children(func() { ui.Text(c, tr("Delete bot")).FontSize(12).TextColor(widgets.Danger) })
						if btn.Clicked() {
							b.ConfirmDelete = d.Bot.ID
						}
					})
			}
		},
	)
}

func (app *App) botMemoryPane(c *ui.Context, d *bot.Detail) {
	b := &app.Bots

	// SOUL.md
	soulDirty := b.SoulText != d.Soul
	widgets.SettingsGroupActions(c, "SOUL.md",
		tr("Loaded at the start of every chat and whenever it changes on disk."),
		func() {
			if soulDirty {
				if ui.PrimaryButton(c.Key("save-soul"), tr("Save")).Disabled(b.Saving).Clicked() {
					app.saveBotMarkdown(d.Bot.ID, &b.SoulText, nil)
				}
			} else {
				if widgets.SmallButton(c.Key("save-soul"), tr("Save"), b.Saving).Clicked() {
					app.saveBotMarkdown(d.Bot.ID, &b.SoulText, nil)
				}
			}
		},
		func() {
			ui.TextArea(c.Key("soul-editor"), &b.SoulText).Lines(8, 18).FillWidth().Font(widgets.MonoFont).FontSize(12).Label("SOUL.md")
		},
	)

	// MEMORY.md
	memDirty := b.MemoryText != d.Memory
	memRows := []func(){
		func() {
			ui.TextArea(c.Key("memory-editor"), &b.MemoryText).Lines(8, 18).FillWidth().Font(widgets.MonoFont).FontSize(12).Label("MEMORY.md")
		},
		func() {
			help := tr("Deduplicate repeated facts and redact secret-like lines overnight when idle.")
			if d.MemoryTidy.LastSummary != "" {
				help = d.MemoryTidy.LastSummary
			}
			if next, changed := widgets.SettingSwitch(c, "toggle-auto-tidy", tr("Nightly auto-tidy"), help, d.MemoryTidy.Enabled, b.Saving); changed {
				app.updateBotField(d.Bot.ID, d.Bot.Version, bot.UpdateInput{MemoryTidy: &next}, "")
			}
		},
	}
	if len(d.MemoryTopics) > 0 {
		memRows = append(memRows, func() {
			widgets.SettingRow(c, tr("Topic files"), tr("Additional notes stored in memory/."), func() {
				ui.Row(c).Wrap().Gap(6).Justify(ui.End).MaxWidth(340).Children(func() {
					for _, topic := range d.MemoryTopics {
						badge(c, topic)
					}
				})
			})
		})
	}
	if len(d.Skills) > 0 {
		memRows = append(memRows, func() {
			widgets.SettingRow(c, tr("Bot skills"), tr("Reusable instructions stored in skills/."), func() {
				ui.Row(c).Wrap().Gap(6).Justify(ui.End).MaxWidth(340).Children(func() {
					for _, sk := range d.Skills {
						badge(c, sk)
					}
				})
			})
		})
	}

	widgets.SettingsGroupActions(c, "MEMORY.md",
		tr("Durable dated facts maintained across chats. Never store API keys or passwords here."),
		func() {
			if widgets.SmallButton(c.Key("tidy-memory"), tr("Tidy now"), b.Saving).Clicked() {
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
			}
			if d.Bot.CanUndoMem {
				if widgets.SmallButton(c.Key("undo-memory"), tr("Undo"), b.Saving).Clicked() {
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
				}
			}
			if memDirty {
				if ui.PrimaryButton(c.Key("save-memory"), tr("Save")).Disabled(b.Saving).Clicked() {
					app.saveBotMarkdown(d.Bot.ID, nil, &b.MemoryText)
				}
			} else {
				if widgets.SmallButton(c.Key("save-memory"), tr("Save"), b.Saving).Clicked() {
					app.saveBotMarkdown(d.Bot.ID, nil, &b.MemoryText)
				}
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
