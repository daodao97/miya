package nsui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"golang.org/x/text/language"
	"golang.org/x/text/language/display"

	agentmeta "miya/internal/agent/catalog"
	"miya/internal/textutil"
	"miya/internal/translate"
)

func translationTargetLabel(tag string) string {
	if parsed, err := language.Parse(tag); err == nil {
		if name := display.Self.Name(parsed); name != "" {
			return name
		}
	}
	return tag
}

func translationAgentLabel(agent string) string {
	if agent == "" {
		return tr("Conversation's agent")
	}
	return agentmeta.For(agent).Name
}

func translationSettingsGroup(cx *core.Scope, c Host) ui.SettingsGroup {
	current := Live(func() translate.Settings {
		return c.State().Translation.Normalize()
	})
	update := func(fn func(*translate.Settings)) {
		s := c.State().Translation.Normalize()
		fn(&s)
		c.SetTranslationSettings(s.Normalize())
	}
	return ui.SettingsGroup{
		ID:    "translation",
		Title: tr("Reply translation"),
		Items: []ui.SettingsItem{{
			ID: "translation-body",
			Content: core.Dynamic(func(cx *core.Scope) core.Node {
				s := current()
				on := !s.Off
				rows := []core.Node{
					ui.FormRow{
						Title: tr("Translate replies"),
						Control: settingsToggle("translation-enabled", tr("Translate replies"), func() bool { return on }, func(v bool) {
							update(func(cfg *translate.Settings) { cfg.Off = !v })
						}, nil),
					},
				}
				if on {
					targetOpts := make([]ui.Option[string], len(translate.Targets))
					for i, t := range translate.Targets {
						targetOpts[i] = ui.Option[string]{Value: t.Tag, Label: translationTargetLabel(t.Tag)}
					}
					agentIDs := append([]string{""}, agentmeta.IDs()...)
					agentOpts := make([]ui.Option[string], len(agentIDs))
					for i, a := range agentIDs {
						agentOpts[i] = ui.Option[string]{Value: a, Label: translationAgentLabel(a)}
					}
					rows = append(rows,
						ui.FormRow{
							Title:  tr("Translate automatically"),
							Detail: tr("Translates replies in another language as they show, without a click."),
							Control: settingsToggle("translation-auto", tr("Translate automatically"), func() bool { return s.Auto }, func(v bool) {
								update(func(cfg *translate.Settings) { cfg.Auto = v })
							}, nil),
						},
						ui.FormRow{
							Title: tr("Translate into"),
							Control: settingsSelect{
								TestID:  "translation-target",
								Label:   tr("Translate into"),
								Options: targetOpts,
								Value:   func() string { return translate.TargetFor(s.Target).Tag },
								OnChange: func(v string) {
									update(func(cfg *translate.Settings) { cfg.Target = v })
								},
							},
						},
						ui.FormRow{
							Title: tr("Translating agent"),
							Control: settingsSelect{
								TestID:  "translation-agent",
								Label:   tr("Translating agent"),
								Options: agentOpts,
								Value:   func() string { return s.Agent },
								OnChange: func(v string) {
									update(func(cfg *translate.Settings) {
										if v != cfg.Agent {
											cfg.Agent, cfg.ProfileID, cfg.Model = v, "", ""
										}
									})
								},
							},
						},
					)
					if s.Agent != "" {
						var pOpts []ui.Option[string]
						for _, pv := range Live(c.ProfileViews)() {
							if pv.Agent == s.Agent && !pv.Archived && pv.Enabled && pv.Usable {
								pOpts = append(pOpts, ui.Option[string]{Value: pv.ID, Label: textutil.FirstNonEmpty(pv.Name, pv.ID)})
							}
						}
						if len(pOpts) > 1 || s.ProfileID != "" {
							full := append([]ui.Option[string]{{Value: "", Label: tr("Default profile")}}, pOpts...)
							seen := false
							for _, o := range full {
								if o.Value == s.ProfileID {
									seen = true
								}
							}
							if !seen && s.ProfileID != "" {
								full = append(full, ui.Option[string]{Value: s.ProfileID, Label: s.ProfileID})
							}
							rows = append(rows, ui.FormRow{
								Title: tr("Translating profile"),
								Control: settingsSelect{
									TestID:  "translation-profile",
									Label:   tr("Translating profile"),
									Options: full,
									Value:   func() string { return s.ProfileID },
									OnChange: func(v string) {
										update(func(cfg *translate.Settings) { cfg.ProfileID = v })
									},
								},
							})
						}
						mOpts := []ui.Option[string]{{Value: "", Label: tr("Default model")}}
						seenModel := s.Model == ""
						for _, opt := range c.AgentModels(s.Agent) {
							if opt.Value == "" {
								continue
							}
							if opt.Value == s.Model {
								seenModel = true
							}
							mOpts = append(mOpts, ui.Option[string]{Value: opt.Value, Label: textutil.FirstNonEmpty(opt.Label, opt.Value)})
						}
						if !seenModel {
							mOpts = append(mOpts, ui.Option[string]{Value: s.Model, Label: s.Model})
						}
						rows = append(rows, ui.FormRow{
							Title: tr("Translating model"),
							Control: settingsSelect{
								TestID:  "translation-model",
								Label:   tr("Translating model"),
								Options: mOpts,
								Value:   func() string { return s.Model },
								OnChange: func(v string) {
									update(func(cfg *translate.Settings) { cfg.Model = v })
								},
							},
						})
					}
				}
				return settingsColumn(
					ui.FormSection{Children: rows},
					settingsText(cx, func() string {
						return tr("Replies in another language get a translate button. The agent translates them on your computer, using its quota. These settings are your computer's, shared by its windows and phones.")
					}),
				)
			}),
		}},
	}
}
