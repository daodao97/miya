package mobile

import (
	"strings"

	agentmeta "miya/internal/agent/catalog"
	"miya/internal/agent/profile"
	"miya/internal/chat/model"
	"miya/internal/textutil"
)

func (m *App) agentDescriptors() []agentmeta.Descriptor {
	var out []agentmeta.Descriptor
	for _, option := range m.State.Agents {
		d := option.Descriptor
		if d.ID == "" {
			d = agentmeta.For(option.Agent)
		}
		out = append(out, d)
	}
	if m.State.Agents == nil {
		return agentmeta.All()
	}
	return out
}
func (m *App) agentDescriptor(id string) agentmeta.Descriptor {
	for _, d := range m.agentDescriptors() {
		if d.ID == id {
			return d
		}
	}
	return agentmeta.For(id)
}
func (m *App) defaultAgent() string { return agentmeta.Default().ID }
func (m *App) commandChoices(id, project string) ([]model.ComposerChoice, bool) {
	choices, known := m.Commands[id+"\x00"+project]
	if !known && id == agentmeta.LegacyCommandAgent() {
		choices, known = m.Commands[project]
	}
	return choices, known
}

func (m *App) availableAgentIDs() []string {
	var out []string
	seen := map[string]bool{}
	for _, opt := range m.State.Agents {
		if id := opt.Agent; id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	if m.State.Agents == nil {
		return model.Backends
	}
	return out
}

func (m *App) usableProfiles(agentID string) []profile.View {
	var out []profile.View
	for _, v := range m.State.Profiles {
		if v.Agent == agentID && !v.Archived && v.Enabled && v.Usable {
			out = append(out, v)
		}
	}
	return out
}

func (m *App) profileView(profileID string) (profile.View, bool) {
	pid := strings.TrimSpace(profileID)
	if pid == "" {
		return profile.View{}, false
	}
	for _, v := range m.State.Profiles {
		if v.ID == pid {
			return v, true
		}
	}
	return profile.View{}, false
}

func (m *App) profileLabel(profileID string) string {
	pid := strings.TrimSpace(profileID)
	if pid == "" {
		return ""
	}
	if v, ok := m.profileView(pid); ok {
		return textutil.FirstNonEmpty(v.Name, v.ID)
	}
	return pid
}

func (m *App) defaultProfileID(agentID string) string {
	if m.State.ProfileDefaults != nil {
		if pid := strings.TrimSpace(m.State.ProfileDefaults[agentID]); pid != "" {
			return pid
		}
	}
	if usable := m.usableProfiles(agentID); len(usable) > 0 {
		return usable[0].ID
	}
	if agentID == "" {
		return ""
	}
	return profile.LegacyID(agentID)
}

func (m *App) threadSwitchLocked() bool {
	if m.activeAgentDevice().ID != "" {
		return true
	}
	if m.Open == 0 {
		return false
	}
	cur := m.Viewer.Current()
	if cur.ID != m.Open {
		cur, _ = m.find(m.Open)
	}
	return cur.Busy || cur.Loading || cur.ReadOnly
}

func (m *App) activeComposerAgent() string {
	if m.Open != 0 {
		if m.SwitchThreadID == m.Open && m.SwitchAgent != "" {
			return m.SwitchAgent
		}
		cur := m.Viewer.Current()
		if cur.ID == m.Open {
			return model.ThreadAgent(cur)
		}
		if listed, _ := m.find(m.Open); listed.ID == m.Open {
			return model.ThreadAgent(listed)
		}
	}
	return m.composerAgent()
}

func (m *App) composerProfileID(agentID string) string {
	if m.Open != 0 {
		if m.SwitchThreadID == m.Open {
			if pid := strings.TrimSpace(m.SwitchProfileID); pid != "" {
				for _, v := range m.usableProfiles(agentID) {
					if v.ID == pid {
						return pid
					}
				}
			}
			if m.SwitchAgent == agentID && agentID != "" {
				return m.defaultProfileID(agentID)
			}
		}
		cur := m.Viewer.Current()
		if cur.ID == m.Open {
			return model.ThreadProfileID(cur)
		}
		if listed, _ := m.find(m.Open); listed.ID == m.Open {
			return model.ThreadProfileID(listed)
		}
		return ""
	}
	if pid := strings.TrimSpace(m.NewProfileID); pid != "" {
		for _, v := range m.usableProfiles(agentID) {
			if v.ID == pid {
				return pid
			}
		}
	}
	return m.defaultProfileID(agentID)
}
