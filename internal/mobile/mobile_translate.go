package mobile

import (
	"encoding/json"
	"errors"

	"miya/internal/chat/model"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/prefs"
	"miya/internal/remote"
	"miya/internal/textutil"
	"miya/internal/translate"
	"miya/internal/widgets"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// translateReply asks the desktop's agent for a reply of t in the language
// lang; done gets it on the main thread.
func (m *App) translateReply(t model.Thread, text, lang string, done func(string, error)) {
	if m.Conn == nil || !m.Connected || !m.State.Translate {
		done("", errors.New(tr("Not connected to desktop")))
		return
	}
	if m.TranslateCalls == nil {
		m.TranslateCalls = map[string]func(string, error){}
	}
	id := textutil.NewID()
	m.TranslateCalls[id] = done
	choice := widgets.Translation()
	r := remote.Request{Op: "translate", RequestID: id, Text: text, Lang: lang, Agent: textutil.FirstNonEmpty(choice.Agent, model.ThreadAgent(t)),
		Model: choice.Model, Project: t.Project}
	conn, gen := m.Conn, m.Generation
	go func() {
		if err := conn.Send(r); err != nil {
			m.onMain(gen, func() { m.finishTranslation(id, "", err) })
		}
	}()
}

// lookupTranslations asks the desktop for the translations it keeps of
// keys; done gets those found on the main thread.
func (m *App) lookupTranslations(keys []string, done func(map[string]string)) bool {
	if m.Conn == nil || !m.Connected || !m.State.Translate {
		return false
	}
	if m.LookupCalls == nil {
		m.LookupCalls = map[string]func(map[string]string){}
	}
	id := textutil.NewID()
	m.LookupCalls[id] = done
	r := remote.Request{Op: "translation-lookup", RequestID: id, Keys: keys}
	conn, gen := m.Conn, m.Generation
	go func() {
		if conn.Send(r) != nil {
			m.onMain(gen, func() { delete(m.LookupCalls, id) })
		}
	}()
	return true
}

// ReceiveTranslationLookup takes the desktop's answer to a
// translation-lookup request.
func (m *App) ReceiveTranslationLookup(raw json.RawMessage) {
	var result phoneproto.TranslationLookupResult
	if json.Unmarshal(raw, &result) != nil {
		return
	}
	done := m.LookupCalls[result.RequestID]
	delete(m.LookupCalls, result.RequestID)
	if done != nil && len(result.Translations) > 0 {
		done(result.Translations)
	}
}

// saveTranslationSettings keeps a change of how replies translate on the
// desktop, which keeps them for its windows and phones; a desktop too old
// to keep them leaves them to this phone.
func (m *App) saveTranslationSettings(s translate.Settings) {
	if m.Conn == nil || !m.Connected || m.State.Translation == nil {
		s.Save(prefs.Save)
		return
	}
	raw, _ := json.Marshal(s)
	m.State.Translation = &s
	conn := m.Conn
	go conn.Send(remote.Request{Op: "translation-settings", Translation: raw})
}

// ReceiveTranslation takes the desktop's answer to a translate request.
func (m *App) ReceiveTranslation(raw json.RawMessage, message string) {
	var result phoneproto.TranslateResult
	if json.Unmarshal(raw, &result) != nil || result.RequestID == "" {
		return
	}
	var err error
	if message != "" {
		err = errors.New(message)
	}
	m.finishTranslation(result.RequestID, result.Text, err)
}

func (m *App) finishTranslation(id, text string, err error) {
	done := m.TranslateCalls[id]
	if done == nil {
		return
	}
	delete(m.TranslateCalls, id)
	done(text, err)
}

// interruptTranslations ends the translations a lost connection will not
// answer.
func (m *App) interruptTranslations() {
	calls := m.TranslateCalls
	m.TranslateCalls, m.LookupCalls = nil, nil
	for _, done := range calls {
		done("", errors.New(tr("Disconnected. Reconnect to try again.")))
	}
}

// translationSettingValue sums up the device's choice in the settings list.
func translationSettingValue() string {
	if !widgets.TranslationEnabled() {
		return tr("Off")
	}
	return i18n.Autonym(widgets.TranslationTarget().Tag)
}

func (m *App) translationSettingsPage() {
	m.settingsHeader("/settings/translation", tr("Reply translation"))
	m.settingsBody(func() {
		choice := widgets.Translation()
		// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
		m.settingsGroup("", widgets.TranslationFootnote(), func() {
			on := choice.On
			m.settingsSwitchRow("toggle", tr("Translate replies"), &on, tr("Translate replies"), false, func() {
				widgets.SetTranslationEnabled(on)
			})
		})
		if !choice.On {
			return
		}
		// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
		m.settingsGroup("", tr("Translates replies in another language as they show, without a click."), func() {
			on := choice.Auto
			m.settingsSwitchRow("toggle", tr("Translate automatically"), &on, tr("Translate automatically"), false, func() {
				widgets.SetTranslationAuto(on)
			})
		})
		targets := make([]translationOption, len(translate.Targets))
		for i, t := range translate.Targets {
			targets[i] = translationOption{t.Tag, i18n.Autonym(t.Tag)}
		}
		// TODO(mygo 1.0): translationChoices no longer takes a context: give the key to the element it makes with .Key
		m.translationChoices(tr("Translate into"), targets, choice.Target.Tag, widgets.SetTranslationTarget)
		agents := make([]translationOption, len(widgets.TranslationAgents()))
		for i, a := range widgets.TranslationAgents() {
			agents[i] = translationOption{a, widgets.TranslationAgentName(a)}
		}
		// TODO(mygo 1.0): translationChoices no longer takes a context: give the key to the element it makes with .Key
		m.translationChoices(tr("Translating agent"), agents, choice.Agent, widgets.SetTranslationAgent)
		if choice.Agent == "" {
			return
		}
		models := []translationOption{{"", tr("Default model")}}
		for _, o := range m.agentOptions(choice.Agent).Models {
			if o.Value != "" {
				models = append(models, translationOption{o.Value, textutil.FirstNonEmpty(o.Label, o.Value)})
			}
		}
		if choice.Model != "" && !hasTranslationOption(models, choice.Model) {
			// Chosen on another desktop, or no longer listed: still shown.
			models = append(models, translationOption{choice.Model, choice.Model})
		}
		// TODO(mygo 1.0): translationChoices no longer takes a context: give the key to the element it makes with .Key
		m.translationChoices(tr("Translating model"), models, choice.Model, widgets.SetTranslationModel)
	})
}

type translationOption struct{ value, label string }

func hasTranslationOption(options []translationOption, value string) bool {
	for _, o := range options {
		if o.value == value {
			return true
		}
	}
	return false
}

// translationChoices is a group of options of which one is chosen.
func (m *App) translationChoices(title string, options []translationOption, selected string, pick func(string)) {

	m.settingsGroup(title, "", func() {
		ui.Column().Style(style.Width(style.Fill)).Role(ui.RoleRadioGroup).Label(title).Children(func() {
			for i, o := range options {
				if i > 0 {
					m.settingsSeparator()
				}
				// TODO(mygo 1.0): settingsButton no longer takes a context: give the key to the element it makes with .Key
				row := m.settingsButton(o.label).Style(style.Gap(12)).Role(ui.RoleRadio).Checked(selected == o.value)
				row.Children(func() {
					// TODO(mygo 1.0): .FontSize(m.Font(17)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(o.label).Style(style.FontSize(m.Font(17)), style.Grow(1), style.MinWidth(0))
					if selected == o.value {
						// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
						widgets.Icon("check", 18, m.Pal.link).Key("check").Style(widgets.CrossFade)
					}
				})
				row.OnClick(func() {
					defer m.Refresh()
					pick(o.value)
				})
			}
		})
	})
}
