package controller

import (
	"encoding/json"
	"fmt"
	agentpolicy "miya/internal/agent/policy"
	"miya/internal/approval"
	"strings"

	"miya/internal/agent"
	codex "miya/internal/agent/codex/native"
	"miya/internal/automation"
	"miya/internal/chat/model"
	"miya/internal/interaction"
	mcpaccess "miya/internal/mcp/access"
	"miya/internal/textutil"
)

// setAgentApprovals takes the requests the agents raise. A new one from the
// conversation of an automation run with an access level is answered here
// instead of waiting for a person.
func (c *Controller) setAgentApprovals(v []interaction.Request) {
	if c.Remote != nil || c.Approvals == nil {
		c.SetApprovals(v)
		return
	}
	known := map[string]bool{}
	for _, a := range c.Approvals() {
		known[string(a.ID)] = true
	}
	kept := make([]interaction.Request, 0, len(v))
	for _, a := range v {
		if !known[string(a.ID)] {
			if c.answerUnattended(a) {
				continue
			}
			if scope, ok := c.sessionApprovalScope(a); ok {
				// Online read-only query delegations require single-use approval
				// for every escalated write or external mutation.
				t, hasThread := c.approvalThread(a)
				if !hasThread || t.PermissionPolicy != agentpolicy.Query {
					if c.RememberedApprovalScope(scope) && c.autoAllowAgentApproval(a) {
						continue
					}
					a.AllowSession = true
					c.registerApprovalScope(a.ID, scope)
				}
			}
		}
		kept = append(kept, a)
	}
	c.SetApprovals(kept)
	// A request sent for review made a card while kept was built.
	c.syncReviewApprovals()
}

// answerUnattended answers a, when its automation run decides it, when a
// full-access conversation auto-approves a fieldless MCP tool confirmation, or
// when a grant for its project allows it, and reports whether it did.
func (c *Controller) answerUnattended(a interaction.Request) bool {
	_, miyaTool := mcpaccess.MiyaTool(a)
	_, _, mcpToolApproval := mcpaccess.ToolApproval(a)
	if a.Kind() != interaction.Approval && !miyaTool && !mcpToolApproval {
		return false
	}
	t, ok := c.approvalThread(a)
	if !ok {
		return false
	}
	if t.Automation == "" {
		if mcpToolApproval && c.permissionForThread(t) == "never" {
			return c.respondUnattended(a, automation.Answer{Decided: true, Allow: true})
		}
		if !miyaTool && !mcpToolApproval && c.projectGrantAllows(a, t) {
			return c.respondUnattended(a, automation.Answer{Decided: true, Allow: true})
		}
		if a.Kind() != interaction.Approval && !miyaTool {
			return false
		}
		answer := c.delegatedAnswer(a, t)
		return answer.Decided && c.respondUnattended(a, answer)
	}
	if a.Kind() != interaction.Approval && !miyaTool && !(mcpToolApproval && c.permissionForThread(t) == "never") {
		return false
	}
	if c.Auto == nil {
		return false
	}
	answer := c.Auto.Unattended(t.ID, askOf(a))
	return answer.Decided && c.respondUnattended(a, answer)
}

// respondUnattended sends answer to the agent that asked a.
func (c *Controller) respondUnattended(a interaction.Request, answer automation.Answer) bool {
	responder, ok := c.ApprovalOwner(a).(agent.LegacyResponder)
	if !ok {
		return false
	}
	action := interaction.Decline
	if answer.Allow {
		action = interaction.Allow
	}
	if claudeApproval(a) {
		decision := "decline"
		if answer.Allow {
			decision = "accept"
		}
		responder.RespondNative(a, map[string]string{"decision": decision, "message": answer.Message})
	} else {
		// Codex's reply carries no reason; the run's record keeps it.
		r := interaction.Response{Action: action}
		if a.Kind() == interaction.Form && answer.Allow {
			// Confirms the form, which has no fields.
			r.Content = map[string]any{}
		}
		responder.RespondNative(a, codex.EncodeResponse(a, r))
	}
	return true
}

// projectGrantAllows reports whether a grant for the project of t, an
// ordinary conversation, allows the command a asks to run.
func (c *Controller) projectGrantAllows(a interaction.Request, t model.Thread) bool {
	command := a.Command
	if claudeApproval(a) {
		if a.Command != "Bash" {
			return false
		}
		var in struct {
			Command string `json:"command"`
		}
		_ = json.Unmarshal(a.Payload, &in)
		command = in.Command
	}
	return c.Auto != nil && c.Auto.ProjectAllows(c.ThreadWorkspace(t.ID), command)
}

// askOf is a as the approval rules read it. Codex asking before one of
// Miya's own tools runs reads as Claude asking for that tool.
func askOf(a interaction.Request) approval.Request {
	if tool, ok := mcpaccess.MiyaTool(a); ok {
		return approval.Request{Tool: "mcp__miya__" + tool}
	}
	if claudeApproval(a) {
		return approval.Request{Tool: a.Command, Input: a.Payload}
	}
	return approval.Request{Command: textutil.FirstNonEmpty(a.Command, a.GrantRoot, a.Reason, a.Method)}
}

// delegatedAnswer answers a request from the conversation of a running
// delegated task with an access level:
//   - read/edit: local work its level allows goes on; anything else is
//     refused and noted on the task for the delegating conversation.
//   - query: local reads and explicit read-only online queries go on; edits
//     and non-read-only external/production mutations are left undecided so
//     they surface for single-use human approval.
func (c *Controller) delegatedAnswer(a interaction.Request, t model.Thread) automation.Answer {
	access := t.PermissionPolicy
	if access != agentpolicy.Read && access != agentpolicy.Query && access != agentpolicy.Edit || c.Collaboration == nil {
		return automation.Answer{}
	}
	task := c.Collaboration.TaskOfThread(t.ID)
	if task == "" {
		return automation.Answer{}
	}
	ask := askOf(a)
	if tool, ok := strings.CutPrefix(ask.Tool, "mcp__miya__"); ok && automation.SafeUnattendedMiyaTool(tool) {
		return automation.Answer{Decided: true, Allow: true}
	}
	if access == agentpolicy.Query {
		if isClaudeReadOnlyQueryTool(ask.Tool) {
			return automation.Answer{Decided: true, Allow: true}
		}
		if ask.Tool == "Bash" && approval.ReadOnlyOnlineCommand(approval.BashCommand(ask)) {
			return automation.Answer{Decided: true, Allow: true}
		}
		if ask.Tool == "" && a.Method == "item/commandExecution/requestApproval" && approval.ReadOnlyOnlineCommand(ask.Command) {
			return automation.Answer{Decided: true, Allow: true}
		}
		// Any file change, write tool, or non-read-only external mutation
		// waits for single-use human confirmation.
		return automation.Answer{}
	}
	if access == agentpolicy.Read && ask.Tool == "Bash" && approval.ReadOnlyCommand(approval.BashCommand(ask)) {
		return automation.Answer{Decided: true, Allow: true}
	}
	local, what := approval.Classify(c.ThreadWorkspace(t.ID), ask)
	if local && access == agentpolicy.Edit {
		return automation.Answer{Decided: true, Allow: true}
	}
	// For a command that runs more than one thing, name the parts that
	// reach outside: they are what the delegating conversation should do.
	// Clip them, not the note after them, to fit the record.
	command := ask.Command // a Codex request; empty for Claude's tools
	if ask.Tool == "Bash" {
		command = approval.BashCommand(ask)
	}
	if part := approval.OutsidePart(command); part != "" && part != strings.TrimSpace(what) {
		what = textutil.ClipRunes(part, 160) + " (nothing else in that command ran)"
	}
	if c.Collaboration.Manager != nil {
		_ = c.Collaboration.Manager.RecordRefused(task, textutil.ClipRunes(what, 200))
	}
	if local {
		return automation.Answer{Decided: true, Message: fmt.Sprintf("Miya refused %s: this delegated task is read only (access: read). Do not try another way to change anything; say in your final reply what should be changed, and the delegating conversation will take it up.", what)}
	}
	return automation.Answer{Decided: true, Message: fmt.Sprintf("Miya refused %s: this delegated task may not act outside the workspace (access: %s). Do not try another way to do it. Finish the work that does not depend on it, and say in your final reply what the delegating conversation should do; Miya lists this action for it too.", what, access)}
}

func isClaudeReadOnlyQueryTool(tool string) bool {
	switch tool {
	case "Read", "Glob", "Grep", "LS", "WebFetch", "WebSearch":
		return true
	}
	return false
}
