package mobile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"miya/internal/chat/model"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
	"miya/internal/textutil"
	"miya/locales"
)

func (m *App) agentOptions(agent string) phoneproto.AgentOptions {
	if d := m.activeAgentDevice(); d.ID != "" {
		return m.pairedAgentOptions(d, agent)
	}
	for _, a := range m.State.Agents {
		if a.Agent == agent {
			return a
		}
	}
	return phoneproto.AgentOptions{Agent: agent, Current: remote.SendOptions{Model: m.State.Model, Effort: m.State.Effort, Policy: "on-request"}}
}

func (m *App) SendOptions(agent string) remote.SendOptions {
	if d := m.activeAgentDevice(); d.ID != "" {
		if o, ok := m.Options[m.optionsKey(agent)]; ok {
			o.Policy = "on-request"
			return o
		}
		o := m.agentOptions(agent).Current
		if m.Open != 0 {
			t := m.Viewer.Current()
			if t.ID != m.Open {
				t, _ = m.find(m.Open)
			}
			if t.AgentConfig.Set {
				o.Model = textutil.FirstNonEmpty(t.AgentConfig.Model, o.Model)
				o.Effort = textutil.FirstNonEmpty(t.AgentConfig.Effort, o.Effort)
			}
		}
		o.Policy = "on-request"
		return o
	}
	if o, ok := m.Options[m.optionsKey(agent)]; ok {
		return o
	}
	o := m.agentOptions(agent).Current
	if m.Open == 0 && m.NewProject != "" {
		for _, v := range m.State.Bots {
			if v.HomePath == m.NewProject {
				o.Policy = textutil.FirstNonEmpty(v.Policy, "on-request")
				if agent == v.Agent {
					o.Model = textutil.FirstNonEmpty(v.Model, o.Model)
					o.Effort = textutil.FirstNonEmpty(v.Effort, o.Effort)
				}
				break
			}
		}
	}
	if m.Open != 0 {
		t := m.Viewer.Current()
		if model.ThreadAgent(t) == agent && t.PermissionPolicy != "" {
			o.Policy = t.PermissionPolicy
		}
	}
	return o
}

func (m *App) SaveOptions() {
	dir := textutil.FirstNonEmpty(m.CacheDir, m.DataDir)
	if dir == "" {
		return
	}
	data, err := json.Marshal(m.Options)
	if err != nil {
		return
	}
	if os.MkdirAll(dir, 0700) == nil {
		_ = os.WriteFile(filepath.Join(dir, "message-options.json"), data, 0600)
	}
}

func (m *App) loadDesktopOptions() {
	m.Options = nil
	if m.CacheDir == "" {
		return
	}
	if data, err := os.ReadFile(filepath.Join(m.CacheDir, "message-options.json")); err == nil {
		_ = json.Unmarshal(data, &m.Options)
	}
}

func (m *App) setOptions(agent string, o remote.SendOptions) {
	if m.Options == nil {
		m.Options = map[string]remote.SendOptions{}
	}
	m.Options[m.optionsKey(agent)] = o
	m.SaveOptions()
}

func mobileSelectedModel(a phoneproto.AgentOptions, value string) phoneproto.ModelOption {
	for _, option := range a.Models {
		if option.Value == value {
			return option
		}
	}
	return phoneproto.ModelOption{Value: value}
}

func mobileModelLabel(option phoneproto.ModelOption) string {
	if option.Value != "" {
		return textutil.FirstNonEmpty(option.Label, option.Value)
	}
	// Older desktops may localize the placeholder or prefix before sending it.
	switch option.Label {
	case "Default model", locales.TextIn("zh-Hans", "Default model"):
		return ""
	}
	return strings.TrimPrefix(strings.TrimPrefix(option.Label, "Default · "), locales.TextIn("zh-Hans", "Default · "))
}

func mobileEffortLabel(effort string) string {
	switch effort {
	case "":
		return tr("Not set")
	case "off":
		return tr("Off")
	case "xhigh":
		return tr("Extra high")
	case "max":
		return tr("Maximum")
	}
	label := []rune(tr(effort))
	if len(label) > 0 {
		label[0] = unicode.ToUpper(label[0])
	}
	return string(label)
}

type mobilePermissionChoice struct{ value, label string }

func mobilePermissionChoices() []mobilePermissionChoice {
	return []mobilePermissionChoice{
		{"on-request", tr("Ask when needed")},
		{"on-failure", tr("Automatic approval")},
		{"never", tr("Full access")},
	}
}

func (m *App) optionsKey(agent string) string {
	if d := m.activeAgentDevice(); d.ID != "" {
		return "paired:" + d.ID + ":" + d.ProfileID + ":" + agent
	}
	if len(m.State.Bots) > 0 {
		path := m.ComposerProject()
		for _, v := range m.State.Bots {
			if v.HomePath == path && path != "" {
				return "bot:" + v.ID + ":" + agent
			}
		}
	}
	return agent
}
