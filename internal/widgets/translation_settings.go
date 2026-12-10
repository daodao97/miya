package widgets

import (
	"sync"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	agentmeta "miya/internal/agent/catalog"
	"miya/internal/prefs"
	"miya/internal/translate"
)

// TranslationAgents are the agents that can translate, every agent of
// Miya's, after "", the agent of the conversation.
func TranslationAgents() []string { return append([]string{""}, agentmeta.IDs()...) }

// TranslationChoice is how replies translate, as the view reads it.
type TranslationChoice struct {
	On bool
	// Auto translates the replies that show, without a click.
	Auto   bool
	Target translate.Target
	// Agent translates, the conversation's when ""; ProfileID pins a specific
	// profile of Agent (its default when ""); Model is its model, its default
	// when "", and only ever set with Agent.
	Agent, ProfileID, Model string
}

// translation holds the settings of reply translation. They are kept
// where the agents run, the desktop's background service, and shared by
// its windows and phones: the host gives them as the service's state
// comes (SetTranslationSettings), and SaveTranslationSettings sends a
// change there. Until then, and with no service, they are this process's
// preferences.
var translation struct {
	once     sync.Once
	mu       sync.Mutex
	settings translate.Settings
}

var translationRev = ui.NewSignal[uint64](0)

// SaveTranslationSettings, when set, keeps a change of the settings where
// the agents run; without it the preferences of this process keep it.
var SaveTranslationSettings func(translate.Settings)

func translationSettings() translate.Settings {
	translation.once.Do(func() { translation.settings = translate.LoadSettings(prefs.Load) })
	translation.mu.Lock()
	defer translation.mu.Unlock()
	return translation.settings
}

// SetTranslationSettings takes the settings the service keeps.
func SetTranslationSettings(s translate.Settings) {
	translationSettings()
	next := s.Normalize()
	translation.mu.Lock()
	changed := translation.settings != next
	translation.settings = next
	translation.mu.Unlock()
	if changed {
		translationRev.Update(func(v uint64) uint64 { return v + 1 })
	}
}

// Translation returns how replies translate.
func Translation() TranslationChoice {
	_ = translationRev.Get()
	s := translationSettings()
	return TranslationChoice{On: !s.Off, Auto: s.Auto, Target: translate.TargetFor(s.Target), Agent: s.Agent, ProfileID: s.ProfileID, Model: s.Model}
}

func setTranslation(f func(*translate.Settings)) {
	s := translationSettings()
	f(&s)
	s = s.Normalize()
	SetTranslationSettings(s)
	if save := SaveTranslationSettings; save != nil {
		save(s)
		return
	}
	s.Save(prefs.Save)
}

// TranslationEnabled reports whether replies offer to translate themselves.
func TranslationEnabled() bool { return Translation().On }

// SetTranslationEnabled turns the offer on or off.
func SetTranslationEnabled(on bool) { setTranslation(func(s *translate.Settings) { s.Off = !on }) }

// SetTranslationAuto turns automatic translation on or off.
func SetTranslationAuto(on bool) { setTranslation(func(s *translate.Settings) { s.Auto = on }) }

// TranslationTarget is the language replies are translated into.
func TranslationTarget() translate.Target { return Translation().Target }

// SetTranslationTarget chooses the language replies are translated into.
func SetTranslationTarget(tag string) { setTranslation(func(s *translate.Settings) { s.Target = tag }) }

// SetTranslationAgent chooses the agent that translates, "" for the
// conversation's; its model goes back to the agent's default.
func SetTranslationAgent(agent string) {
	setTranslation(func(s *translate.Settings) {
		if agent != s.Agent {
			s.Agent, s.ProfileID, s.Model = agent, "", ""
		}
	})
}

// SetTranslationProfile chooses the profile of the chosen translating agent,
// "" for that agent's default profile.
func SetTranslationProfile(profileID string) {
	setTranslation(func(s *translate.Settings) { s.ProfileID = profileID })
}

// SetTranslationModel chooses the model of the chosen agent, "" for its
// default.
func SetTranslationModel(model string) {
	setTranslation(func(s *translate.Settings) { s.Model = model })
}

// TranslationAgentName names an agent of TranslationAgents.
func TranslationAgentName(agent string) string {
	if agent == "" {
		return tr("Conversation's agent")
	}
	return agentmeta.For(agent).Name
}

// TranslationModel is a model an agent offers for translating.
type TranslationModel struct{ Value, Label string }

// TranslationProfile is a profile an agent offers for translating.
type TranslationProfile struct{ Value, Label string }

// TranslationFootnote explains what a translation costs.
func TranslationFootnote() string {
	return tr("Replies in another language get a translate button. The agent translates them on your computer, using its quota. These settings are your computer's, shared by its windows and phones.")
}

// TranslationSettings is the desktop's group for reply translation; models
// lists an agent's models.
func TranslationSettings(models func(agent string) []TranslationModel) {
	TranslationSettingsWithProfiles(models, nil)
}

// TranslationSettingsWithProfiles renders the desktop reply translation group
// including an optional per-agent profile selector.
func TranslationSettingsWithProfiles(models func(agent string) []TranslationModel, profiles func(agent string) []TranslationProfile) {
	ui.Dynamic(func() {
		choice := Translation()
		rows := []func(){func() {
			SettingSwitch("translation-enabled", tr("Translate replies"), "", choice.On, false, SetTranslationEnabled)
		}}
		if choice.On {
			rows = append(rows, func() {
				SettingSwitch("translation-auto", tr("Translate automatically"), tr("Translates replies in another language as they show, without a click."), choice.Auto, false, SetTranslationAuto)
			}, func() {
				SettingRow(tr("Translate into"), "", func() {
					opts := make([]Option[string], len(translate.Targets))
					for i, t := range translate.Targets {
						opts[i] = Option[string]{Value: t.Tag, Label: i18n.Autonym(t.Tag)}
					}
					SelectOption("translation-target", choice.Target.Tag, opts, func(el ui.Element) { el.Label(tr("Translate into")) }, SetTranslationTarget)
				})
			}, func() {
				SettingRow(tr("Translating agent"), "", func() {
					agents := TranslationAgents()
					opts := make([]Option[string], len(agents))
					for i, a := range agents {
						opts[i] = Option[string]{Value: a, Label: TranslationAgentName(a)}
					}
					SelectOption("translation-agent", choice.Agent, opts, func(el ui.Element) { el.Label(tr("Translating agent")) }, SetTranslationAgent)
				})
			})
			if choice.Agent != "" {
				if profiles != nil {
					if available := profiles(choice.Agent); len(available) > 1 || choice.ProfileID != "" {
						rows = append(rows, func() {
							SettingRow(tr("Translating profile"), "", func() {
								list := append([]TranslationProfile{{"", tr("Default profile")}}, available...)
								listed := false
								for _, p := range list {
									listed = listed || p.Value == choice.ProfileID
								}
								if !listed {
									list = append(list, TranslationProfile{choice.ProfileID, choice.ProfileID})
								}
								opts := make([]Option[string], len(list))
								for i, p := range list {
									opts[i] = Option[string]{Value: p.Value, Label: p.Label}
								}
								SelectOption("translation-profile", choice.ProfileID, opts, func(el ui.Element) { el.Label(tr("Translating profile")) }, SetTranslationProfile)
							})
						})
					}
				}
				rows = append(rows, func() {
					SettingRow(tr("Translating model"), "", func() {
						list := append([]TranslationModel{{"", tr("Default model")}}, models(choice.Agent)...)
						listed := false
						for _, m := range list {
							listed = listed || m.Value == choice.Model
						}
						if !listed {
							// Chosen on another desktop, or no longer listed: still shown.
							list = append(list, TranslationModel{choice.Model, choice.Model})
						}
						opts := make([]Option[string], len(list))
						for i, m := range list {
							opts[i] = Option[string]{Value: m.Value, Label: m.Label}
						}
						SelectOption("translation-model", choice.Model, opts, func(el ui.Element) { el.Label(tr("Translating model")) }, SetTranslationModel)
					})
				})
			}
		}
		SettingsGroup(tr("Reply translation"), TranslationFootnote(), rows...)
	})
}
