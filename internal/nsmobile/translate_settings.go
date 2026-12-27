package nsmobile

import (
	"github.com/nsgo-dev/nsgo/core"
	"golang.org/x/text/language"
	"golang.org/x/text/language/display"

	agentmeta "miya/internal/agent/catalog"
	"miya/internal/textutil"
	"miya/internal/translate"
)

func mobileTranslationTargetName(tag string) string {
	if parsed, err := language.Parse(tag); err == nil {
		if name := display.Self.Name(parsed); name != "" {
			return name
		}
	}
	return tag
}

func mobileTranslationAgentName(agent string) string {
	if agent == "" {
		return tr("Conversation's agent")
	}
	return agentmeta.For(agent).Name
}

func (m *App) translationSettingValue() string {
	s := m.TranslationSettings()
	if s.Off {
		return tr("Off")
	}
	return mobileTranslationTargetName(translate.TargetFor(s.Target).Tag)
}

func (m *App) translationSettings(cx *core.Scope, route string) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		m.revision.Get()
		s := m.TranslationSettings()
		save := func(fn func(*translate.Settings)) {
			next := m.TranslationSettings()
			fn(&next)
			m.SaveTranslationSettings(next)
		}
		switch route {
		case "translation-target":
			var rows []gRow
			cur := translate.TargetFor(s.Target).Tag
			for _, t := range translate.Targets {
				tag := t.Tag
				rows = append(rows, gRow{
					ID:      "tr-target-" + tag,
					Label:   mobileTranslationTargetName(tag),
					Checked: func() bool { return cur == tag },
					Press: func() {
						save(func(cfg *translate.Settings) { cfg.Target = tag })
						m.pages.Pop()
					},
				})
			}
			return m.groupedPage(cx, m.group(cx, tr("Translate into"), nil, rows...))
		case "translation-agent":
			agents := append([]string{""}, agentmeta.IDs()...)
			var rows []gRow
			for _, a := range agents {
				ag := a
				rows = append(rows, gRow{
					ID:      "tr-agent-" + ag,
					Label:   mobileTranslationAgentName(ag),
					Checked: func() bool { return s.Agent == ag },
					Press: func() {
						save(func(cfg *translate.Settings) {
							if cfg.Agent != ag {
								cfg.Agent, cfg.ProfileID, cfg.Model = ag, "", ""
							}
						})
						m.pages.Pop()
					},
				})
			}
			return m.groupedPage(cx, m.group(cx, tr("Translating agent"), nil, rows...))
		case "translation-profile":
			rows := []gRow{{
				ID:      "tr-profile-default",
				Label:   tr("Default profile"),
				Checked: func() bool { return s.ProfileID == "" },
				Press: func() {
					save(func(cfg *translate.Settings) { cfg.ProfileID = "" })
					m.pages.Pop()
				},
			}}
			for _, pv := range m.UsableProfiles(s.Agent) {
				pv := pv
				rows = append(rows, gRow{
					ID:      "tr-profile-" + pv.ID,
					Label:   textutil.FirstNonEmpty(pv.Name, pv.ID),
					Checked: func() bool { return s.ProfileID == pv.ID },
					Press: func() {
						save(func(cfg *translate.Settings) { cfg.ProfileID = pv.ID })
						m.pages.Pop()
					},
				})
			}
			return m.groupedPage(cx, m.group(cx, tr("Translating profile"), nil, rows...))
		case "translation-model":
			rows := []gRow{{
				ID:      "tr-model-default",
				Label:   tr("Default model"),
				Checked: func() bool { return s.Model == "" },
				Press: func() {
					save(func(cfg *translate.Settings) { cfg.Model = "" })
					m.pages.Pop()
				},
			}}
			for _, opt := range m.AgentOptions(s.Agent).Models {
				if opt.Value == "" {
					continue
				}
				val, label := opt.Value, textutil.FirstNonEmpty(opt.Label, opt.Value)
				rows = append(rows, gRow{
					ID:      "tr-model-" + val,
					Label:   label,
					Checked: func() bool { return s.Model == val },
					Press: func() {
						save(func(cfg *translate.Settings) { cfg.Model = val })
						m.pages.Pop()
					},
				})
			}
			return m.groupedPage(cx, m.group(cx, tr("Translating model"), nil, rows...))
		}

		// Main translation settings page
		on := !s.Off
		groups := []core.Node{
			m.group(cx, "", groupedFooter(cx, "", func() string {
				return tr("Replies in another language get a translate button. The agent translates them on your computer, using its quota. These settings are your computer's, shared by its windows and phones.")
			}), gRow{
				ID:      "tr-enabled",
				Label:   tr("Translate replies"),
				Checked: func() bool { return on },
				Press:   func() { save(func(cfg *translate.Settings) { cfg.Off = on }) },
			}),
		}
		if on {
			rows := []gRow{
				{
					ID:      "tr-auto",
					Label:   tr("Translate automatically"),
					Detail:  tr("Translates replies in another language as they show, without a click."),
					Checked: func() bool { return s.Auto },
					Press:   func() { save(func(cfg *translate.Settings) { cfg.Auto = !cfg.Auto }) },
				},
				{
					ID:      "tr-pick-target",
					Label:   tr("Translate into"),
					Value:   func() string { return mobileTranslationTargetName(translate.TargetFor(s.Target).Tag) },
					Chevron: true,
					Press:   func() { m.pages.Open("translation-target") },
				},
				{
					ID:      "tr-pick-agent",
					Label:   tr("Translating agent"),
					Value:   func() string { return mobileTranslationAgentName(s.Agent) },
					Chevron: true,
					Press:   func() { m.pages.Open("translation-agent") },
				},
			}
			if s.Agent != "" {
				if usable := m.UsableProfiles(s.Agent); len(usable) > 1 || s.ProfileID != "" {
					profileVal := tr("Default profile")
					if s.ProfileID != "" {
						profileVal = m.ProfileLabel(s.ProfileID)
					}
					rows = append(rows, gRow{
						ID:      "tr-pick-profile",
						Label:   tr("Translating profile"),
						Value:   func() string { return profileVal },
						Chevron: true,
						Press:   func() { m.pages.Open("translation-profile") },
					})
				}
				modelVal := tr("Default model")
				if s.Model != "" {
					modelVal = s.Model
				}
				rows = append(rows, gRow{
					ID:      "tr-pick-model",
					Label:   tr("Translating model"),
					Value:   func() string { return modelVal },
					Chevron: true,
					Press:   func() { m.pages.Open("translation-model") },
				})
			}
			groups = append(groups, m.group(cx, "", nil, rows...))
		}
		return m.groupedPage(cx, groups...)
	})
}
