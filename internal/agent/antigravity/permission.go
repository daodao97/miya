package antigravity

import (
	"encoding/json"
	"slices"
	"strings"

	"miya/internal/agent/antigravity/native"
	agentpolicy "miya/internal/agent/policy"
	"miya/internal/chat/presentation"
	"miya/internal/interaction"
	mcpconfig "miya/internal/mcp/config"
	"miya/internal/textutil"
)

type pendingApproval struct {
	localID, nativeID json.RawMessage
	permission        native.Permission
}

func mcpTool(title string) (string, bool) {
	// agy may prefix the qualified MCP tool name with "Run ".
	for _, prefix := range []string{"MCP tool: miya/", "Run mcp_miya_", "mcp_miya_", "mcp__miya__"} {
		if tool, found := strings.CutPrefix(title, prefix); found && tool != "" && !strings.ContainsAny(tool, " \r\n\t/") {
			return tool, true
		}
	}
	return "", false
}

func autoPermission(policy string, tool native.ToolCall) (option string, decided bool) {
	switch policy {
	case "never":
		return "allow_once", true
	case agentpolicy.Read, agentpolicy.Edit:
		if name, ok := mcpTool(tool.Title); ok && slices.Contains(mcpconfig.ReadOnlyTools, name) {
			return "allow_once", true
		}
		if tool.Kind == "read" || tool.Kind == "search" {
			return "allow_once", true
		}
		return "reject_once", true
	default:
		return "", false
	}
}

func (b *Adapter) permission(run *Run, client *native.Client, threadID int, cwd string, id json.RawMessage, p native.Permission) {
	c := b.host
	if c.Run(threadID) != run || !run.streaming || run.stopping || p.SessionID != run.sessionID {
		go replyPermission(client, id, p, "")
		return
	}
	if choice, decided := autoPermission(run.permission, p.ToolCall); decided {
		go replyPermission(client, id, p, choice)
		return
	}
	localID, _ := json.Marshal("antigravity:" + textutil.NewID())
	run.approvals[string(localID)] = pendingApproval{localID: localID, nativeID: id, permission: p}
	title := textutil.FirstNonEmpty(p.ToolCall.Title, p.ToolCall.Kind, p.ToolCall.ID)
	a := interaction.Request{ID: localID, Agent: b.ID(), Category: interaction.Approval, ThreadID: p.SessionID,
		ItemID: p.ToolCall.ID, TurnID: run.epoch, Cwd: cwd, Command: title, Payload: p.ToolCall.RawInput}
	if len(p.ToolCall.RawInput) > 0 && string(p.ToolCall.RawInput) != "null" {
		a.Reason, a.Command = title, presentation.JsonText(p.ToolCall.RawInput)
	}
	c.SetApprovals(append(append([]interaction.Request(nil), c.Approvals()...), a))
}

func (b *Adapter) Reply(a interaction.Request, response interaction.Response) {
	if a.ThreadID != "" {
		b.reply(b.host.ThreadIDForSession(a.ThreadID), a, response)
	}
}

func (b *Adapter) reply(threadID int, a interaction.Request, response interaction.Response) bool {
	run := b.host.Run(threadID)
	if run == nil || run.stopping || run.sessionID != a.ThreadID || run.epoch != a.TurnID {
		return false
	}
	p, ok := run.approvals[string(a.ID)]
	if !ok {
		return false
	}
	option := ""
	switch response.Action {
	case interaction.Allow:
		option = "allow_once"
	case interaction.Decline:
		option = "reject_once"
	case interaction.Cancel:
	default:
		return false
	}
	delete(run.approvals, string(a.ID))
	b.host.RemoveRequest(a.ID)
	go replyPermission(run.client, p.nativeID, p.permission, option)
	return true
}

func (b *Adapter) takeApprovals(run *Run) []pendingApproval {
	var pending []pendingApproval
	for key, p := range run.approvals {
		delete(run.approvals, key)
		b.host.RemoveRequest(p.localID)
		pending = append(pending, p)
	}
	return pending
}

func replyPermission(client *native.Client, id json.RawMessage, p native.Permission, choice string) {
	if err := client.Reply(id, p.Outcome(choice)); err != nil {
		client.Stop()
	}
}
