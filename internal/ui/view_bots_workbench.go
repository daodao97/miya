package desktopui

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"miya/internal/bot"
	"miya/internal/widgets"
)

func (app *App) botAttentionGroup(c *ui.Context, d *bot.Detail) {
	rows := make([]func(), 0, len(d.Attention))
	for i, att := range d.Attention {
		i, att := i, att
		rows = append(rows, func() {
			ui.Row(c.Key(i)).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
				widgets.Icon(c, "alert-circle", 16, autoWarn)
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, att.Title).FontSize(13).FontWeight(500).SingleLine().Ellipsis("…")
					if att.Detail != "" {
						ui.Text(c, att.Detail).FontSize(11).TextColor(widgets.Muted).MaxLines(2)
					}
				})
				if att.ThreadID != 0 {
					if widgets.SmallButton(c.Key("open-att-thread"), tr("Open chat"), false).Clicked() {
						if err := app.C.ChangeWorkspace(d.Bot.HomePath); err == nil {
							app.Workspace = app.C.State().Cwd
							app.ExpandedProject = ""
							app.C.SelectThread(app.C.ThreadWithID(att.ThreadID))
							app.Section = ""
						}
					}
				} else if att.Automation != "" {
					if widgets.SmallButton(c.Key("open-att-auto"), tr("Automations"), false).Clicked() {
						app.ShowAutomations()
					}
				}
			})
		})
	}
	widgets.SettingsGroup(c, tr("Needs you"), "", rows...)
}

func (app *App) botRoutinesPane(c *ui.Context, d *bot.Detail) {
	b := &app.Bots

	if len(d.Attention) > 0 {
		app.botAttentionGroup(c, d)
	}

	// Look around schedule & focus
	lookDirty := b.EditLookOn != d.LookAround.Enabled ||
		strings.TrimSpace(b.EditLookSchedule) != strings.TrimSpace(d.LookAround.Schedule) ||
		strings.TrimSpace(b.EditLookFocus) != strings.TrimSpace(d.LookAround.Focus)
	widgets.SettingsGroupActions(c, tr("Look around & automations"),
		tr("Scheduled read-only scan across registered projects; never edits files or sends external messages."),
		func() {
			if widgets.SmallButton(c.Key("look-now"), tr("Look now"), b.Saving || d.Bot.Paused).Clicked() {
				b.Saving = true
				b.Err = ""
				id := d.Bot.ID
				go func() {
					err := app.C.RunBotLookAroundNow(id)
					app.C.Dispatch(func() {
						app.Bots.Saving = false
						if err != nil {
							app.Bots.Err = err.Error()
							return
						}
						app.Bots.StatusNote = tr("Started Look around check")
						app.loadBotDetail(id)
					})
				}()
			}
			saveBtn := func() bool {
				if lookDirty {
					return ui.PrimaryButton(c.Key("save-look"), tr("Save")).Disabled(b.Saving).Clicked()
				}
				return widgets.SmallButton(c.Key("save-look"), tr("Save"), b.Saving).Clicked()
			}
			if saveBtn() {
				b.Saving = true
				b.Err = ""
				sched, focus := b.EditLookSchedule, b.EditLookFocus
				in := bot.LookAroundUpdate{ID: d.Bot.ID, Enabled: b.EditLookOn, Schedule: &sched, Focus: &focus}
				go func() {
					next, err := app.C.ConfigureBotLookAround(in)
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
		},
		func() {
			if next, changed := widgets.SettingSwitch(c, "toggle-look", tr("Scheduled Look around"),
				tr("Automatically wakes this bot on schedule to review projects and report anything that needs attention."),
				b.EditLookOn, b.Saving); changed {
				b.EditLookOn = next
			}
		},
		func() {
			widgets.SettingRow(c, tr("Schedule (cron)"), tr("Local time 5-field cron expression, e.g. 0 9 * * 1-5."), func() {
				ui.TextInput(c.Key("look-cron"), &b.EditLookSchedule).Label(tr("Schedule (cron)")).Placeholder(bot.DefaultLookAroundCron).Width(180).Font(widgets.MonoFont).FontSize(12)
			})
		},
		func() {
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				widgets.SettingLabel(c, tr("Focus"), tr("Optional areas, metrics, or projects to prioritize during each scan."))
				ui.TextInput(c.Key("look-focus"), &b.EditLookFocus).Label(tr("Focus")).Placeholder(tr("Optional: what to watch for")).FillWidth()
			})
		},
	)

	// Linked automations
	if len(d.Automations) > 0 {
		autoRows := make([]func(), 0, len(d.Automations))
		for _, a := range d.Automations {
			a := a
			autoRows = append(autoRows, func() {
				row := ui.ButtonBase(c.Key("bauto:" + a.ID)).Row().FillWidth().MinWidth(0).MinHeight(52).AlignItems(ui.Center).
					Gap(12).Padding(9, 14).Cursor(ui.CursorPointer).Label(a.Name)
				if row.Hovered() {
					row.Background(widgets.Hover)
				}
				row.Transition(widgets.HoverColors)
				row.Children(func() {
					autoTile(c.Key("tile"), d.Bot.Agent, 28)
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, a.Name).FontSize(13).FontWeight(500).SingleLine().Ellipsis("…")
						if a.ScheduleText != "" {
							ui.Text(c, a.ScheduleText).FontSize(11).TextColor(widgets.Muted).SingleLine().Ellipsis("…")
						}
					})
					if a.Access != "" {
						badge(c, a.Access)
					}
					switch {
					case a.Running:
						botStatusPill(c, tr("Running"), autoRun, autoRunBg)
					case !a.Enabled:
						botStatusPill(c, tr("Paused"), widgets.Muted, autoGrayBg)
					default:
						botStatusPill(c, tr("Enabled"), autoOK, autoOKBg)
					}
				})
				if row.Clicked() {
					app.ShowAutomations()
				}
			})
		}
		widgets.SettingsList(c, tr("Automations"), "", autoRows...)
	}

	// Conversations
	if len(d.Threads) > 0 {
		thRows := make([]func(), 0, len(d.Threads))
		for _, th := range d.Threads {
			th := th
			thRows = append(thRows, func() {
				row := ui.ButtonBase(c.Key("bth:" + th.ServerID + th.Title)).Row().FillWidth().MinWidth(0).MinHeight(44).AlignItems(ui.Center).
					Gap(10).Padding(8, 14).Cursor(ui.CursorPointer).Label(th.Title)
				if row.Hovered() {
					row.Background(widgets.Hover)
				}
				row.Transition(widgets.HoverColors)
				row.Children(func() {
					widgets.Icon(c, "message-circle", 15, widgets.Muted)
					ui.Text(c, th.Title).FontSize(13).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
					if th.IsHome {
						badge(c, tr("Home chat"))
					}
					if th.Busy {
						ui.Spinner(c).Size(14, 14).FontSize(12)
					}
				})
				if row.Clicked() {
					if err := app.C.ChangeWorkspace(d.Bot.HomePath); err == nil {
						app.Workspace = app.C.State().Cwd
						app.ExpandedProject = ""
						app.C.SelectThread(app.C.ThreadWithID(th.ID))
						app.Section = ""
					}
				}
			})
		}
		widgets.SettingsList(c, tr("Conversations"), "", thRows...)
	}

	// Active delegated work
	if len(d.ActiveTasks) > 0 {
		taskRows := make([]func(), 0, len(d.ActiveTasks))
		for _, task := range d.ActiveTasks {
			task := task
			taskRows = append(taskRows, func() {
				ui.Row(c.Key("btask:"+task.ID)).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
					widgets.Icon(c, "stack-2", 15, widgets.Muted)
					ui.Text(c, task.Title).FontSize(13).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
					badge(c, task.State)
				})
			})
		}
		widgets.SettingsGroup(c, tr("Delegated work"), "", taskRows...)
	}
}

func (app *App) botChannelsPane(c *ui.Context, d *bot.Detail) {
	b := &app.Bots

	var listRows []func()
	if len(d.Channels) == 0 {
		listRows = append(listRows, func() {
			ui.Column(c).FillWidth().Padding(10, 0).Gap(4).Children(func() {
				ui.Text(c, tr("No external channels configured")).FontSize(13).FontWeight(500)
				ui.Text(c, tr("Connect outbound to Telegram or Slack Socket Mode with no open port. Only listed user IDs can ask this bot.")).FontSize(12).TextColor(widgets.Muted).LineHeight(1.45)
			})
		})
	} else {
		for _, ch := range d.Channels {
			ch := ch
			listRows = append(listRows, func() {
				ui.Row(c.Key("bch:"+ch.ID)).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
						ui.Row(c).AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
							platform := "Telegram"
							switch ch.Kind {
							case bot.ChannelKindSlack:
								platform = "Slack"
							case bot.ChannelKindWebot:
								platform = "WeChat (Webot)"
							}
							title := platform
							if ch.Label != "" {
								title = ch.Label
							}
							ui.Text(c, title).FontSize(13).FontWeight(500).SingleLine().Ellipsis("…")
							badge(c, platform)
							switch ch.SessionMode {
							case bot.SessionModeShared:
								badge(c, tr("Shared chat"))
							case bot.SessionModePerChat:
								badge(c, tr("Per chat"))
							default:
								badge(c, tr("Auto"))
							}
							fg, bg := widgets.Muted, autoGrayBg
							switch ch.State {
							case "connected":
								fg, bg = autoOK, autoOKBg
							case "connecting":
								fg, bg = autoRun, autoRunBg
							case "error":
								fg, bg = widgets.Danger, autoBadBg
							}
							botStatusPill(c, ch.State, fg, bg)
						})
						watchChats := ch.WatchChatLabels()
						if !ch.HasChatScope() && len(ch.AllowedUsers) == 0 {
							ui.Text(c, tr("Watch chats and Who can ask are both empty: all external messages are blocked.")).FontSize(11).TextColor(autoWarn)
						} else {
							if len(watchChats) > 0 {
								ui.Text(c, tr("Watch chats: ")+strings.Join(watchChats, ", ")).FontSize(11).TextColor(widgets.Muted).SingleLine().Ellipsis("…")
							}
							if len(ch.AllowedUsers) > 0 {
								ui.Text(c, tr("Who can ask: ")+strings.Join(ch.AllowedUsers, ", ")).FontSize(11).TextColor(widgets.Muted).SingleLine().Ellipsis("…")
							}
						}
						if ch.Error != "" {
							ui.Text(c, ch.Error).FontSize(11).TextColor(widgets.Danger).MaxLines(2)
						}
					})
					if widgets.SmallButton(c.Key("edit-ch:"+ch.ID), tr("Edit"), b.Saving).Clicked() {
						b.ChannelEditing = true
						b.ChanID = ch.ID
						b.ChanKind = ch.Kind
						b.ChanLabel = ch.Label
						b.ChanBaseURL = ch.BaseURL
						b.ChanEnabled = ch.Enabled
						b.ChanChats = strings.Join(ch.AllowedChats, ", ")
						b.ChanUsers = strings.Join(ch.AllowedUsers, ", ")
						b.ChanAccess = ch.Access
						b.ChanSessionMode = ch.SessionMode
						if b.ChanSessionMode == "" {
							b.ChanSessionMode = bot.SessionModeAuto
						}
						b.ChanBotToken = ""
						b.ChanAppToken = ""
					}
					rem := widgets.Quiet(c.Key("del-ch:"+ch.ID)).Height(26).PaddingX(10).Radius(6).Border(1, widgets.Border).Background(widgets.Panel).Disabled(b.Saving)
					rem.Children(func() { ui.Text(c, tr("Remove")).FontSize(12).TextColor(widgets.Danger) })
					if rem.Clicked() {
						b.Saving = true
						botID, chID := d.Bot.ID, ch.ID
						go func() {
							next, err := app.C.DeleteBotChannel(botID, chID)
							app.C.Dispatch(func() {
								app.Bots.Saving = false
								if err != nil {
									app.Bots.Err = err.Error()
									return
								}
								app.applyBotDetail(next)
							})
						}()
					}
				})
			})
		}
	}

	widgets.SettingsGroupActions(c, tr("External channels"),
		tr("Credentials are stored locally with 0600 permissions and never written to bots.json or synced to state snapshots."),
		func() {
			if !b.ChannelEditing {
				if widgets.SmallButton(c.Key("add-channel"), tr("Add channel"), b.Saving).Clicked() {
					b.ChannelEditing = true
					b.ChanID = ""
					b.ChanKind = bot.ChannelKindTelegram
					b.ChanLabel = ""
					b.ChanBaseURL = ""
					b.ChanEnabled = true
					b.ChanChats = ""
					b.ChanUsers = ""
					b.ChanAccess = bot.DefaultChannelAccess
					b.ChanSessionMode = bot.SessionModeAuto
					b.ChanBotToken = ""
					b.ChanAppToken = ""
				}
			}
		},
		listRows...,
	)

	if b.ChannelEditing {
		formTitle := tr("Add channel")
		if b.ChanID != "" {
			formTitle = tr("Edit channel")
		}
		formRows := []func(){
			func() {
				widgets.SettingRow(c, tr("Platform"), tr("Outbound connection with no public webhook required."), func() {
					opts := []widgets.Option[string]{
						{Value: bot.ChannelKindTelegram, Label: "Telegram"},
						{Value: bot.ChannelKindSlack, Label: "Slack"},
						{Value: bot.ChannelKindWebot, Label: "WeChat (Webot)"},
					}
					if next, changed := widgets.SegmentedOption(c.Key("chan-kind"), b.ChanKind, opts, nil); changed {
						b.ChanKind = next
						if next == bot.ChannelKindWebot && b.ChanBaseURL == "" {
							b.ChanBaseURL = bot.DefaultWebotURL
						}
					}
				})
			},
			func() {
				if next, changed := widgets.SettingSwitch(c, "ch-enabled", tr("Enabled"),
					tr("Keep this channel connected while Miya runs."),
					b.ChanEnabled, b.Saving); changed {
					b.ChanEnabled = next
				}
			},
			func() {
				widgets.SettingRow(c, tr("Session routing"), tr("Auto shares the bot's Home Chat for private DMs and isolates each group chat."), func() {
					mode := b.ChanSessionMode
					if mode == "" {
						mode = bot.SessionModeAuto
					}
					opts := []widgets.Option[string]{
						{Value: bot.SessionModeAuto, Label: tr("Auto")},
						{Value: bot.SessionModeShared, Label: tr("Shared chat")},
						{Value: bot.SessionModePerChat, Label: tr("Per chat")},
					}
					if next, changed := widgets.SegmentedOption(c.Key("chan-session-mode"), mode, opts, nil); changed {
						b.ChanSessionMode = next
					}
				})
			},
			func() {
				widgets.SettingRow(c, tr("Label"), tr("Optional name shown in the channel list."), func() {
					ui.TextInput(c.Key("ch-label"), &b.ChanLabel).Label(tr("Label")).Placeholder(tr("Optional display label")).Width(240)
				})
			},
		}
		if b.ChanKind == bot.ChannelKindWebot {
			formRows = append(formRows, func() {
				widgets.SettingRow(c, tr("Webot API URL"), tr("Local or tunneled Webot URL (e.g. http://127.0.0.1:5081, or /group/<name> / /dm/<name> to watch one chat)."), func() {
					ui.TextInput(c.Key("ch-base-url"), &b.ChanBaseURL).Label(tr("Webot API URL")).Placeholder(bot.DefaultWebotURL).Width(240).Font(widgets.MonoFont).FontSize(12)
				})
			})
		}
		tokenLabel := tr("Bot token")
		tokenHelp := tr("Telegram token or Slack xoxb- token (leave empty to keep existing).")
		if b.ChanKind == bot.ChannelKindWebot {
			tokenLabel = tr("API key")
			tokenHelp = tr("Webot WX_WECHAT_API_KEY (leave empty to keep existing).")
		}
		formRows = append(formRows, func() {
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				widgets.SettingLabel(c, tokenLabel, tokenHelp)
				ui.TextInput(c.Key("ch-bot-token"), &b.ChanBotToken).Password().Label(tokenLabel).Placeholder("…").FillWidth()
			})
		})
		if b.ChanKind == bot.ChannelKindSlack {
			formRows = append(formRows, func() {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					widgets.SettingLabel(c, tr("Slack app-level token"), tr("Socket Mode token with connections:write scope."))
					ui.TextInput(c.Key("ch-app-token"), &b.ChanAppToken).Password().Label(tr("Slack app-level token")).Placeholder("xapp-…").FillWidth()
				})
			})
		}
		chatsHelp := tr("Optional: comma-separated chat or channel IDs/names to watch. Other chats are silently ignored.")
		chatsPlaceholder := "-1001234567890"
		usersHelp := tr("Optional when Watch chats is set. Comma-separated user IDs (e.g. 123456789 or U01234567).")
		usersPlaceholder := "123456789"
		if b.ChanKind == bot.ChannelKindWebot {
			chatsHelp = tr("Optional: comma-separated group names, @chatroom IDs, WeChat IDs, nicknames, remarks, or wxid. Other chats are silently ignored.")
			chatsPlaceholder = tr("e.g. Ops Group, 12345@chatroom, WeChat ID, nickname, wxid_...")
			usersHelp = tr("Optional when Watch chats is set. Comma-separated WeChat IDs, nicknames, remarks, or wxid. Groups only respond when @-mentioned.")
			usersPlaceholder = tr("WeChat ID, nickname, or wxid_...")
		}
		formRows = append(formRows,
			func() {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					widgets.SettingLabel(c, tr("Watch chats"), chatsHelp)
					ui.TextInput(c.Key("ch-chats"), &b.ChanChats).Label(tr("Watch chats")).Placeholder(chatsPlaceholder).FillWidth()
				})
			},
			func() {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					widgets.SettingLabel(c, tr("Who can ask"), usersHelp)
					ui.TextInput(c.Key("ch-users"), &b.ChanUsers).Label(tr("Who can ask")).Placeholder(usersPlaceholder).FillWidth()
				})
			},
			func() {
				ui.Row(c).FillWidth().Justify(ui.End).Gap(8).AlignItems(ui.Center).Children(func() {
					if widgets.SmallButton(c.Key("ch-cancel"), tr("Cancel"), b.Saving).Clicked() {
						b.ChannelEditing = false
					}
					if ui.PrimaryButton(c.Key("ch-save"), tr("Save channel")).Disabled(b.Saving).Clicked() {
						b.Saving = true
						b.Err = ""
						var chats []string
						for _, part := range strings.FieldsFunc(b.ChanChats, func(r rune) bool { return r == ',' || r == '，' }) {
							if s := strings.TrimSpace(part); s != "" {
								chats = append(chats, s)
							}
						}
						var users []string
						for _, part := range strings.FieldsFunc(b.ChanUsers, func(r rune) bool { return r == ',' || r == '，' }) {
							if s := strings.TrimSpace(part); s != "" {
								users = append(users, s)
							}
						}
						in := bot.ChannelSaveInput{
							BotID:        d.Bot.ID,
							ChannelID:    b.ChanID,
							Kind:         b.ChanKind,
							Label:        b.ChanLabel,
							BaseURL:      b.ChanBaseURL,
							Enabled:      b.ChanEnabled,
							AllowedChats: chats,
							AllowedUsers: users,
							Access:       b.ChanAccess,
							SessionMode:  b.ChanSessionMode,
							BotToken:     b.ChanBotToken,
							AppToken:     b.ChanAppToken,
						}
						go func() {
							next, err := app.C.SaveBotChannel(in)
							app.C.Dispatch(func() {
								app.Bots.Saving = false
								if err != nil {
									app.Bots.Err = err.Error()
									return
								}
								app.Bots.ChannelEditing = false
								app.Bots.ChanBotToken = ""
								app.Bots.ChanAppToken = ""
								app.Bots.StatusNote = tr("Saved channel")
								app.applyBotDetail(next)
							})
						}()
					}
				})
			},
		)
		widgets.SettingsGroup(c, formTitle, "", formRows...)
	}
}
