package antigravity

import (
	"bytes"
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
	form              *questionForm
}

func validMCPName(s string) bool {
	return s != "" && !strings.ContainsAny(s, " \r\n\t/")
}

func mcpTool(title string) (string, bool) {
	// agy may prefix the qualified MCP tool name with "Run ".
	for _, prefix := range []string{"MCP tool: miya/", "MCP Tool: miya/", "Run mcp_miya_", "mcp_miya_", "mcp__miya__"} {
		if tool, found := strings.CutPrefix(title, prefix); found && validMCPName(tool) {
			return tool, true
		}
	}
	return "", false
}

func toolInput(tc native.ToolCall) json.RawMessage {
	if len(tc.RawInput) > 0 && string(tc.RawInput) != "null" {
		return tc.RawInput
	}
	if len(tc.Args) > 0 && string(tc.Args) != "null" {
		return tc.Args
	}
	return nil
}

// mcpCall resolves both eager MCP tools and agy 1.5.26+ lazy call_mcp_tool
// envelopes ({ServerName, ToolName, Arguments}) into canonical server, tool,
// and unwrapped tool arguments.
func mcpCall(viewTitle, wireTitle, nativeName string, raw json.RawMessage) (server, tool string, args json.RawMessage, hasArgs, ok bool) {
	for _, candidate := range []string{viewTitle, wireTitle, nativeName} {
		if name, matched := mcpTool(candidate); matched {
			if len(raw) > 0 && string(raw) != "null" {
				return "miya", name, mcpArguments(raw), true, true
			}
			return "miya", name, nil, false, true
		}
	}
	if server, tool, args, matched := lazyMCPCall(wireTitle, nativeName, raw); matched {
		return server, tool, args, true, true
	}
	return "", "", nil, false, false
}

func lazyMCPCall(wireTitle, nativeName string, raw json.RawMessage) (server, tool string, args json.RawMessage, ok bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", "", nil, false
	}
	if nativeName != "" && nativeName != "call_mcp_tool" && nativeName != "Run call_mcp_tool" {
		return "", "", nil, false
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return "", "", nil, false
	}
	if nativeName == "" && wireTitle != "call_mcp_tool" && wireTitle != "Run call_mcp_tool" && !strings.HasPrefix(wireTitle, "MCP Tool ") {
		for k := range fields {
			switch k {
			case "ServerName", "ToolName", "Arguments", "toolSummary":
			default:
				return "", "", nil, false
			}
		}
	}
	if json.Unmarshal(fields["ServerName"], &server) != nil || !validMCPName(server) {
		return "", "", nil, false
	}
	if json.Unmarshal(fields["ToolName"], &tool) != nil || !validMCPName(tool) {
		return "", "", nil, false
	}
	if titled, hasPrefix := strings.CutPrefix(wireTitle, "MCP Tool "); hasPrefix && titled != tool {
		return "", "", nil, false
	}
	inner := bytes.TrimSpace(fields["Arguments"])
	switch {
	case len(inner) == 0 || string(inner) == "null":
		inner = json.RawMessage(`{}`)
	case inner[0] == '"':
		var encoded string
		if json.Unmarshal(inner, &encoded) == nil {
			if trimmed := strings.TrimSpace(encoded); strings.HasPrefix(trimmed, "{") && json.Valid([]byte(trimmed)) {
				inner = json.RawMessage(trimmed)
			}
		}
	}
	return server, tool, mcpArguments(inner), true
}

func miyaMCPTool(tool native.ToolCall) (string, bool) {
	server, name, _, _, ok := mcpCall(tool.Title, tool.Title, tool.Name, toolInput(tool))
	if !ok || server != "miya" {
		return "", false
	}
	return name, true
}

func autoPermission(policy string, tool native.ToolCall) (option string, decided bool) {
	if name, ok := miyaMCPTool(tool); ok && slices.Contains(mcpconfig.ReadOnlyTools, name) {
		return "allow_once", true
	}
	switch policy {
	case "never":
		return "allow_once", true
	case agentpolicy.Read, agentpolicy.Edit:
		if tool.Kind == "read" || tool.Kind == "search" {
			return "allow_once", true
		}
		return "reject_once", true
	case agentpolicy.Query:
		if tool.Kind == "read" || tool.Kind == "search" || tool.Kind == "fetch" {
			return "allow_once", true
		}
		return "", false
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
	kind := textutil.FirstNonEmpty(p.ToolCall.Kind, p.ToolCall.Name, "tool")
	a := interaction.Request{ID: localID, Agent: b.ID(), ProfileID: c.ThreadWithID(threadID).ProfileID, Method: "antigravity/" + kind, Category: interaction.Approval, ThreadID: p.SessionID,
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
	if p.form != nil {
		result, ok := p.form.result(response)
		if !ok {
			return false
		}
		delete(run.approvals, string(a.ID))
		b.host.RemoveRequest(a.ID)
		b.enqueueReply(run, func(client *native.Client) {
			replyForm(client, p.nativeID, result)
		})
		return true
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
	b.enqueueReply(run, func(client *native.Client) {
		replyPermission(client, p.nativeID, p.permission, option)
	})
	return true
}

// enqueueReply serializes permission and elicitation replies onto run.lastReply
// so a steer sent immediately afterwards cannot overtake the reply on ACP stdin.
func (b *Adapter) enqueueReply(run *Run, send func(*native.Client)) {
	client := run.client
	prev := run.lastReply
	done := make(chan struct{})
	run.lastReply = done
	go func() {
		defer close(done)
		if prev != nil {
			<-prev
		}
		send(client)
	}()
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
