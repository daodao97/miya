package client

import (
	"encoding/json"
	"errors"

	"miya/internal/chat/model"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/prefs"
	"miya/internal/remote"
	"miya/internal/textutil"
	"miya/internal/translate"
)

// TranslationSettings returns the active translation settings (from the paired
// desktop when available, else local preferences).
func (m *Client) TranslationSettings() translate.Settings {
	if m.State.Translation != nil {
		return m.State.Translation.Normalize()
	}
	return translate.LoadSettings(prefs.Load)
}

// SaveTranslationSettings persists reply translation settings on the desktop
// when connected, or in local preferences otherwise.
func (m *Client) SaveTranslationSettings(s translate.Settings) {
	s = s.Normalize()
	if !m.CanSend() || !m.Connected || m.State.Translation == nil {
		s.Save(prefs.Save)
		return
	}
	raw, _ := json.Marshal(s)
	cp := s
	m.State.Translation = &cp
	conn := m.Conn
	go func() { _ = m.write(conn, remote.Request{Op: "translation-settings", Translation: raw}) }()
}

// TranslateReply requests translation of a reply on the paired desktop.
func (m *Client) TranslateReply(t model.Thread, text, lang string, done func(string, error)) {
	if !m.CanSend() || !m.Connected || !m.State.Translate {
		done("", errors.New(tr("Not connected to desktop")))
		return
	}
	if m.TranslateCalls == nil {
		m.TranslateCalls = map[string]func(string, error){}
	}
	id := textutil.NewID()
	m.TranslateCalls[id] = done
	ts := m.TranslationSettings()
	if lang == "" {
		lang = translate.TargetFor(ts.Target).Tag
	}
	r := remote.Request{
		Op:        "translate",
		RequestID: id,
		Text:      text,
		Lang:      lang,
		Agent:     textutil.FirstNonEmpty(ts.Agent, model.ThreadAgent(t)),
		ProfileID: ts.ProfileID,
		Model:     ts.Model,
		Project:   t.Project,
	}
	conn, gen := m.Conn, m.Generation
	go func() {
		if err := m.write(conn, r); err != nil {
			m.onMain(gen, func() { m.finishTranslation(id, "", err) })
		}
	}()
}

// LookupTranslations asks the desktop for cached translations of keys.
func (m *Client) LookupTranslations(keys []string, done func(map[string]string)) bool {
	if !m.CanSend() || !m.Connected || !m.State.Translate {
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
		if m.write(conn, r) != nil {
			m.onMain(gen, func() { delete(m.LookupCalls, id) })
		}
	}()
	return true
}

func (m *Client) ReceiveTranslationLookup(raw json.RawMessage) {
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

func (m *Client) ReceiveTranslation(raw json.RawMessage, message string) {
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

func (m *Client) finishTranslation(id, text string, err error) {
	done := m.TranslateCalls[id]
	if done == nil {
		return
	}
	delete(m.TranslateCalls, id)
	done(text, err)
}

func (m *Client) InterruptTranslations() {
	calls := m.TranslateCalls
	m.TranslateCalls, m.LookupCalls = nil, nil
	for _, done := range calls {
		done("", errors.New(tr("Disconnected. Reconnect to try again.")))
	}
}
