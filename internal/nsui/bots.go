package nsui

import (
	"fmt"
	"reflect"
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
				if draft := editing.Get(); draft != nil {
					return botForm(cx, c, *draft, pending.Get, func(in bot.CreateInput, upd *bot.UpdateInput) {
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
				items := bots.Get()
				if id := profile.Get(); id != "" {
					for _, b := range items {
						if b.ID == id {
							return botProfile(cx, c, b, func() { profile.Set("") }, showAutomations)
						}
					}
				}
				var nodes []core.Node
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
						autoRow(nswidgets.AgentIcon(b.Agent, 20), autoHeading(b.Name)),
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

func botForm(cx *core.Scope, c Host, b bot.View, busy func() bool, save func(bot.CreateInput, *bot.UpdateInput), cancel func()) core.Node {
	name := core.NewSignal(cx, b.Name)
	purpose := core.NewSignal(cx, b.Purpose)
	agent := core.NewSignal(cx, b.Agent)
	modelID := core.NewSignal(cx, b.Model)
	effort := core.NewSignal(cx, b.Effort)
	policy := core.NewSignal(cx, b.Policy)
	paused := core.NewSignal(cx, b.Paused)
	memoryTidy := core.NewSignal(cx, b.MemoryTidyOn)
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
	efforts := []ui.Option[string]{
		{Value: "", Label: tr("Default effort")},
		{Value: "low", Label: "Low"},
		{Value: "medium", Label: "Medium"},
		{Value: "high", Label: "High"},
	}
	fields := []core.Node{
		ui.FormRow{Title: tr("Name"), Control: ui.Input{TestID: "bot-name", Label: tr("Name"), Value: name.Get, OnChange: name.Set}},
		ui.FormRow{Title: tr("Agent"), Control: settingsSelect{TestID: "bot-agent", Label: tr("Agent"), Options: agents, Value: agent.Get, OnChange: agent.Set}},
		ui.FormRow{Title: tr("Model"), Control: ui.Input{TestID: "bot-model", Label: tr("Model"), Placeholder: tr("Default"), Value: modelID.Get, OnChange: modelID.Set}},
		ui.FormRow{Title: tr("Effort"), Control: settingsSelect{TestID: "bot-effort", Label: tr("Effort"), Options: efforts, Value: effort.Get, OnChange: effort.Set}},
		ui.FormRow{Title: tr("Permissions"), Control: settingsSelect{TestID: "bot-policy", Label: tr("Permissions"), Options: policies, Value: policy.Get, OnChange: policy.Set}},
	}
	if b.ID == "" {
		fields = append(fields, ui.FormRow{Title: tr("Instructions"), Control: ui.Input{TestID: "bot-note", Label: tr("Instructions"), Multiline: true, Value: purpose.Get, OnChange: purpose.Set}})
	} else {
		fields = append(fields,
			ui.FormRow{Title: tr("Paused"), Control: ui.Switch{TestID: "bot-paused", Label: tr("Paused"), Checked: paused.Get, OnChange: paused.Set}},
			ui.FormRow{Title: tr("Memory tidy"), Control: ui.Switch{TestID: "bot-memory-tidy", Label: tr("Memory tidy"), Checked: memoryTidy.Get, OnChange: memoryTidy.Set}},
		)
	}
	return autoCard(cx,
		ui.FormSection{Children: fields},
		autoRow(
			ui.Button{TestID: "bot-save", Text: tr("Save"), Variant: ui.ButtonPrimary, Disabled: busy, OnPress: func() {
				trimmedName := strings.TrimSpace(name.Get())
				ag := agent.Get()
				mod := strings.TrimSpace(modelID.Get())
				eff := effort.Get()
				pol := policy.Get()
				if b.ID == "" {
					save(bot.CreateInput{
						Name:    trimmedName,
						Purpose: strings.TrimSpace(purpose.Get()),
						Agent:   ag,
						Model:   mod,
						Effort:  eff,
						Policy:  pol,
					}, nil)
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
			}},
			autoButton("bot-cancel", "Cancel", cancel),
		),
	)
}
