package nsui

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"miya/internal/bot"
	"miya/internal/nswidgets"
)

func splitCSV(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func botProfile(cx *core.Scope, c Host, b bot.View, back func(), showChat func(), showAutomations func(automationShortcut)) core.Node {
	detail := core.NewSignal[*bot.Detail](cx, nil)
	loadErr := core.NewSignal(cx, "")
	busy := core.NewSignal(cx, true)
	soul := core.NewSignal(cx, "")
	memText := core.NewSignal(cx, "")
	rulesText := core.NewSignal(cx, "")
	lookOn := core.NewSignal(cx, false)
	lookSched := core.NewSignal(cx, "")
	lookFocus := core.NewSignal(cx, "")
	statusMsg := core.NewSignal(cx, "")

	// Channel add/edit form signals
	chanOpen := core.NewSignal(cx, false)
	chanID := core.NewSignal(cx, "")
	chanKind := core.NewSignal(cx, bot.ChannelKindTelegram)
	chanEnabled := core.NewSignal(cx, true)
	chanSessionMode := core.NewSignal(cx, bot.SessionModeAuto)
	chanLabel := core.NewSignal(cx, "")
	chanBaseURL := core.NewSignal(cx, "")
	chanBotToken := core.NewSignal(cx, "")
	chanAppToken := core.NewSignal(cx, "")
	chanChats := core.NewSignal(cx, "")
	chanUsers := core.NewSignal(cx, "")

	applyDetail := func(d bot.Detail) {
		copyDetail := d
		detail.Set(&copyDetail)
		soul.Set(d.Soul)
		memText.Set(d.Memory)
		rulesText.Set(strings.Join(d.Rules, "\n"))
		lookOn.Set(d.LookAround.Enabled)
		lookSched.Set(d.LookAround.Schedule)
		lookFocus.Set(d.LookAround.Focus)
	}
	load := func() {
		busy.Set(true)
		loadErr.Set("")
		if c.State().Remote == nil {
			d, err := c.BotDetail(b.ID)
			busy.Set(false)
			if err != nil {
				loadErr.Set(err.Error())
				return
			}
			applyDetail(d)
			return
		}
		go func() {
			d, err := c.BotDetail(b.ID)
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					loadErr.Set(err.Error())
					return
				}
				applyDetail(d)
			})
		}()
	}
	cx.Post(load)

	runDetailOp := func(fn func() (bot.Detail, string, error)) {
		if busy.Get() {
			return
		}
		busy.Set(true)
		loadErr.Set("")
		statusMsg.Set("")
		finish := func(d bot.Detail, msg string, err error) {
			busy.Set(false)
			if err != nil {
				loadErr.Set(err.Error())
				return
			}
			if d.Bot.ID != "" {
				applyDetail(d)
			}
			if msg != "" {
				statusMsg.Set(msg)
			}
		}
		if c.State().Remote == nil {
			d, msg, err := fn()
			finish(d, msg, err)
			return
		}
		go func() {
			d, msg, err := fn()
			cx.Post(func() { finish(d, msg, err) })
		}()
	}

	startChannelForm := func(ch *bot.ChannelStatus) {
		chanBotToken.Set("")
		chanAppToken.Set("")
		if ch == nil {
			chanID.Set("")
			chanKind.Set(bot.ChannelKindTelegram)
			chanEnabled.Set(true)
			chanSessionMode.Set(bot.SessionModeAuto)
			chanLabel.Set("")
			chanBaseURL.Set("")
			chanChats.Set("")
			chanUsers.Set("")
		} else {
			chanID.Set(ch.ID)
			chanKind.Set(ch.Kind)
			chanEnabled.Set(ch.Enabled)
			mode := ch.SessionMode
			if mode == "" {
				mode = bot.SessionModeAuto
			}
			chanSessionMode.Set(mode)
			chanLabel.Set(ch.Label)
			chanBaseURL.Set(ch.BaseURL)
			chanChats.Set(strings.Join(ch.WatchChatLabels(), ", "))
			chanUsers.Set(strings.Join(ch.AllowedUsers, ", "))
		}
		chanOpen.Set(true)
	}

	colors := nswidgets.ColorsOf(cx)
	return autoColumn(
		settingsActions(autoButton("bot-profile-back", "Back", back), nswidgets.BotAvatar(cx, b, 28), autoHeading(b.Name)),
		autoMuted(cx, b.HomePath),
		core.Show{When: func() bool { return loadErr.Get() != "" }, Then: func(*core.Scope) core.Node {
			return core.Text{ContentFunc: loadErr.Get, StyleFunc: func() core.Style { return core.Style{Color: colors.Danger(), FontSize: 12} }}
		}},
		core.Show{When: func() bool { return statusMsg.Get() != "" }, Then: func(*core.Scope) core.Node {
			return core.Text{ContentFunc: statusMsg.Get, StyleFunc: func() core.Style { return core.Style{Color: colors.Muted(), FontSize: 12} }}
		}},
		core.Dynamic(func(cx *core.Scope) core.Node {
			d := detail.Get()
			if d == nil {
				return core.Show{When: busy.Get, Then: func(*core.Scope) core.Node { return ui.Spinner{} }}
			}
			var sections []core.Node
			// Attention items
			if len(d.Attention) > 0 {
				var attRows []core.Node
				for i, att := range d.Attention {
					att := att
					var act core.Node
					if att.ThreadID != 0 {
						act = settingsButton(fmt.Sprintf("bot-att-chat-%d", i), tr("Open chat"), func() {
							if err := c.ChangeWorkspace(d.Bot.HomePath); err == nil {
								c.SelectThread(c.ThreadWithID(att.ThreadID))
								showChat()
							}
						}, nil)
					} else if att.Automation != "" {
						act = settingsButton(fmt.Sprintf("bot-att-auto-%d", i), tr("Automations"), func() {
							showAutomations(automationShortcut{detail: att.Automation})
						}, nil)
					}
					attRows = append(attRows, ui.FormRow{Title: att.Title, Detail: att.Detail, Control: act})
				}
				sections = append(sections, autoCard(cx, settingsSectionTitle(tr("Needs you")), ui.FormSection{Children: attRows}))
			}

			// Routines card with schedule & focus editing
			sections = append(sections, autoCard(cx,
				settingsSectionTitle(tr("Look around & automations")),
				autoMuted(cx, tr("Scheduled read-only scan across registered projects; never edits files or sends external messages.")),
				ui.FormSection{Children: []core.Node{
					ui.FormRow{
						Title:   tr("Scheduled Look around"),
						Detail:  tr("Automatically wakes this bot on schedule to review projects and report anything that needs attention."),
						Control: ui.Switch{TestID: "bot-lookaround-toggle", Label: tr("Scheduled Look around"), Checked: lookOn.Get, Disabled: busy.Get, OnChange: lookOn.Set},
					},
					ui.FormRow{
						Title:   tr("Schedule (cron)"),
						Detail:  tr("Local time 5-field cron expression, e.g. 0 9 * * 1-5."),
						Control: ui.Input{TestID: "bot-look-cron", Label: tr("Schedule (cron)"), Placeholder: bot.DefaultLookAroundCron, Value: lookSched.Get, OnChange: lookSched.Set, Style: core.Style{Width: core.Pt(180)}},
					},
					ui.FormRow{
						Title:   tr("Focus"),
						Detail:  tr("Optional areas, metrics, or projects to prioritize during each scan."),
						Control: ui.Input{TestID: "bot-look-focus", Label: tr("Focus"), Placeholder: tr("Optional: what to watch for"), Value: lookFocus.Get, OnChange: lookFocus.Set, Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(180)}},
					},
				}},
				autoRow(
					ui.Button{TestID: "bot-look-save", Text: tr("Save"), Variant: ui.ButtonPrimary, Disabled: busy.Get, OnPress: func() {
						sched, focus := lookSched.Get(), lookFocus.Get()
						runDetailOp(func() (bot.Detail, string, error) {
							next, err := c.ConfigureBotLookAround(bot.LookAroundUpdate{ID: b.ID, Enabled: lookOn.Get(), Schedule: &sched, Focus: &focus})
							return next, tr("Saved"), err
						})
					}},
					settingsButton("bot-lookaround-now", tr("Look now"), func() {
						runDetailOp(func() (bot.Detail, string, error) {
							if err := c.RunBotLookAroundNow(b.ID); err != nil {
								return bot.Detail{}, "", err
							}
							next, err := c.BotDetail(b.ID)
							return next, tr("Started Look around check"), err
						})
					}, func() bool { return busy.Get() || d.Bot.Paused }),
					settingsButton("bot-tidy-memory", tr("Tidy memory"), func() {
						runDetailOp(func() (bot.Detail, string, error) {
							next, res, err := c.TidyBotMemory(b.ID)
							msg := ""
							if err == nil && res.Changed {
								msg = fmt.Sprintf(tr("Removed %d duplicates, kept %d lines"), res.RemovedDuplicate, res.KeptLines)
							}
							return next, msg, err
						})
					}, busy.Get),
					autoButton("bot-add-duty", "Add a duty", func() {
						showAutomations(automationShortcut{project: b.HomePath, agent: b.Agent})
					}),
				),
			))

			// Conversations
			if len(d.Threads) > 0 {
				var rows []core.Node
				for _, th := range d.Threads {
					th := th
					detailLabel := ""
					if th.IsHome {
						detailLabel = tr("Home chat")
					}
					rows = append(rows, ui.FormRow{
						Title:  th.Title,
						Detail: detailLabel,
						Control: settingsButton("bot-open-thread-"+fmt.Sprintf("%d", th.ID), tr("Open chat"), func() {
							if err := c.ChangeWorkspace(d.Bot.HomePath); err == nil {
								c.SelectThread(c.ThreadWithID(th.ID))
								showChat()
							}
						}, nil),
					})
				}
				sections = append(sections, autoCard(cx, settingsSectionTitle(tr("Conversations")), ui.FormSection{Children: rows}))
			}

			// Active delegated work
			if len(d.ActiveTasks) > 0 {
				var rows []core.Node
				for _, task := range d.ActiveTasks {
					rows = append(rows, ui.FormRow{Title: task.Title, Detail: task.State})
				}
				sections = append(sections, autoCard(cx, settingsSectionTitle(tr("Delegated work")), ui.FormSection{Children: rows}))
			}

			// Automations summary
			if len(d.Automations) > 0 {
				var rows []core.Node
				for _, a := range d.Automations {
					a := a
					rows = append(rows, ui.FormRow{TestID: "bot-duty-" + a.ID, Title: a.Name, Detail: a.ScheduleText,
						OnPress: func() { showAutomations(automationShortcut{detail: a.ID}) }})
				}
				sections = append(sections, autoCard(cx, settingsSectionTitle(tr("Automations")), ui.FormSection{Children: rows}))
			}

			// External channels with full Add/Edit form
			var chanNodes []core.Node
			chanNodes = append(chanNodes, autoRow(
				settingsSectionTitle(tr("External channels")),
				settingsButton("bot-add-channel", tr("Add channel"), func() { startChannelForm(nil) }, busy.Get),
			))
			if len(d.Channels) == 0 {
				chanNodes = append(chanNodes, autoMuted(cx, tr("No external channels configured")))
			} else {
				var rows []core.Node
				for _, ch := range d.Channels {
					ch := ch
					title := ch.Label
					if title == "" {
						title = ch.Kind
					}
					status := ch.State
					if ch.Error != "" {
						status += " · " + ch.Error
					}
					rows = append(rows, ui.FormRow{
						Title:  title,
						Detail: status,
						Control: settingsActions(
							settingsButton("bot-edit-ch-"+ch.ID, tr("Edit"), func() { cp := ch; startChannelForm(&cp) }, busy.Get),
							settingsButton("bot-del-ch-"+ch.ID, tr("Delete"), func() {
								runDetailOp(func() (bot.Detail, string, error) {
									next, err := c.DeleteBotChannel(b.ID, ch.ID)
									return next, "", err
								})
							}, busy.Get),
						),
					})
				}
				chanNodes = append(chanNodes, ui.FormSection{Children: rows})
			}
			chanNodes = append(chanNodes, core.Show{When: chanOpen.Get, Then: func(cx *core.Scope) core.Node {
				return core.Dynamic(func(cx *core.Scope) core.Node {
					kind := chanKind.Get()
					formTitle := tr("Add channel")
					if chanID.Get() != "" {
						formTitle = tr("Edit channel")
					}
					rows := []core.Node{
						ui.FormRow{
							Title: tr("Platform"),
							Control: settingsSelect{
								TestID: "bot-chan-kind",
								Label:  tr("Platform"),
								Options: []ui.Option[string]{
									{Value: bot.ChannelKindTelegram, Label: "Telegram"},
									{Value: bot.ChannelKindSlack, Label: "Slack"},
									{Value: bot.ChannelKindWebot, Label: "WeChat (Webot)"},
								},
								Value: chanKind.Get,
								OnChange: func(next string) {
									chanKind.Set(next)
									if next == bot.ChannelKindWebot && chanBaseURL.GetUntracked() == "" {
										chanBaseURL.Set(bot.DefaultWebotURL)
									}
								},
							},
						},
						ui.FormRow{
							Title:   tr("Enabled"),
							Control: ui.Switch{TestID: "bot-chan-enabled", Label: tr("Enabled"), Checked: chanEnabled.Get, OnChange: chanEnabled.Set},
						},
						ui.FormRow{
							Title: tr("Session routing"),
							Control: settingsSelect{
								TestID: "bot-chan-session-mode",
								Label:  tr("Session routing"),
								Options: []ui.Option[string]{
									{Value: bot.SessionModeAuto, Label: tr("Auto")},
									{Value: bot.SessionModeShared, Label: tr("Shared chat")},
									{Value: bot.SessionModePerChat, Label: tr("Per chat")},
								},
								Value:    chanSessionMode.Get,
								OnChange: chanSessionMode.Set,
							},
						},
						ui.FormRow{
							Title:   tr("Label"),
							Control: ui.Input{TestID: "bot-chan-label", Label: tr("Label"), Placeholder: tr("Optional display label"), Value: chanLabel.Get, OnChange: chanLabel.Set},
						},
					}
					if kind == bot.ChannelKindWebot {
						rows = append(rows, ui.FormRow{
							Title:   tr("Webot API URL"),
							Control: ui.Input{TestID: "bot-chan-baseurl", Label: tr("Webot API URL"), Placeholder: bot.DefaultWebotURL, Value: chanBaseURL.Get, OnChange: chanBaseURL.Set},
						})
					}
					tokenLabel := tr("Bot token")
					if kind == bot.ChannelKindWebot {
						tokenLabel = tr("API key")
					}
					rows = append(rows, ui.FormRow{
						Title:   tokenLabel,
						Control: ui.Input{TestID: "bot-chan-token", Label: tokenLabel, Masked: true, Value: chanBotToken.Get, OnChange: chanBotToken.Set},
					})
					if kind == bot.ChannelKindSlack {
						rows = append(rows, ui.FormRow{
							Title:   tr("Slack app-level token"),
							Control: ui.Input{TestID: "bot-chan-apptoken", Label: tr("Slack app-level token"), Masked: true, Value: chanAppToken.Get, OnChange: chanAppToken.Set},
						})
					}
					rows = append(rows,
						ui.FormRow{
							Title:   tr("Watch chats"),
							Control: ui.Input{TestID: "bot-chan-chats", Label: tr("Watch chats"), Value: chanChats.Get, OnChange: chanChats.Set},
						},
						ui.FormRow{
							Title:   tr("Who can ask"),
							Control: ui.Input{TestID: "bot-chan-users", Label: tr("Who can ask"), Value: chanUsers.Get, OnChange: chanUsers.Set},
						},
					)
					return settingsColumn(
						settingsSectionTitle(formTitle),
						ui.FormSection{Children: rows},
						settingsFormActions(
							settingsButton("bot-chan-cancel", tr("Cancel"), func() { chanOpen.Set(false) }, busy.Get),
							ui.Button{TestID: "bot-chan-save", Text: tr("Save channel"), Variant: ui.ButtonPrimary, Disabled: busy.Get, OnPress: func() {
								in := bot.ChannelSaveInput{
									BotID:        b.ID,
									ChannelID:    chanID.Get(),
									Kind:         chanKind.Get(),
									Label:        strings.TrimSpace(chanLabel.Get()),
									BaseURL:      strings.TrimSpace(chanBaseURL.Get()),
									Enabled:      chanEnabled.Get(),
									SessionMode:  chanSessionMode.Get(),
									AllowedChats: splitCSV(chanChats.Get()),
									AllowedUsers: splitCSV(chanUsers.Get()),
									BotToken:     strings.TrimSpace(chanBotToken.Get()),
									AppToken:     strings.TrimSpace(chanAppToken.Get()),
								}
								runDetailOp(func() (bot.Detail, string, error) {
									next, err := c.SaveBotChannel(in)
									if err == nil {
										chanOpen.Set(false)
									}
									return next, tr("Saved channel"), err
								})
							}},
						),
					)
				})
			}})
			sections = append(sections, autoCard(cx, chanNodes...))

			// Workspace Markdown files: SOUL.md, MEMORY.md, Rules
			sections = append(sections, autoCard(cx,
				settingsSectionTitle("SOUL.md"),
				ui.Input{TestID: "bot-soul", Label: "SOUL.md", Multiline: true, Value: soul.Get, OnChange: soul.Set},
				settingsSectionTitle("MEMORY.md"),
				ui.Input{TestID: "bot-memory", Label: "MEMORY.md", Multiline: true, Value: memText.Get, OnChange: memText.Set},
				settingsSectionTitle(tr("Rules")),
				ui.Input{TestID: "bot-rules", Label: tr("Rules"), Multiline: true, Value: rulesText.Get, OnChange: rulesText.Set},
				autoRow(
					ui.Button{TestID: "bot-files-save", Text: tr("Save"), Variant: ui.ButtonPrimary, Disabled: busy.Get, OnPress: func() {
						s := soul.Get()
						m := memText.Get()
						var rules []string
						for _, line := range strings.Split(rulesText.Get(), "\n") {
							if line = strings.TrimSpace(line); line != "" {
								rules = append(rules, line)
							}
						}
						runDetailOp(func() (bot.Detail, string, error) {
							next, err := c.SaveBotFiles(bot.FilesUpdate{ID: b.ID, Soul: &s, Memory: &m, Rules: &rules})
							return next, tr("Saved"), err
						})
					}},
					core.Show{When: func() bool { return d.Bot.CanUndoMem }, Then: func(*core.Scope) core.Node {
						return settingsButton("bot-memory-undo", tr("Undo"), func() {
							runDetailOp(func() (bot.Detail, string, error) {
								next, err := c.UndoBotMemory(b.ID)
								return next, tr("Restored previous memory"), err
							})
						}, busy.Get)
					}},
				),
			))
			return autoColumn(sections...)
		}),
	)
}
