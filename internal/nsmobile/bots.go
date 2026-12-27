package nsmobile

import (
	"fmt"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"miya/internal/bot"
	"miya/internal/chat/model"
	"miya/internal/nswidgets"
)

func mobileSplitCSV(raw string) []string {
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func mobileBotStarters(mode, name string) []bot.Starter {
	prefix := strings.TrimSpace(name) + " · "
	switch mode {
	case "dev":
		return []bot.Starter{
			{Name: prefix + tr("Engineer"), Purpose: tr("Implement changes and verify them with targeted tests."), Avatar: "squircle:green"},
			{Name: prefix + tr("Reviewer"), Purpose: tr("Review changes for regressions, edge cases and missing tests."), Avatar: "shield:violet"},
		}
	case "writing":
		return []bot.Starter{
			{Name: prefix + tr("Writer"), Purpose: tr("Draft clear content for the intended audience."), Avatar: "cloud:magenta"},
			{Name: prefix + tr("Editor"), Purpose: tr("Check facts, structure and tone before publication."), Avatar: "gem:orange"},
		}
	}
	return nil
}

func (m *App) botsSheet(cx *core.Scope) core.Node {
	mode := core.NewSignal(cx, "") // "", "create", "detail"
	selectedID := core.NewSignal(cx, "")
	query := core.NewSignal(cx, "")

	return core.Dynamic(func(cx *core.Scope) core.Node {
		m.revision.Get()
		if !m.Connected {
			return m.groupedPage(cx, m.group(cx, tr("Bots"), nil, gRow{Label: tr("Not connected to desktop")}))
		}
		if !m.State.BotsSupported {
			return m.groupedPage(cx, m.group(cx, tr("Bots"), nil, gRow{Label: tr("No Bots yet.")}))
		}
		switch mode.Get() {
		case "create":
			return m.mobileBotCreateView(cx, func() { mode.Set("") })
		case "detail":
			return m.mobileBotDetailView(cx, selectedID.Get(), func() { mode.Set("") })
		}
		var sections []core.Node
		sections = append(sections,
			row(
				base.Input{
					TestID:      "mobile-bot-search",
					Label:       tr("Search Bots"),
					Placeholder: tr("Search Bots"),
					Value:       query.Get,
					OnChange:    query.Set,
					Style:       core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(44), Padding: core.Symmetric(8, 12), FontSize: 15, CornerRadius: 10, Background: nswidgets.ColorsOf(cx).Bubble(), Color: nswidgets.ColorsOf(cx).Ink()},
				},
				m.button("mobile-bot-new", tr("New Bot"), live(m, func() bool { return m.Bots.Saving }), func() { mode.Set("create") }),
			),
		)
		if m.Bots.Err != "" {
			sections = append(sections, core.Text{Content: m.Bots.Err, StyleFunc: func() core.Style { return core.Style{FontSize: 13, Color: nswidgets.ColorsOf(cx).Danger()} }})
		}
		if m.Bots.Note != "" {
			sections = append(sections, core.Text{Content: m.Bots.Note, StyleFunc: func() core.Style { return core.Style{FontSize: 13, Color: nswidgets.ColorsOf(cx).Muted()} }})
		}
		if len(m.State.Bots) == 0 {
			sections = append(sections, m.group(cx, tr("Bots"), nil, gRow{Label: tr("No Bots yet.")}))
			return m.groupedPage(cx, sections...)
		}
		needle := strings.ToLower(strings.TrimSpace(query.Get()))
		var rows []gRow
		for _, b := range m.State.Bots {
			b := b
			if needle != "" && !strings.Contains(strings.ToLower(b.Name+" "+b.Purpose+" "+b.Folder), needle) {
				continue
			}
			parts := []string{model.AgentName(b.Agent)}
			if len(b.Members) > 0 {
				parts = append(parts, fmt.Sprintf("%s (%d)", tr("Group chat"), len(b.Members)))
			}
			if b.Paused {
				parts = append(parts, tr("Paused"))
			}
			if b.LookAroundOn {
				parts = append(parts, tr("Look around"))
			}
			if b.Purpose != "" {
				parts = append(parts, b.Purpose)
			}
			rows = append(rows, gRow{
				ID:      "mobile-bot-" + b.ID,
				Label:   b.Name,
				Detail:  strings.Join(parts, " · "),
				Leading: nswidgets.BotAvatar(cx, b, 28),
				Chevron: true,
				Press: m.act(func() {
					if threads := m.State.BotThreads[b.HomePath]; len(threads) > 0 {
						m.OpenThread(threads[0])
					} else if strings.TrimSpace(b.HomePath) != "" {
						m.StartConversation(b.HomePath, b.Agent)
					}
					m.pages.Open("")
				}),
			})
			rows = append(rows, gRow{
				ID:     "mobile-bot-manage-" + b.ID,
				Label:  tr("Bot profile") + " · " + b.Name,
				Icon:   "settings",
				Action: true,
				Press: func() {
					selectedID.Set(b.ID)
					m.LoadBotDetail(b.ID)
					mode.Set("detail")
				},
			})
		}
		if len(rows) == 0 {
			sections = append(sections, m.group(cx, tr("Bots"), nil, gRow{Label: tr("No Bots yet.")}))
		} else {
			sections = append(sections, m.group(cx, tr("Bots"), nil, rows...))
		}
		return m.groupedPage(cx, sections...)
	})
}

func (m *App) mobileBotCreateView(cx *core.Scope, back func()) core.Node {
	colors := nswidgets.ColorsOf(cx)
	name := core.NewSignal(cx, "")
	purpose := core.NewSignal(cx, "")
	avatar := core.NewSignal(cx, "")
	agent := core.NewSignal(cx, m.Agent())
	policy := core.NewSignal(cx, "")
	groupMode := core.NewSignal(cx, "")
	members := core.NewSignalFunc[[]string](cx, nil, slices.Equal)

	var tplButtons []core.Node
	for _, tpl := range nswidgets.BotRoleTemplates() {
		tpl := tpl
		tplButtons = append(tplButtons, m.button("mbot-tpl-"+tpl.ID, tpl.Name, nil, func() {
			groupMode.Set("")
			name.Set(tpl.Name)
			purpose.Set(tpl.Purpose)
			avatar.Set(tpl.Avatar)
		}))
	}

	return m.groupedPage(cx,
		row(m.button("mbot-create-back", tr("Back"), nil, back), core.Text{Content: tr("New Bot"), Style: core.Style{FontSize: 18, FontWeight: 600}}),
		core.View{Style: core.Style{Gap: 6}, Children: []core.Node{
			core.Text{Content: tr("Templates"), StyleFunc: func() core.Style { return core.Style{FontSize: 13, Color: colors.Muted()} }},
			row(tplButtons...),
		}},
		m.group(cx, tr("Type"), nil,
			gRow{ID: "mbot-type-personal", Label: tr("Personal assistant"), Checked: func() bool { return groupMode.Get() == "" }, Press: func() { groupMode.Set("") }},
			gRow{ID: "mbot-type-group", Label: tr("Group chat"), Checked: func() bool { return groupMode.Get() == "custom" }, Press: func() { groupMode.Set("custom") }},
			gRow{ID: "mbot-type-dev", Label: tr("Development team"), Checked: func() bool { return groupMode.Get() == "dev" }, Press: func() {
				groupMode.Set("dev")
				if strings.TrimSpace(name.GetUntracked()) == "" {
					name.Set(tr("Development team"))
				}
			}},
			gRow{ID: "mbot-type-writing", Label: tr("Writing team"), Checked: func() bool { return groupMode.Get() == "writing" }, Press: func() {
				groupMode.Set("writing")
				if strings.TrimSpace(name.GetUntracked()) == "" {
					name.Set(tr("Writing team"))
				}
			}},
		),
		core.Dynamic(func(cx *core.Scope) core.Node {
			if groupMode.Get() != "custom" {
				return core.Group(nil)
			}
			cur := members.Get()
			var memberRows []gRow
			for _, candidate := range m.State.Bots {
				c := candidate
				if len(c.Members) > 0 {
					continue
				}
				selected := slices.Contains(cur, c.ID)
				memberRows = append(memberRows, gRow{
					ID:      "mbot-member-" + c.ID,
					Label:   c.Name,
					Checked: func() bool { return selected },
					Press: func() {
						next := slices.Clone(members.GetUntracked())
						if slices.Contains(next, c.ID) {
							next = slices.DeleteFunc(next, func(v string) bool { return v == c.ID })
						} else {
							next = append(next, c.ID)
						}
						members.Set(next)
					},
				})
			}
			if len(memberRows) == 0 {
				return core.Text{Content: tr("Create an assistant first or choose a team template."), StyleFunc: func() core.Style { return core.Style{FontSize: 13, Color: colors.Muted()} }}
			}
			return m.group(cx, tr("Group members"), nil, memberRows...)
		}),
		groupedSection(cx, tr("Name"), nil, base.Input{
			TestID: "mbot-name", Label: tr("Name"), Placeholder: tr("Name"), Value: name.Get, OnChange: name.Set,
			Style: core.Style{MinHeight: core.Pt(48), Padding: core.Symmetric(10, 16), FontSize: 16},
		}),
		groupedSection(cx, tr("Instructions"), nil, base.Input{
			TestID: "mbot-purpose", Label: tr("Instructions"), Placeholder: tr("Instructions"), Multiline: true, Value: purpose.Get, OnChange: purpose.Set,
			Style: core.Style{MinHeight: core.Pt(80), Padding: core.Symmetric(10, 16), FontSize: 15},
		}),
		core.Dynamic(func(cx *core.Scope) core.Node {
			var agentRows []gRow
			for _, id := range model.Backends {
				id := id
				agentRows = append(agentRows, gRow{
					ID: "mbot-agent-" + id, Label: model.AgentName(id),
					Checked: func() bool { return agent.Get() == id },
					Press:   func() { agent.Set(id) },
				})
			}
			return m.group(cx, tr("Agent"), nil, agentRows...)
		}),
		ui.Button{
			TestID:  "mbot-create-submit",
			Text:    tr("Save"),
			Variant: ui.ButtonPrimary,
			Disabled: func() bool {
				return m.Bots.Saving || strings.TrimSpace(name.Get()) == "" || (groupMode.Get() == "custom" && len(members.Get()) == 0)
			},
			OnPress: m.act(func() {
				in := bot.CreateInput{
					Name:    strings.TrimSpace(name.Get()),
					Purpose: strings.TrimSpace(purpose.Get()),
					Avatar:  avatar.Get(),
					Agent:   agent.Get(),
					Policy:  policy.Get(),
				}
				switch groupMode.Get() {
				case "custom":
					in.Members = slices.Clone(members.Get())
				case "dev", "writing":
					in.Starters = mobileBotStarters(groupMode.Get(), in.Name)
				}
				m.CreateBot(in)
				back()
			}),
		},
	)
}

func (m *App) mobileBotDetailView(cx *core.Scope, botID string, back func()) core.Node {
	colors := nswidgets.ColorsOf(cx)
	tab := core.NewSignal(cx, 0) // 0=General/Routines, 1=Files, 2=Channels
	soul := core.NewSignal(cx, "")
	memText := core.NewSignal(cx, "")
	rulesText := core.NewSignal(cx, "")
	lookOn := core.NewSignal(cx, false)
	lookSched := core.NewSignal(cx, "")
	lookFocus := core.NewSignal(cx, "")
	syncedID := core.NewSignal(cx, "")
	confirmDel := core.NewSignal(cx, false)

	// Channel editor signals
	chanOpen := core.NewSignal(cx, false)
	chanID := core.NewSignal(cx, "")
	chanKind := core.NewSignal(cx, bot.ChannelKindTelegram)
	chanLabel := core.NewSignal(cx, "")
	chanBaseURL := core.NewSignal(cx, "")
	chanToken := core.NewSignal(cx, "")
	chanAppToken := core.NewSignal(cx, "")
	chanChats := core.NewSignal(cx, "")
	chanUsers := core.NewSignal(cx, "")

	return core.Dynamic(func(cx *core.Scope) core.Node {
		m.revision.Get()
		d := m.Bots.Detail
		if d == nil || d.Bot.ID != botID {
			if m.Bots.Loading {
				return m.groupedPage(cx, row(m.button("mbot-detail-back", tr("Back"), nil, back)), groupedState(cx, "settings", func() string { return tr("Loading…") }, func() bool { return true }, nil))
			}
			return m.groupedPage(cx, row(m.button("mbot-detail-back", tr("Back"), nil, back)), m.button("mbot-detail-reload", tr("Refresh"), nil, func() { m.LoadBotDetail(botID) }))
		}
		if syncedID.GetUntracked() != d.Bot.ID+fmt.Sprintf(":%d", d.Bot.Version) {
			syncedID.Set(d.Bot.ID + fmt.Sprintf(":%d", d.Bot.Version))
			soul.Set(d.Soul)
			memText.Set(d.Memory)
			rulesText.Set(strings.Join(d.Rules, "\n"))
			lookOn.Set(d.LookAround.Enabled)
			lookSched.Set(d.LookAround.Schedule)
			lookFocus.Set(d.LookAround.Focus)
		}

		header := row(
			m.button("mbot-detail-back", tr("Back"), nil, back),
			nswidgets.BotAvatar(cx, d.Bot, 28),
			core.Text{Content: d.Bot.Name, Style: core.Style{FontSize: 17, FontWeight: 600, FlexGrow: 1, MinWidth: core.Pt(0)}},
		)
		tabs := ui.Tabs[int]{
			TestID:   "mbot-detail-tabs",
			Equal:    true,
			Value:    tab.Get,
			OnChange: tab.Set,
			TabStyle: core.Style{Height: core.Pt(44)},
			Options: []ui.Option[int]{
				{Value: 0, Label: tr("Routines")},
				{Value: 1, Label: tr("Memory")},
				{Value: 2, Label: tr("Channels")},
			},
		}
		sections := []core.Node{header, tabs}
		if m.Bots.Err != "" {
			sections = append(sections, core.Text{Content: m.Bots.Err, StyleFunc: func() core.Style { return core.Style{FontSize: 13, Color: colors.Danger()} }})
		}
		if m.Bots.Note != "" {
			sections = append(sections, core.Text{Content: m.Bots.Note, StyleFunc: func() core.Style { return core.Style{FontSize: 13, Color: colors.Muted()} }})
		}

		switch tab.Get() {
		case 0:
			sections = append(sections,
				m.group(cx, tr("Look around & automations"), nil,
					gRow{ID: "mbot-look-toggle", Label: tr("Scheduled Look around"), Checked: lookOn.Get, Press: func() { lookOn.Update(func(v bool) bool { return !v }) }},
				),
				groupedSection(cx, tr("Schedule (cron)"), nil, base.Input{
					TestID: "mbot-look-cron", Label: tr("Schedule (cron)"), Placeholder: bot.DefaultLookAroundCron, Value: lookSched.Get, OnChange: lookSched.Set,
					Style: core.Style{MinHeight: core.Pt(44), Padding: core.Symmetric(8, 14), FontSize: 15},
				}),
				groupedSection(cx, tr("Focus"), nil, base.Input{
					TestID: "mbot-look-focus", Label: tr("Focus"), Placeholder: tr("Optional: what to watch for"), Value: lookFocus.Get, OnChange: lookFocus.Set,
					Style: core.Style{MinHeight: core.Pt(44), Padding: core.Symmetric(8, 14), FontSize: 15},
				}),
				row(
					m.button("mbot-look-save", tr("Save"), live(m, func() bool { return m.Bots.Saving }), func() {
						sched, focus := lookSched.Get(), lookFocus.Get()
						m.ConfigureBotLookAround(bot.LookAroundUpdate{ID: d.Bot.ID, Enabled: lookOn.Get(), Schedule: &sched, Focus: &focus})
					}),
					m.button("mbot-look-now", tr("Look now"), live(m, func() bool { return m.Bots.Saving || d.Bot.Paused }), func() { m.RunBotLookAroundNow(d.Bot.ID) }),
					m.button("mbot-tidy", tr("Tidy memory"), live(m, func() bool { return m.Bots.Saving }), func() { m.TidyBotMemory(d.Bot.ID) }),
				),
				m.group(cx, "", nil,
					gRow{ID: "mbot-reset", Label: tr("New conversation"), Action: true, Press: func() { m.ResetBotChat(d.Bot.ID) }},
					gRow{ID: "mbot-pause", Label: tr("Paused"), Checked: func() bool { return d.Bot.Paused }, Press: func() {
						next := !d.Bot.Paused
						m.UpdateBot(bot.UpdateInput{ID: d.Bot.ID, Version: d.Bot.Version, Paused: &next})
					}},
				),
			)
			if !d.Bot.Builtin {
				if confirmDel.Get() {
					sections = append(sections, row(
						m.button("mbot-del-cancel", tr("Cancel"), nil, func() { confirmDel.Set(false) }),
						m.button("mbot-del-confirm", tr("Confirm deletion"), nil, func() {
							confirmDel.Set(false)
							m.DeleteBot(d.Bot.ID, false)
							back()
						}),
					))
				} else {
					sections = append(sections, m.group(cx, "", nil, gRow{ID: "mbot-del", Label: tr("Delete"), Destructive: true, Press: func() { confirmDel.Set(true) }}))
				}
			}
		case 1:
			sections = append(sections,
				groupedSection(cx, "SOUL.md", nil, base.Input{
					TestID: "mbot-soul", Label: "SOUL.md", Multiline: true, Value: soul.Get, OnChange: soul.Set,
					Style: core.Style{MinHeight: core.Pt(100), Padding: core.Symmetric(10, 14), FontSize: 14},
				}),
				groupedSection(cx, "MEMORY.md", nil, base.Input{
					TestID: "mbot-memory", Label: "MEMORY.md", Multiline: true, Value: memText.Get, OnChange: memText.Set,
					Style: core.Style{MinHeight: core.Pt(100), Padding: core.Symmetric(10, 14), FontSize: 14},
				}),
				groupedSection(cx, tr("Rules"), nil, base.Input{
					TestID: "mbot-rules", Label: tr("Rules"), Multiline: true, Value: rulesText.Get, OnChange: rulesText.Set,
					Style: core.Style{MinHeight: core.Pt(72), Padding: core.Symmetric(10, 14), FontSize: 14},
				}),
				row(
					m.button("mbot-files-save", tr("Save"), live(m, func() bool { return m.Bots.Saving }), func() {
						s, mem := soul.Get(), memText.Get()
						var rules []string
						for _, l := range strings.Split(rulesText.Get(), "\n") {
							if l = strings.TrimSpace(l); l != "" {
								rules = append(rules, l)
							}
						}
						m.SaveBotFiles(bot.FilesUpdate{ID: d.Bot.ID, Soul: &s, Memory: &mem, Rules: &rules})
					}),
					core.Show{When: func() bool { return d.Bot.CanUndoMem }, Then: func(*core.Scope) core.Node {
						return m.button("mbot-mem-undo", tr("Undo"), live(m, func() bool { return m.Bots.Saving }), func() { m.UndoBotMemory(d.Bot.ID) })
					}},
				),
			)
		case 2:
			sections = append(sections, m.button("mbot-add-chan", tr("Add channel"), nil, func() {
				chanID.Set("")
				chanKind.Set(bot.ChannelKindTelegram)
				chanLabel.Set("")
				chanBaseURL.Set("")
				chanToken.Set("")
				chanAppToken.Set("")
				chanChats.Set("")
				chanUsers.Set("")
				chanOpen.Set(true)
			}))
			if len(d.Channels) == 0 {
				sections = append(sections, groupedState(cx, "message-circle", func() string { return tr("No external channels configured") }, nil, nil))
			} else {
				var cRows []gRow
				for _, ch := range d.Channels {
					ch := ch
					title := ch.Label
					if title == "" {
						title = ch.Kind
					}
					cRows = append(cRows,
						gRow{ID: "mbot-ch-" + ch.ID, Label: title, Detail: ch.State, Press: func() {
							chanID.Set(ch.ID)
							chanKind.Set(ch.Kind)
							chanLabel.Set(ch.Label)
							chanBaseURL.Set(ch.BaseURL)
							chanToken.Set("")
							chanAppToken.Set("")
							chanChats.Set(strings.Join(ch.WatchChatLabels(), ", "))
							chanUsers.Set(strings.Join(ch.AllowedUsers, ", "))
							chanOpen.Set(true)
						}},
						gRow{ID: "mbot-ch-del-" + ch.ID, Label: tr("Remove") + " · " + title, Destructive: true, Press: func() {
							m.DeleteBotChannel(d.Bot.ID, ch.ID)
						}},
					)
				}
				sections = append(sections, m.group(cx, tr("External channels"), nil, cRows...))
			}
			if chanOpen.Get() {
				sections = append(sections,
					m.group(cx, tr("Platform"), nil,
						gRow{ID: "mbot-ck-tg", Label: "Telegram", Checked: func() bool { return chanKind.Get() == bot.ChannelKindTelegram }, Press: func() { chanKind.Set(bot.ChannelKindTelegram) }},
						gRow{ID: "mbot-ck-sl", Label: "Slack", Checked: func() bool { return chanKind.Get() == bot.ChannelKindSlack }, Press: func() { chanKind.Set(bot.ChannelKindSlack) }},
						gRow{ID: "mbot-ck-wx", Label: "WeChat (Webot)", Checked: func() bool { return chanKind.Get() == bot.ChannelKindWebot }, Press: func() {
							chanKind.Set(bot.ChannelKindWebot)
							if chanBaseURL.GetUntracked() == "" {
								chanBaseURL.Set(bot.DefaultWebotURL)
							}
						}},
					),
					groupedSection(cx, tr("Label"), nil, base.Input{TestID: "mbot-ch-label", Label: tr("Label"), Value: chanLabel.Get, OnChange: chanLabel.Set, Style: core.Style{MinHeight: core.Pt(44), Padding: core.Symmetric(8, 14), FontSize: 15}}),
					groupedSection(cx, tr("Bot token"), nil, base.Input{TestID: "mbot-ch-token", Label: tr("Bot token"), Masked: true, Value: chanToken.Get, OnChange: chanToken.Set, Style: core.Style{MinHeight: core.Pt(44), Padding: core.Symmetric(8, 14), FontSize: 15}}),
					core.Show{When: func() bool { return chanKind.Get() == bot.ChannelKindSlack }, Then: func(*core.Scope) core.Node {
						return groupedSection(cx, tr("Slack app-level token"), nil, base.Input{TestID: "mbot-ch-apptoken", Label: tr("Slack app-level token"), Masked: true, Value: chanAppToken.Get, OnChange: chanAppToken.Set, Style: core.Style{MinHeight: core.Pt(44), Padding: core.Symmetric(8, 14), FontSize: 15}})
					}},
					core.Show{When: func() bool { return chanKind.Get() == bot.ChannelKindWebot }, Then: func(*core.Scope) core.Node {
						return groupedSection(cx, tr("Webot API URL"), nil, base.Input{TestID: "mbot-ch-url", Label: tr("Webot API URL"), Value: chanBaseURL.Get, OnChange: chanBaseURL.Set, Style: core.Style{MinHeight: core.Pt(44), Padding: core.Symmetric(8, 14), FontSize: 15}})
					}},
					groupedSection(cx, tr("Watch chats"), nil, base.Input{TestID: "mbot-ch-chats", Label: tr("Watch chats"), Value: chanChats.Get, OnChange: chanChats.Set, Style: core.Style{MinHeight: core.Pt(44), Padding: core.Symmetric(8, 14), FontSize: 15}}),
					groupedSection(cx, tr("Who can ask"), nil, base.Input{TestID: "mbot-ch-users", Label: tr("Who can ask"), Value: chanUsers.Get, OnChange: chanUsers.Set, Style: core.Style{MinHeight: core.Pt(44), Padding: core.Symmetric(8, 14), FontSize: 15}}),
					row(
						m.button("mbot-ch-cancel", tr("Cancel"), nil, func() { chanOpen.Set(false) }),
						m.button("mbot-ch-save", tr("Save channel"), live(m, func() bool { return m.Bots.Saving }), func() {
							m.SaveBotChannel(bot.ChannelSaveInput{
								BotID:        d.Bot.ID,
								ChannelID:    chanID.Get(),
								Kind:         chanKind.Get(),
								Label:        strings.TrimSpace(chanLabel.Get()),
								BaseURL:      strings.TrimSpace(chanBaseURL.Get()),
								Enabled:      true,
								SessionMode:  bot.SessionModeAuto,
								AllowedChats: mobileSplitCSV(chanChats.Get()),
								AllowedUsers: mobileSplitCSV(chanUsers.Get()),
								BotToken:     strings.TrimSpace(chanToken.Get()),
								AppToken:     strings.TrimSpace(chanAppToken.Get()),
							})
							chanOpen.Set(false)
						}),
					),
				)
			}
		}
		return m.groupedPage(cx, sections...)
	})
}
