package nsui

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"miya/internal/bot"
	"miya/internal/chat/model"
	"miya/internal/nswidgets"
)

func botsPage(cx *core.Scope, c Host, showChat func(), showAutomations func(automationShortcut)) core.Node {
	editing := core.NewSignal[*bot.View](cx, nil)
	profile := core.NewSignal(cx, "")
	query := core.NewSignal(cx, "")
	pending := core.NewSignal(cx, false)
	message := core.NewSignal(cx, "")
	bots := core.NewMemoFunc(cx, Live(c.BotViews), func(a, b []bot.View) bool { return reflect.DeepEqual(a, b) })
	runOp := func(fn func() error, done func()) {
		if pending.Get() {
			return
		}
		pending.Set(true)
		message.Set("")
		finish := func(err error) {
			pending.Set(false)
			if err != nil {
				message.Set(err.Error())
				return
			}
			if done != nil {
				done()
			}
		}
		if c.State().Remote == nil {
			finish(fn())
			return
		}
		go func() {
			err := fn()
			cx.Post(func() { finish(err) })
		}()
	}
	talk := func(b bot.View, fresh bool) {
		runOp(func() error { return c.OpenBot(b.ID, fresh) }, showChat)
	}
	colors := nswidgets.ColorsOf(cx)
	return core.Scroll{TestID: "bots-page", Style: ui.FillRest, Children: []core.Node{
		core.View{Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(920), AlignSelf: core.AlignCenter, Padding: core.All(24), Gap: 16}, Children: []core.Node{
			autoRow(autoHeading(tr("Bots")), autoButton("bot-new", "New Bot", func() {
				editing.Set(&bot.View{Agent: c.CurrentAgent()})
			})),
			core.Show{When: func() bool { return editing.Get() == nil && profile.Get() == "" }, Then: func(*core.Scope) core.Node {
				return ui.Input{TestID: "bot-search", Label: tr("Search Bots"), Placeholder: tr("Search Bots"), Value: query.Get, OnChange: query.Set}
			}},
			core.Text{TestID: "bots-error", ContentFunc: message.Get, StyleFunc: func() core.Style { return core.Style{Color: colors.Danger()} }},
			core.Dynamic(func(cx *core.Scope) core.Node {
				items := bots.Get()
				if draft := editing.Get(); draft != nil {
					return botForm(cx, c, *draft, items, pending.Get, func(in bot.CreateInput, upd *bot.UpdateInput) {
						runOp(func() error {
							if upd != nil {
								_, err := c.UpdateBot(*upd)
								return err
							}
							_, err := c.CreateBot(in)
							return err
						}, func() { editing.Set(nil) })
					}, func() { editing.Set(nil) })
				}
				if id := profile.Get(); id != "" {
					for _, b := range items {
						if b.ID == id {
							return botProfile(cx, c, b, func() { profile.Set("") }, showChat, showAutomations)
						}
					}
				}
				var nodes []core.Node
				if inbox := botsWorkInbox(cx, c, items, showChat); inbox != nil {
					nodes = append(nodes, inbox)
				}
				wanted := strings.ToLower(strings.TrimSpace(query.Get()))
				for _, b := range items {
					b := b
					if wanted != "" && !strings.Contains(strings.ToLower(b.Name+" "+b.Purpose+" "+b.Folder), wanted) {
						continue
					}
					meta := []string{model.AgentName(b.Agent)}
					if b.Model != "" {
						meta = append(meta, b.Model)
					}
					if len(b.Members) > 0 {
						meta = append(meta, fmt.Sprintf("%s (%d)", tr("Group chat"), len(b.Members)))
					}
					if b.Paused {
						meta = append(meta, tr("Paused"))
					}
					if b.LookAroundOn {
						meta = append(meta, tr("Look around"))
					}
					if b.EnabledChannels > 0 {
						meta = append(meta, fmt.Sprintf("%d %s", b.EnabledChannels, tr("Channels")))
					}
					row := []core.Node{
						autoRow(nswidgets.BotAvatar(cx, b, 30), autoHeading(b.Name)),
						autoMuted(cx, strings.Join(meta, " · ")),
					}
					if b.Purpose != "" {
						row = append(row, autoText(b.Purpose))
					}
					confirm := core.NewSignal(cx, "")
					actions := []core.Node{
						autoButton("bot-open-"+b.ID, "Open conversation", func() { talk(b, false) }),
						autoButton("bot-profile-"+b.ID, "Bot profile", func() { profile.Set(b.ID) }),
						autoButton("bot-edit-"+b.ID, "Edit", func() { copyView := b; editing.Set(&copyView) }),
						autoButton("bot-reset-"+b.ID, "New conversation", func() { confirm.Set("reset") }),
					}
					if !b.Builtin {
						actions = append(actions, autoButton("bot-delete-"+b.ID, "Delete", func() { confirm.Set("delete") }))
					}
					row = append(row, autoRow(actions...))
					row = append(row, core.Dynamic(func(cx *core.Scope) core.Node {
						switch confirm.Get() {
						case "reset":
							return autoRow(autoMuted(cx, tr("Start a fresh conversation? Previous conversations stay in the sidebar.")),
								autoButton("bot-reset-confirm-"+b.ID, "Start fresh", func() {
									confirm.Set("")
									runOp(func() error { return c.ResetBotChat(b.ID) }, nil)
								}),
								autoButton("bot-reset-cancel-"+b.ID, "Cancel", func() { confirm.Set("") }))
						case "delete":
							return autoRow(autoMuted(cx, tr("Delete this Bot?")),
								autoButton("bot-delete-confirm-"+b.ID, "Confirm deletion", func() {
									confirm.Set("")
									runOp(func() error { return c.DeleteBot(b.ID, false) }, nil)
								}),
								autoButton("bot-delete-cancel-"+b.ID, "Cancel", func() { confirm.Set("") }))
						}
						return nil
					}))
					nodes = append(nodes, autoCard(cx, row...))
				}
				if len(nodes) == 0 {
					return autoCard(cx, autoMuted(cx, tr("No Bots yet.")))
				}
				return autoColumn(nodes...)
			}),
		}},
	}}
}

func botsWorkInbox(cx *core.Scope, c Host, bots []bot.View, showChat func()) core.Node {
	colors := nswidgets.ColorsOf(cx)
	waiting := Live(c.WaitingThreads)()
	st := c.State()
	var rows []core.Node
	for _, b := range bots {
		b := b
		threads := st.ProjectCache[b.HomePath]
		if b.HomePath == st.Cwd && st.Threads != nil {
			threads = st.Threads()
		}
		for _, t := range threads {
			t := t
			if !waiting.Has(t) && !c.DesktopThreadUnread(t) {
				continue
			}
			badge := tr("Unread")
			if waiting.Has(t) {
				badge = tr("Waiting for you")
			}
			var actionButtons []core.Node
			actionButtons = append(actionButtons, settingsButton("inbox-open-"+fmt.Sprintf("%d", t.ID), tr("Open chat"), func() {
				c.SelectThread(t)
				showChat()
			}, nil))
			if ver := c.WaitingVersion(t); ver > 0 {
				actionButtons = append(actionButtons, settingsButton("inbox-dismiss-"+fmt.Sprintf("%d", t.ID), tr("Clear waiting status"), func() {
					c.DismissWaiting(t, ver)
				}, nil))
			}
			rows = append(rows, core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10},
				Children: []core.Node{
					nswidgets.BotAvatar(cx, b, 24),
					core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 2}, Children: []core.Node{
						core.Text{Content: b.Name + " · " + threadTitle(t), MaxLines: 1, Style: core.Style{FontSize: 13, FontWeight: ui.Semibold}},
						core.Text{Content: badge, StyleFunc: func() core.Style { return core.Style{FontSize: 11, Color: colors.WarnInk()} }},
					}},
					settingsActions(actionButtons...),
				},
			})
		}
	}
	if len(rows) == 0 {
		return nil
	}
	return autoCard(cx, append([]core.Node{settingsSectionTitle(tr("Needs you"))}, rows...)...)
}

func botGroupStarters(mode, name string) []bot.Starter {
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

func botForm(cx *core.Scope, c Host, b bot.View, allBots []bot.View, busy func() bool, save func(bot.CreateInput, *bot.UpdateInput), cancel func()) core.Node {
	name := core.NewSignal(cx, b.Name)
	purpose := core.NewSignal(cx, b.Purpose)
	avatar := core.NewSignal(cx, b.Avatar)
	agent := core.NewSignal(cx, b.Agent)
	profileID := core.NewSignal(cx, b.ProfileID)
	modelID := core.NewSignal(cx, b.Model)
	effort := core.NewSignal(cx, b.Effort)
	policy := core.NewSignal(cx, b.Policy)
	paused := core.NewSignal(cx, b.Paused)
	memoryTidy := core.NewSignal(cx, b.MemoryTidyOn)
	groupMode := core.NewSignal(cx, "")
	members := core.NewSignalFunc(cx, append([]string(nil), b.Members...), slices.Equal)
	if agent.Get() == "" {
		agent.Set(c.CurrentAgent())
	}
	var agents []ui.Option[string]
	for _, id := range model.Backends {
		agents = append(agents, ui.Option[string]{Value: id, Label: model.AgentName(id)})
	}
	policies := []ui.Option[string]{
		{Value: "", Label: tr("Default")},
		{Value: "on-request", Label: tr("Ask when needed")},
		{Value: "on-failure", Label: tr("Automatic approval")},
		{Value: "never", Label: tr("Full access")},
	}
	toggleMember := func(id string, on bool) {
		cur := slices.Clone(members.GetUntracked())
		if on {
			if !slices.Contains(cur, id) {
				cur = append(cur, id)
			}
		} else {
			cur = slices.DeleteFunc(cur, func(v string) bool { return v == id })
		}
		members.Set(cur)
	}
	return autoCard(cx,
		core.Dynamic(func(cx *core.Scope) core.Node {
			curAgent := agent.Get()
			curProfile := profileID.Get()
			curMode := groupMode.Get()
			var fields []core.Node

			if b.ID == "" {
				// Quick specialist templates & personal/group chat selector
				var tplButtons []core.Node
				for _, tpl := range nswidgets.BotRoleTemplates() {
					tpl := tpl
					tplButtons = append(tplButtons, settingsButton("bot-tpl-"+tpl.ID, tpl.Name, func() {
						groupMode.Set("")
						name.Set(tpl.Name)
						purpose.Set(tpl.Purpose)
						avatar.Set(tpl.Avatar)
					}, busy))
				}
				fields = append(fields,
					ui.FormRow{
						Title: tr("Type"),
						Control: settingsSelect{
							TestID: "bot-group-mode",
							Label:  tr("Type"),
							Options: []ui.Option[string]{
								{Value: "", Label: tr("Personal assistant")},
								{Value: "custom", Label: tr("Group chat")},
								{Value: "dev", Label: tr("Development team")},
								{Value: "writing", Label: tr("Writing team")},
							},
							Value: groupMode.Get,
							OnChange: func(next string) {
								curName := name.GetUntracked()
								if curName == "" || curName == tr("Development team") || curName == tr("Writing team") {
									switch next {
									case "dev":
										name.Set(tr("Development team"))
									case "writing":
										name.Set(tr("Writing team"))
									default:
										name.Set("")
									}
								}
								groupMode.Set(next)
							},
						},
					},
					ui.FormRow{Title: tr("Templates"), Control: settingsActions(tplButtons...)},
				)
				if curMode == "custom" {
					var memberChecks []core.Node
					curMembers := members.Get()
					for _, candidate := range allBots {
						candidate := candidate
						if len(candidate.Members) > 0 {
							continue
						}
						memberChecks = append(memberChecks, ui.Checkbox{
							TestID:   "bot-member-" + candidate.ID,
							Label:    candidate.Name,
							Checked:  func() bool { return slices.Contains(curMembers, candidate.ID) },
							OnChange: func(on bool) { toggleMember(candidate.ID, on) },
						})
					}
					if len(memberChecks) == 0 {
						memberChecks = append(memberChecks, autoMuted(cx, tr("Create an assistant first or choose a team template.")))
					}
					fields = append(fields, ui.FormRow{
						Title:  tr("Group members"),
						Detail: tr("The group coordinator routes @mentions. Each member replies in a separate session."),
						Below:  settingsColumn(memberChecks...),
					})
				} else if curMode == "dev" || curMode == "writing" {
					var previews []core.Node
					for _, st := range botGroupStarters(curMode, name.Get()) {
						previews = append(previews, autoMuted(cx, st.Name+" — "+st.Purpose))
					}
					fields = append(fields, ui.FormRow{
						Title: tr("Also creates two assistants:"),
						Below: settingsColumn(previews...),
					})
				}
			}

			modelChoices, effortChoices := c.BotModelChoices(curAgent, curProfile)
			var modelControl core.Node
			if len(modelChoices) > 0 {
				mOpts := []ui.Option[string]{{Value: "", Label: tr("Default")}}
				seen := modelID.Get() == ""
				for _, m := range modelChoices {
					if m == "" {
						continue
					}
					if m == modelID.Get() {
						seen = true
					}
					mOpts = append(mOpts, ui.Option[string]{Value: m, Label: m})
				}
				if !seen {
					mOpts = append(mOpts, ui.Option[string]{Value: modelID.Get(), Label: modelID.Get()})
				}
				modelControl = settingsSelect{TestID: "bot-model", Label: tr("Model"), Options: mOpts, Value: modelID.Get, OnChange: modelID.Set}
			} else {
				modelControl = ui.Input{TestID: "bot-model", Label: tr("Model"), Placeholder: tr("Default"), Value: modelID.Get, OnChange: modelID.Set}
			}
			effOpts := []ui.Option[string]{{Value: "", Label: tr("Default effort")}}
			if len(effortChoices) == 0 {
				effortChoices = []string{"low", "medium", "high"}
			}
			for _, e := range effortChoices {
				if e != "" {
					effOpts = append(effOpts, ui.Option[string]{Value: e, Label: tr(e)})
				}
			}

			fields = append(fields,
				ui.FormRow{Title: tr("Name"), Control: ui.Input{TestID: "bot-name", Label: tr("Name"), Value: name.Get, OnChange: name.Set}},
				ui.FormRow{Title: tr("Agent"), Control: settingsSelect{TestID: "bot-agent", Label: tr("Agent"), Options: agents, Value: agent.Get, OnChange: func(next string) {
					agent.Set(next)
					profileID.Set("")
				}}},
				ui.FormRow{Title: tr("Model"), Control: modelControl},
				ui.FormRow{Title: tr("Effort"), Control: settingsSelect{TestID: "bot-effort", Label: tr("Effort"), Options: effOpts, Value: effort.Get, OnChange: effort.Set}},
				ui.FormRow{Title: tr("Permissions"), Control: settingsSelect{TestID: "bot-policy", Label: tr("Permissions"), Options: policies, Value: policy.Get, OnChange: policy.Set}},
			)
			if b.ID == "" {
				fields = append(fields, ui.FormRow{Title: tr("Instructions"), Control: ui.Input{TestID: "bot-note", Label: tr("Instructions"), Multiline: true, Value: purpose.Get, OnChange: purpose.Set}})
			} else {
				fields = append(fields,
					ui.FormRow{Title: tr("Paused"), Control: ui.Switch{TestID: "bot-paused", Label: tr("Paused"), Checked: paused.Get, OnChange: paused.Set}},
					ui.FormRow{Title: tr("Memory tidy"), Control: ui.Switch{TestID: "bot-memory-tidy", Label: tr("Memory tidy"), Checked: memoryTidy.Get, OnChange: memoryTidy.Set}},
				)
			}
			return ui.FormSection{Children: fields}
		}),
		autoRow(
			ui.Button{
				TestID:  "bot-save",
				Text:    tr("Save"),
				Variant: ui.ButtonPrimary,
				Disabled: func() bool {
					return busy() || (b.ID == "" && groupMode.Get() == "custom" && len(members.Get()) == 0)
				},
				OnPress: func() {
					trimmedName := strings.TrimSpace(name.Get())
					ag := agent.Get()
					mod := strings.TrimSpace(modelID.Get())
					eff := effort.Get()
					pol := policy.Get()
					if b.ID == "" {
						in := bot.CreateInput{
							Name:      trimmedName,
							Purpose:   strings.TrimSpace(purpose.Get()),
							Avatar:    avatar.Get(),
							Agent:     ag,
							ProfileID: profileID.Get(),
							Model:     mod,
							Effort:    eff,
							Policy:    pol,
						}
						switch groupMode.Get() {
						case "custom":
							in.Members = slices.Clone(members.Get())
						case "dev", "writing":
							in.Starters = botGroupStarters(groupMode.Get(), trimmedName)
						}
						save(in, nil)
						return
					}
					p := paused.Get()
					mt := memoryTidy.Get()
					save(bot.CreateInput{}, &bot.UpdateInput{
						ID:         b.ID,
						Version:    b.Version,
						Name:       &trimmedName,
						Agent:      &ag,
						Model:      &mod,
						Effort:     &eff,
						Policy:     &pol,
						Paused:     &p,
						MemoryTidy: &mt,
					})
				},
			},
			autoButton("bot-cancel", "Cancel", cancel),
		),
	)
}
