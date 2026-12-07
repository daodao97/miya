package desktopui

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/bot"
	"miya/internal/widgets"
)

func (app *App) botAttentionGroup(d *bot.Detail) {
	c := ui.Current()
	rows := make([]func(), 0, len(d.Attention))
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	for i, att := range d.Attention {
		i, att := i, att
		rows = append(rows, func() {
			ui.Row().Key(i).Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(12)).Children(func() {
				widgets.Icon("alert-circle", 16, autoWarn)
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					ui.Text(att.Title).Style(style.FontSize(13), style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"))
					if att.Detail != "" {
						ui.Text(att.Detail).Style(style.FontSize(11), style.TextColor(widgets.Muted), style.MaxLines(2))
					}
				})
				if att.ThreadID != 0 {
					// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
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
	widgets.SettingsGroup(tr("Needs you"), "", rows...)
}

func (app *App) botRoutinesPane(d *bot.Detail) {
	c := ui.Current()
	b := &app.Bots

	if len(d.Attention) > 0 {
		app.botAttentionGroup(d)
	}

	// Look around schedule & focus
	lookDirty := b.EditLookOn != d.LookAround.Enabled ||
		strings.TrimSpace(b.EditLookSchedule) != strings.TrimSpace(d.LookAround.Schedule) ||
		strings.TrimSpace(b.EditLookFocus) != strings.TrimSpace(d.LookAround.Focus)
	widgets.SettingsGroupActions(tr("Look around & automations"),
		tr("Scheduled read-only scan across registered projects; never edits files or sends external messages."),
		func() {
			// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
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
					// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
					return ui.PrimaryButton(tr("Save")).Key("save-look").Disabled(b.Saving).Clicked()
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
			if next, changed := widgets.SettingSwitch("toggle-look", tr("Scheduled Look around"),
				tr("Automatically wakes this bot on schedule to review projects and report anything that needs attention."),
				b.EditLookOn, b.Saving); changed {
				b.EditLookOn = next
			}
		},
		func() {
			widgets.SettingRow(tr("Schedule (cron)"), tr("Local time 5-field cron expression, e.g. 0 9 * * 1-5."), func() {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep b.EditLookSchedule in a *ui.Signal and pass it
				ui.TextInput(&b.EditLookSchedule).Placeholder(bot.DefaultLookAroundCron).Key("look-cron").Label(tr("Schedule (cron)")).Style(style.Width(180), style.Font(widgets.MonoFont), style.FontSize(12))
			})
		},
		func() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
				widgets.SettingLabel(tr("Focus"), tr("Optional areas, metrics, or projects to prioritize during each scan."))
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep b.EditLookFocus in a *ui.Signal and pass it
				ui.TextInput(&b.EditLookFocus).Placeholder(tr("Optional: what to watch for")).Key("look-focus").Label(tr("Focus")).Style(style.Width(style.Fill))
			})
		},
	)

	// Linked automations
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(d.Automations) > 0 {
		autoRows := make([]func(), 0, len(d.Automations))
		for _, a := range d.Automations {
			a := a
			autoRows = append(autoRows, func() {
				row := ui.ButtonBase().Key("bauto:"+a.ID).Style(style.Direction(style.Horizontal), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(52), style.Align(style.Center), style.Gap(12), style.Padding(9, 14), style.Cursor(style.CursorPointer)).Label(a.Name)
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				if row.Hovered() {
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					row.Background(widgets.Hover)
				}
				// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
				row.Transition(widgets.HoverColors)
				row.Children(func() {
					// TODO(mygo 1.0): autoTile no longer takes a context: give the key to the element it makes with .Key
					autoTile(d.Bot.Agent, 28)
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Text(a.Name).Style(style.FontSize(13), style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"))
						if a.ScheduleText != "" {
							ui.Text(a.ScheduleText).Style(style.FontSize(11), style.TextColor(widgets.Muted), style.SingleLine(true), style.Ellipsis("…"))
						}
					})
					if a.Access != "" {
						badge(a.Access)
					}
					switch {
					case a.Running:
						botStatusPill(tr("Running"), autoRun, autoRunBg)
					case !a.Enabled:
						botStatusPill(tr("Paused"), widgets.Muted, autoGrayBg)
					default:
						botStatusPill(tr("Enabled"), autoOK, autoOKBg)
					}
				})
				row.OnClick(func() {
					app.ShowAutomations()
				})
			})
		}
		widgets.SettingsList(tr("Automations"), "", autoRows...)
	}

	// Conversations
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(d.Threads) > 0 {
		thRows := make([]func(), 0, len(d.Threads))
		for _, th := range d.Threads {
			th := th
			thRows = append(thRows, func() {
				row := ui.ButtonBase().Key("bth:"+th.ServerID+th.Title).Style(style.Direction(style.Horizontal), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(44), style.Align(style.Center), style.Gap(10), style.Padding(8, 14), style.Cursor(style.CursorPointer)).Label(th.Title)
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				if row.Hovered() {
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					row.Background(widgets.Hover)
				}
				row.Transition(widgets.HoverColors)
				row.Children(func() {
					widgets.Icon("message-circle", 15, widgets.Muted)
					ui.Text(th.Title).Style(style.FontSize(13), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
					if th.IsHome {
						badge(tr("Home chat"))
					}
					if th.Busy {
						ui.Spinner().Style(style.Width(14), style.Height(14), style.FontSize(12))
					}
				})
				// TODO(mygo 1.0): this handler changes app.Workspace, app.ExpandedProject, app.Section, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				row.OnClick(func() {
					if err := app.C.ChangeWorkspace(d.Bot.HomePath); err == nil {
						app.Workspace = app.C.State().Cwd
						app.ExpandedProject = ""
						app.C.SelectThread(app.C.ThreadWithID(th.ID))
						app.Section = ""
					}
				})
			})
		}
		widgets.SettingsList(tr("Conversations"), "", thRows...)
	}

	// Active delegated work
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(d.ActiveTasks) > 0 {
		taskRows := make([]func(), 0, len(d.ActiveTasks))
		for _, task := range d.ActiveTasks {
			task := task
			taskRows = append(taskRows, func() {
				ui.Row().Key("btask:"+task.ID).Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(10)).Children(func() {
					widgets.Icon("stack-2", 15, widgets.Muted)
					ui.Text(task.Title).Style(style.FontSize(13), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
					badge(task.State)
				})
			})
		}
		widgets.SettingsGroup(tr("Delegated work"), "", taskRows...)
	}
}

func (app *App) botChannelsPane(d *bot.Detail) {
	c := ui.Current()
	b := &app.Bots

	var listRows []func()
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(d.Channels) == 0 {
		listRows = append(listRows, func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(10, 0), style.Gap(4)).Children(func() {
				ui.Text(tr("No external channels configured")).Style(style.FontSize(13), style.FontWeight(500))
				ui.Text(tr("Connect outbound to Telegram or Slack Socket Mode with no open port. Only listed user IDs can ask this bot.")).Style(style.FontSize(12), style.TextColor(widgets.Muted), style.LineHeight(1.45))
			})
		})
	} else {
		for _, ch := range d.Channels {
			ch := ch
			listRows = append(listRows, func() {
				ui.Row().Key("bch:"+ch.ID).Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Center)).Children(func() {
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
						ui.Row().Style(style.Align(style.Center), style.Gap(8), style.Wrap(true)).Children(func() {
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
							ui.Text(title).Style(style.FontSize(13), style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"))
							badge(platform)
							switch ch.SessionMode {
							case bot.SessionModeShared:
								badge(tr("Shared chat"))
							case bot.SessionModePerChat:
								badge(tr("Per chat"))
							default:
								badge(tr("Auto"))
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
							botStatusPill(ch.State, fg, bg)
						})
						watchChats := ch.WatchChatLabels()
						if !ch.HasChatScope() && len(ch.AllowedUsers) == 0 {
							ui.Text(tr("Watch chats and Who can ask are both empty: all external messages are blocked.")).Style(style.FontSize(11), style.TextColor(autoWarn))
						} else {
							if len(watchChats) > 0 {
								ui.Text(tr("Watch chats: ")+strings.Join(watchChats, ", ")).Style(style.FontSize(11), style.TextColor(widgets.Muted), style.SingleLine(true), style.Ellipsis("…"))
							}
							if len(ch.AllowedUsers) > 0 {
								ui.Text(tr("Who can ask: ")+strings.Join(ch.AllowedUsers, ", ")).Style(style.FontSize(11), style.TextColor(widgets.Muted), style.SingleLine(true), style.Ellipsis("…"))
							}
						}
						if ch.Error != "" {
							ui.Text(ch.Error).Style(style.FontSize(11), style.TextColor(widgets.Danger), style.MaxLines(2))
						}
					})
					// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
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
					rem.Children(func() { ui.Text(tr("Remove")).Style(style.FontSize(12), style.TextColor(widgets.Danger)) })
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

	widgets.SettingsGroupActions(tr("External channels"),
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

	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if b.ChannelEditing {
		formTitle := tr("Add channel")
		if b.ChanID != "" {
			formTitle = tr("Edit channel")
		}
		formRows := []func(){
			func() {
				widgets.SettingRow(tr("Platform"), tr("Outbound connection with no public webhook required."), func() {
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
				if next, changed := widgets.SettingSwitch("ch-enabled", tr("Enabled"),
					tr("Keep this channel connected while Miya runs."),
					b.ChanEnabled, b.Saving); changed {
					b.ChanEnabled = next
				}
			},
			func() {
				widgets.SettingRow(tr("Session routing"), tr("Auto shares the bot's Home Chat for private DMs and isolates each group chat."), func() {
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
				widgets.SettingRow(tr("Label"), tr("Optional name shown in the channel list."), func() {
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep b.ChanLabel in a *ui.Signal and pass it
					ui.TextInput(&b.ChanLabel).Placeholder(tr("Optional display label")).Key("ch-label").Label(tr("Label")).Style(style.Width(240))
				})
			},
		}
		if b.ChanKind == bot.ChannelKindWebot {
			formRows = append(formRows, func() {
				widgets.SettingRow(tr("Webot API URL"), tr("Local or tunneled Webot URL (e.g. http://127.0.0.1:5081, or /group/<name> / /dm/<name> to watch one chat)."), func() {
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep b.ChanBaseURL in a *ui.Signal and pass it
					ui.TextInput(&b.ChanBaseURL).Placeholder(bot.DefaultWebotURL).Key("ch-base-url").Label(tr("Webot API URL")).Style(style.Width(240), style.Font(widgets.MonoFont), style.FontSize(12))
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
			ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
				widgets.SettingLabel(tokenLabel, tokenHelp)
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep b.ChanBotToken in a *ui.Signal and pass it
				ui.TextInput(&b.ChanBotToken).Password(true).Placeholder("…").Key("ch-bot-token").Label(tokenLabel).Style(style.Width(style.Fill))
			})
		})
		if b.ChanKind == bot.ChannelKindSlack {
			formRows = append(formRows, func() {
				ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
					widgets.SettingLabel(tr("Slack app-level token"), tr("Socket Mode token with connections:write scope."))
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep b.ChanAppToken in a *ui.Signal and pass it
					ui.TextInput(&b.ChanAppToken).Password(true).Placeholder("xapp-…").Key("ch-app-token").Label(tr("Slack app-level token")).Style(style.Width(style.Fill))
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
				ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
					widgets.SettingLabel(tr("Watch chats"), chatsHelp)
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep b.ChanChats in a *ui.Signal and pass it
					ui.TextInput(&b.ChanChats).Placeholder(chatsPlaceholder).Key("ch-chats").Label(tr("Watch chats")).Style(style.Width(style.Fill))
				})
			},
			func() {
				ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
					widgets.SettingLabel(tr("Who can ask"), usersHelp)
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep b.ChanUsers in a *ui.Signal and pass it
					ui.TextInput(&b.ChanUsers).Placeholder(usersPlaceholder).Key("ch-users").Label(tr("Who can ask")).Style(style.Width(style.Fill))
				})
			},
			func() {
				ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8), style.Align(style.Center)).Children(func() {
					if widgets.SmallButton(c.Key("ch-cancel"), tr("Cancel"), b.Saving).Clicked() {
						b.ChannelEditing = false
					}
					// TODO(mygo 1.0): this handler changes b.Saving, b.Err, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					ui.PrimaryButton(tr("Save channel")).Key("ch-save").Disabled(b.Saving).OnClick(func() {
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
					})
				})
			},
		)
		widgets.SettingsGroup(formTitle, "", formRows...)
	}
}
