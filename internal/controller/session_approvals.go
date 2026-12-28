package controller

import (
	"encoding/json"
	"fmt"

	"miya/internal/agent"
	"miya/internal/agent/catalog"
	"miya/internal/automation"
	"miya/internal/interaction"
)

func (c *Controller) RememberedApprovalScope(scope string) bool {
	return scope != "" && c.sessionGrants[scope]
}

func (c *Controller) registerApprovalScope(id json.RawMessage, scope string) {
	if scope == "" || len(id) == 0 {
		return
	}
	if c.approvalScopes == nil {
		c.approvalScopes = map[string]string{}
	}
	c.approvalScopes[string(id)] = scope
}

func (c *Controller) deleteApprovalScope(id json.RawMessage) {
	if c.approvalScopes != nil && len(id) > 0 {
		delete(c.approvalScopes, string(id))
	}
}

// sessionApprovalScope computes the authoritative conversation-scoped grant
// key for an agent approval from the live request.
func (c *Controller) sessionApprovalScope(a interaction.Request) (string, bool) {
	if a.Kind() != interaction.Approval {
		return "", false
	}
	threadKey := ""
	if t, ok := c.approvalThread(a); ok {
		if t.Automation != "" || t.ReadOnly {
			return "", false
		}
		threadKey = fmt.Sprintf("thread:%d", t.ID)
	} else if a.ThreadID != "" {
		threadKey = "session:" + a.ThreadID
	} else {
		return "", false
	}
	switch {
	case a.Method == "item/commandExecution/requestApproval", a.Method == "item/fileChange/requestApproval":
		return interaction.ScopeKey("codex", a.ProfileID, threadKey, a.Method), true
	case a.Method == "claude/permission" && a.Command != "":
		return interaction.ScopeKey("claude", a.ProfileID, threadKey, a.Command), true
	case a.Owner() == catalog.Antigravity && a.Method != "":
		return interaction.ScopeKey("antigravity", a.ProfileID, threadKey, a.Method), true
	default:
		return "", false
	}
}

func (c *Controller) autoAllowAgentApproval(a interaction.Request) bool {
	if _, legacy := c.ApprovalOwner(a).(agent.LegacyResponder); legacy {
		return c.respondUnattended(a, automation.Answer{Decided: true, Allow: true})
	}
	owner := c.ApprovalOwner(a)
	if owner == nil {
		return false
	}
	owner.Reply(a, interaction.Response{Action: interaction.Allow})
	return true
}

func (c *Controller) answerRemembered(a interaction.Request) bool {
	var pending interaction.Request
	found := false
	for _, v := range c.Approvals() {
		if string(v.ID) == string(a.ID) &&
			(a.ProfileID == "" || v.ProfileID == a.ProfileID) &&
			(a.Generation == 0 || v.Generation == a.Generation) {
			pending = v
			found = true
			break
		}
	}
	if !found || !pending.AllowSession {
		return false
	}
	scope := c.approvalScopes[string(pending.ID)]
	if scope == "" {
		return false
	}
	if c.sessionGrants == nil {
		c.sessionGrants = map[string]bool{}
	}
	c.sessionGrants[scope] = true
	var siblings []interaction.Request
	for _, other := range c.Approvals() {
		if string(other.ID) == string(pending.ID) {
			continue
		}
		if other.AllowSession && c.approvalScopes[string(other.ID)] == scope {
			siblings = append(siblings, other)
		}
	}
	c.answerOnce(pending, interaction.Response{Action: interaction.Allow})
	for _, other := range siblings {
		c.answerOnce(other, interaction.Response{Action: interaction.Allow})
	}
	return true
}
