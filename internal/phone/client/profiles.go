package client

import (
	"crypto/rand"
	"strings"

	"miya/internal/agent/profile"
	"miya/internal/chat/model"
	"miya/internal/remote"
	"miya/internal/textutil"
)

func (m *Client) UsableProfiles(agentID string) []profile.View {
	var out []profile.View
	for _, v := range m.State.Profiles {
		if v.Agent == agentID && !v.Archived && v.Enabled && v.Usable {
			out = append(out, v)
		}
	}
	return out
}

func (m *Client) DefaultProfileID(agentID string) string {
	if defs := m.State.ProfileDefaults; defs != nil {
		if pid := strings.TrimSpace(defs[agentID]); pid != "" {
			return pid
		}
	}
	if usable := m.UsableProfiles(agentID); len(usable) > 0 {
		return usable[0].ID
	}
	return profile.LegacyID(agentID)
}

func (m *Client) ProfileLabel(profileID string) string {
	pid := strings.TrimSpace(profileID)
	if pid == "" {
		return ""
	}
	for _, v := range m.State.Profiles {
		if v.ID == pid {
			return textutil.FirstNonEmpty(v.Name, v.ID)
		}
	}
	return pid
}

func (m *Client) ComposerProfileID(agentID string) string {
	if m.Open == 0 {
		if m.NewProfileID != "" {
			return m.NewProfileID
		}
		return m.DefaultProfileID(agentID)
	}
	if m.SwitchThreadID == m.Open && m.SwitchAgent == agentID && m.SwitchProfileID != "" {
		return m.SwitchProfileID
	}
	cur := m.Viewer.Current()
	if model.ThreadAgent(cur) == agentID && cur.ProfileID != "" {
		return cur.ProfileID
	}
	return m.DefaultProfileID(agentID)
}

func (m *Client) SelectComposerProfile(agentID, profileID string) {
	if m.Open == 0 {
		m.NewAgent = agentID
		m.NewProfileID = profileID
		return
	}
	m.SwitchThreadID = m.Open
	m.SwitchAgent = agentID
	m.SwitchProfileID = profileID
}

func (m *Client) retryTarget() (string, string) {
	if m.SwitchThreadID != m.Open || m.SwitchAgent == "" {
		return "", ""
	}
	return m.SwitchAgent, textutil.FirstNonEmpty(m.SwitchProfileID, m.DefaultProfileID(m.SwitchAgent))
}

func (m *Client) composerSendOptions(agent string) *remote.SendOptions {
	for _, option := range m.State.Agents {
		if option.Agent == agent {
			o := m.SendOptions(agent)
			return &o
		}
	}
	return nil
}

// RetryResponse retries a failed assistant turn, switching to the selected
// agent/profile via retry-with-profile when the user chose another target.
func (m *Client) RetryResponse(threadID, messageID int) {
	cur := m.Viewer.Current()
	if cur.ID != threadID || m.Open != cur.ID || m.pendingRetry != nil {
		return
	}
	r := m.ThreadRequest("retry", threadID)
	r.MessageID = messageID
	r.ProfileID = model.ThreadProfileID(cur)
	if agent, pid := m.retryTarget(); agent != "" && (agent != r.Agent || pid != r.ProfileID) {
		if !m.State.ProfileRetry {
			m.SendErr = tr("Update Miya on your desktop first. If the background service is busy, it will update when idle.")
			return
		}
		r.Op, r.RequestID = "retry-with-profile", rand.Text()
		r.TargetAgent, r.TargetProfileID = agent, pid
		r.Options = m.composerSendOptions(agent)
		if m.Conn != nil {
			m.pendingRetry = &r
		}
	}
	m.sendPhoneAction(r)
}

func (m *Client) receiveAction(f remote.Frame) {
	r := m.pendingRetry
	if r == nil || r.RequestID != f.RequestID {
		if f.Error != "" {
			m.SendErr = f.Error
		}
		return
	}
	m.pendingRetry = nil
	cur := m.Viewer.Current()
	if m.Open != r.Thread || cur.ID != r.Thread || cur.ServerID != r.ServerID ||
		model.ThreadAgent(cur) != r.Agent || model.ThreadProfileID(cur) != r.ProfileID {
		return
	}
	m.SendErr = f.Error
	if f.Error != "" {
		return
	}
	if agent, pid := m.retryTarget(); agent == r.TargetAgent && pid == r.TargetProfileID {
		m.SwitchThreadID, m.SwitchAgent, m.SwitchProfileID = 0, "", ""
	}
	cur.ID, cur.Agent, cur.ProfileID, cur.ServerID = f.Thread, r.TargetAgent, r.TargetProfileID, ""
	m.Open = f.Thread
	m.ShowThread(cur)
}
