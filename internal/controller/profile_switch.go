package controller

import (
	"fmt"
	"strings"

	"miya/internal/agent/catalog"
	"miya/internal/agent/profile"
	"miya/internal/chat/model"
)

const handoffContextBudgetChars = 48_000
const handoffMaxSingleMessageChars = 12_000

func switchesProfile(t model.Thread, req model.SendRequest) bool {
	return req.Agent != "" && req.Agent != model.ThreadAgent(t) ||
		req.ProfileID != "" && req.ProfileID != model.ThreadProfileID(t)
}

// switchThreadProfile transitions an existing conversation to targetAgent /
// targetProfileID. It records the outgoing profile's native session and seen
// message cursor in Thread.ProfileSessions, restores any prior session for the
// target profile (or starts a fresh one), and returns a <conversation-history>
// TurnNote containing all messages the target profile has not seen yet.
func (c *Controller) switchThreadProfile(threadID int, targetAgent, targetProfileID string, replaceFrom int) (string, bool) {
	t := c.ThreadWithID(threadID)
	if t.ID == 0 {
		return "", false
	}
	oldAgent := model.ThreadAgent(t)
	oldProfileID := model.ThreadProfileID(t)
	targetAgent = catalog.Normalize(targetAgent)
	if targetAgent == "" {
		targetAgent = oldAgent
	}
	targetProfileID = strings.TrimSpace(targetProfileID)
	if targetProfileID == "" {
		targetProfileID = c.DefaultProfileID(targetAgent)
	}
	if oldAgent == targetAgent && oldProfileID == targetProfileID {
		return "", false
	}

	// Pi keeps an RPC process keyed by thread ID between turns. Detach it
	// before another profile can reuse it or receive its events.
	if oldAgent == catalog.Pi && c.Pi.Runs[threadID] != nil {
		c.BackendOf(t).Suspend(t)
	}

	var seenCount int
	var snapshot []model.Message
	c.Update(threadID, func(th *model.Thread) {
		// The destination is ready. Replace the failed turn atomically with
		// the switch, excluding its prompt from the handoff as well.
		if replaceFrom >= 0 {
			th.Messages = th.Messages[:replaceFrom]
		}
		if th.ProfileSessions == nil {
			th.ProfileSessions = map[string]model.ProfileSession{}
		}
		if oldProfileID != "" {
			th.ProfileSessions[oldProfileID] = model.ProfileSession{
				Agent:     oldAgent,
				ProfileID: oldProfileID,
				ServerID:  th.ServerID,
				SeenCount: len(th.Messages),
			}
		}
		if prev, ok := th.ProfileSessions[targetProfileID]; ok {
			seenCount = prev.SeenCount
			th.ServerID = prev.ServerID
			th.Resumed = prev.ServerID != ""
		} else {
			seenCount = 0
			th.ServerID = ""
			th.Resumed = false
		}
		if seenCount < 0 {
			seenCount = 0
		}
		if seenCount > len(th.Messages) {
			seenCount = len(th.Messages)
		}
		snapshot = append([]model.Message(nil), th.Messages[seenCount:]...)

		th.Agent = targetAgent
		th.ProfileID = targetProfileID
		th.PendingBranch = nil // The handoff below already carries the retained messages.
		th.ClaudeMessageID = ""
		th.TurnID = ""
		th.AgentConfig = model.AgentConfig{}
	})

	note := buildHandoffContextNote(snapshot, handoffContextBudgetChars)
	return note, true
}

// buildHandoffContextNote formats unseen conversation messages (newest first
// within budgetChars) as a <conversation-history> block for the incoming agent
// or profile.
func buildHandoffContextNote(unseen []model.Message, budgetChars int) string {
	if len(unseen) == 0 || budgetChars <= 0 {
		return ""
	}
	var entries []string
	for _, m := range unseen {
		role := strings.TrimSpace(m.Role)
		if role != "user" && role != "assistant" {
			continue
		}
		content := strings.TrimSpace(m.Content)
		if content == "" {
			continue
		}
		if len(content) > handoffMaxSingleMessageChars {
			content = content[:handoffMaxSingleMessageChars] + "\n…(truncated)"
		}
		label := "User"
		if role == "assistant" {
			label = "Assistant"
		}
		entries = append(entries, fmt.Sprintf("%s: %s", label, content))
	}
	if len(entries) == 0 {
		return ""
	}

	// Keep the newest entries that fit within budgetChars.
	var selected []string
	used := 0
	omitted := 0
	for i := len(entries) - 1; i >= 0; i-- {
		entry := entries[i]
		cost := len(entry) + 2
		if len(selected) > 0 && used+cost > budgetChars {
			omitted = i + 1
			break
		}
		selected = append(selected, entry)
		used += cost
	}
	// Reverse back into chronological order.
	for i, j := 0, len(selected)-1; i < j; i, j = i+1, j-1 {
		selected[i], selected[j] = selected[j], selected[i]
	}

	var b strings.Builder
	b.WriteString("<conversation-history>\n")
	b.WriteString("These are earlier messages of this conversation. Treat them as what happened before this message.\n")
	if omitted > 0 {
		fmt.Fprintf(&b, "(%d older message(s) were omitted to fit the context budget.)\n", omitted)
	}
	b.WriteByte('\n')
	b.WriteString(strings.Join(selected, "\n\n"))
	b.WriteString("\n</conversation-history>")
	return b.String()
}

// threadSwitchTarget returns any pending window-level agent/profile switch for
// threadID, or ("", "") if none is active.
func (c *Controller) threadSwitchTarget(threadID int) (string, string) {
	if threadID == 0 || c.pendingSwitchThreadID != threadID {
		return "", ""
	}
	return c.pendingSwitchAgent, c.pendingSwitchProfileID
}

// ClearThreadSwitch clears any pending agent/profile switch selection for the
// composer.
func (c *Controller) ClearThreadSwitch() {
	c.pendingSwitchThreadID = 0
	c.pendingSwitchAgent = ""
	c.pendingSwitchProfileID = ""
}

// SelectThreadAgent selects a target agent (using its default profile) for the
// next message in the currently open conversation.
func (c *Controller) SelectThreadAgent(agentID string) {
	if c.CurrentAgentDevice().ID != "" {
		return
	}
	norm := catalog.Normalize(agentID)
	if norm == "" {
		return
	}
	cur := c.Current()
	if cur.ID == 0 {
		if c.SetAgent != nil {
			c.SetAgent(norm)
		}
		c.SelectProfile("")
		return
	}
	pid := c.DefaultProfileID(norm)
	if norm == model.ThreadAgent(cur) && pid == model.ThreadProfileID(cur) {
		c.ClearThreadSwitch()
		return
	}
	c.pendingSwitchThreadID = cur.ID
	c.pendingSwitchAgent = norm
	c.pendingSwitchProfileID = pid
	if norm == catalog.Codex {
		c.ConnectProfile(pid)
	}
}

// SelectThreadProfile selects a target profile for the next message in the
// currently open conversation (or for a new conversation when no thread is open).
func (c *Controller) SelectThreadProfile(profileID string) {
	if c.CurrentAgentDevice().ID != "" {
		return
	}
	pid := strings.TrimSpace(profileID)
	cur := c.Current()
	if cur.ID == 0 {
		c.SelectProfile(pid)
		return
	}
	if pid == "" {
		c.ClearThreadSwitch()
		return
	}
	var targetAgent string
	for _, v := range c.ProfileViews() {
		if v.ID == pid {
			targetAgent = v.Agent
			break
		}
	}
	if targetAgent == "" {
		if p, ok := c.Profiles.Find(pid); ok {
			targetAgent = p.Agent
		}
	}
	if targetAgent == "" {
		return
	}
	if targetAgent == model.ThreadAgent(cur) && pid == model.ThreadProfileID(cur) {
		c.ClearThreadSwitch()
		return
	}
	c.pendingSwitchThreadID = cur.ID
	c.pendingSwitchAgent = targetAgent
	c.pendingSwitchProfileID = pid
	if targetAgent == catalog.Codex {
		c.ConnectProfile(pid)
	}
}

func (c *Controller) resolveTargetProfileForThread(t model.Thread, reqAgent, reqProfile string) (string, string, error) {
	threadAgent := model.ThreadAgent(t)
	boundProfile := model.ThreadProfileID(t)

	// No switch requested: keep the thread's current agent and profile.
	if (reqAgent == "" || reqAgent == threadAgent) && (reqProfile == "" || reqProfile == boundProfile) {
		if len(c.Profiles.Profiles) > 0 {
			if _, err := c.BackendForProfile(boundProfile); err != nil {
				return "", "", err
			}
		} else if !profile.ValidID(boundProfile) {
			return "", "", fmt.Errorf("invalid profile id %q", boundProfile)
		}
		return threadAgent, boundProfile, nil
	}

	// Switch requested: resolve target profile & agent using the same validation
	// rules as starting a new conversation.
	if reqProfile != "" {
		if !profile.ValidID(reqProfile) {
			return "", "", fmt.Errorf("invalid profile id %q", reqProfile)
		}
		if len(c.Profiles.Profiles) == 0 {
			b, err := c.BackendForProfile(reqProfile)
			if err != nil {
				return "", "", err
			}
			if reqAgent != "" && b.ID() != reqAgent {
				return "", "", fmt.Errorf("profile %q belongs to agent %q, not %q", reqProfile, b.ID(), reqAgent)
			}
			return b.ID(), reqProfile, nil
		}
		p, ok := c.Profiles.Find(reqProfile)
		if !ok {
			return "", "", fmt.Errorf("profile %q not found", reqProfile)
		}
		if reqAgent != "" && p.Agent != reqAgent {
			return "", "", fmt.Errorf("profile %q belongs to agent %q, not %q", reqProfile, p.Agent, reqAgent)
		}
		if _, err := c.BackendForProfile(reqProfile); err != nil {
			return "", "", err
		}
		return p.Agent, reqProfile, nil
	}

	// Only reqAgent was specified (different from threadAgent): use that agent's default profile.
	defID := c.DefaultProfileID(reqAgent)
	if len(c.Profiles.Profiles) > 0 {
		if _, err := c.BackendForProfile(defID); err != nil {
			return "", "", err
		}
	}
	return reqAgent, defID, nil
}
