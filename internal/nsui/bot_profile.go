package nsui

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"miya/internal/bot"
	"miya/internal/nswidgets"
)

func botProfile(cx *core.Scope, c Host, b bot.View, back func(), showAutomations func(automationShortcut)) core.Node {
	detail := core.NewSignal[*bot.Detail](cx, nil)
	loadErr := core.NewSignal(cx, "")
	busy := core.NewSignal(cx, true)
	soul := core.NewSignal(cx, "")
	memText := core.NewSignal(cx, "")
	rulesText := core.NewSignal(cx, "")
	statusMsg := core.NewSignal(cx, "")

	applyDetail := func(d bot.Detail) {
		copyDetail := d
		detail.Set(&copyDetail)
		soul.Set(d.Soul)
		memText.Set(d.Memory)
		rulesText.Set(strings.Join(d.Rules, "\n"))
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

	colors := nswidgets.ColorsOf(cx)
	return autoColumn(
		settingsActions(autoButton("bot-profile-back", "Back", back), autoHeading(b.Name)),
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
			// Routines card
			lookOn := d.LookAround.Enabled
			lookDetail := strings.TrimSpace(d.LookAround.Schedule)
			if d.LookAround.Focus != "" {
				if lookDetail != "" {
					lookDetail += " · "
				}
				lookDetail += d.LookAround.Focus
			}
			sections = append(sections, autoCard(cx,
				settingsSectionTitle(tr("Routines")),
				ui.FormSection{Children: []core.Node{
					ui.FormRow{
						Title:  tr("Look around"),
						Detail: lookDetail,
						Control: ui.Switch{TestID: "bot-lookaround-toggle", Label: tr("Look around"), Checked: func() bool { return lookOn }, Disabled: busy.Get, OnChange: func(on bool) {
							sched := d.LookAround.Schedule
							focus := d.LookAround.Focus
							runDetailOp(func() (bot.Detail, string, error) {
								next, err := c.ConfigureBotLookAround(bot.LookAroundUpdate{ID: b.ID, Enabled: on, Schedule: &sched, Focus: &focus})
								return next, "", err
							})
						}},
					},
				}},
				autoRow(
					settingsButton("bot-lookaround-now", tr("Run now"), func() {
						runDetailOp(func() (bot.Detail, string, error) {
							if err := c.RunBotLookAroundNow(b.ID); err != nil {
								return bot.Detail{}, "", err
							}
							next, err := c.BotDetail(b.ID)
							return next, tr("Look around triggered"), err
						})
					}, busy.Get),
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
			// Channels summary
			if len(d.Channels) > 0 {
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
					rows = append(rows, ui.FormRow{Title: title, Detail: status, Control: settingsButton("bot-del-ch-"+ch.ID, tr("Delete"), func() {
						runDetailOp(func() (bot.Detail, string, error) {
							next, err := c.DeleteBotChannel(b.ID, ch.ID)
							return next, "", err
						})
					}, busy.Get)})
				}
				sections = append(sections, autoCard(cx, settingsSectionTitle(tr("Channels")), ui.FormSection{Children: rows}))
			}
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
