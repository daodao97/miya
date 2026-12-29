package presentation

import (
	"encoding/json"
	"regexp"
	"strings"

	"miya/internal/chat/model"
	dg "miya/internal/delegation"
	"miya/internal/textutil"
)

// A follow-up gets its own request ID and fixed result even though it
// reuses the worker session. Ordinary messages and reads stay in activity.
func IsDelegationCall(m model.Message) bool {
	switch miyaTool(m) {
	case "start_task", "tell_task":
		return true
	case "miya_manage":
		_, _, ok := delegationInvocation(m)
		return ok
	}
	return false
}

// delegationInvocation returns the effective delegation tool name and its
// unwrapped arguments for both direct start_task/tell_task calls and gateway
// miya_manage(action="tell_task", args={...}) calls.
func delegationInvocation(m model.Message) (string, json.RawMessage, bool) {
	switch miyaTool(m) {
	case "start_task", "tell_task":
		call, ok := ToolCall(m)
		if !ok {
			return "", nil, false
		}
		return call.Name, call.Arguments, true
	case "miya_manage":
		call, ok := ToolCall(m)
		if !ok {
			return "", nil, false
		}
		var env struct {
			Action string          `json:"action"`
			Args   json.RawMessage `json:"args"`
		}
		if json.Unmarshal(call.Arguments, &env) != nil || strings.TrimSpace(env.Action) != "tell_task" {
			return "", nil, false
		}
		return "tell_task", env.Args, true
	}
	return "", nil, false
}

// miyaTool names a Miya MCP call without decoding its arguments; it runs for
// every tool row on every frame.
func miyaTool(m model.Message) string {
	if m.Role != "tool" && m.Role != "activity" {
		return ""
	}
	switch strings.ToLower(m.Kind) {
	case "mcptoolcall":
		if m.Item != nil && m.Item.Server == "miya" {
			return m.Item.Tool
		}
	case "claudetool":
		name, _, _ := strings.Cut(m.Content, "\n")
		if tool, ok := strings.CutPrefix(strings.TrimSpace(name), "mcp__miya__"); ok {
			return tool
		}
	}
	return ""
}

func DelegationCall(m model.Message) (requestID string, card model.DelegationCard, ok bool) {
	_, rawArgs, ok := delegationInvocation(m)
	if !ok {
		return "", card, false
	}
	var args struct {
		RequestID string `json:"request_id"`
		Title     string `json:"title"`
		Task      string `json:"task"`
		Agent     string `json:"agent"`
		Thread    string `json:"thread_id"`
	}
	_ = json.Unmarshal(rawArgs, &args)
	card.Title = textutil.ClipRunes(textutil.FirstNonEmpty(args.Title, textutil.FirstLine(args.Task)), 120)
	card.Request = textutil.ClipRunes(strings.TrimSpace(args.Task), 1600)
	if ref, valid := model.ParseThreadURL(args.Thread); valid {
		card.Agent = model.AgentName(ref.Backend)
	} else if agent := model.NormalizeAgentID(args.Agent); agent != "" {
		card.Agent = model.AgentName(agent)
	}
	switch m.Status {
	case "inProgress", "in_progress", "running":
		card.State = string(dg.Starting)
	case "failed", "interrupted":
		card.State = m.Status
		// Keep rejection details available when Miya did not create a task.
		card.Detail = failureText(m.Content)
	}
	return args.RequestID, card, true
}

// DelegationRead returns the task a completed read_task call fetched.
func DelegationRead(m model.Message) (string, bool) {
	if miyaTool(m) != "read_task" || m.Status != "completed" {
		return "", false
	}
	call, _ := ToolCall(m)
	var args struct {
		TaskID string `json:"task_id"`
	}
	if json.Unmarshal(call.Arguments, &args) != nil || args.TaskID == "" {
		return "", false
	}
	return args.TaskID, true
}

// FoldedDelegationRead is a read_task call the timeline merged into the
// receipt it followed.
func FoldedDelegationRead(m model.Message) bool {
	return (m.Role == "tool" || m.Role == "activity") && len(m.Delegations) == 1 && m.Delegations[0].Read
}

// failureText prefers the message of a structured tool error over its JSON.
func failureText(content string) string {
	content = strings.TrimSpace(content)
	var payload struct {
		Message string          `json:"message"`
		Error   json.RawMessage `json:"error"`
	}
	if json.Unmarshal([]byte(content), &payload) == nil {
		var text string
		var nested struct {
			Message string `json:"message"`
		}
		switch {
		case payload.Message != "":
			content = payload.Message
		case json.Unmarshal(payload.Error, &text) == nil && text != "":
			content = text
		case json.Unmarshal(payload.Error, &nested) == nil && nested.Message != "":
			content = nested.Message
		}
	}
	return textutil.ClipRunes(strings.TrimSpace(content), 1600)
}

var delegationNoticeItem = regexp.MustCompile(`(?m)^- ([\s\S]*?): (completed|failed|interrupted) \(task_id: (task-[0-9a-f]{32}), session: ([^\n]*)\)$`)

// DelegationReceipts reads the task references from native continuation prompts.
func DelegationReceipts(m model.Message) []model.DelegationCard {
	if m.Role != "user" || !strings.HasPrefix(m.Content, model.DelegationNoticeHeading+" ") {
		return nil
	}
	var receipts []model.DelegationCard
	for _, match := range delegationNoticeItem.FindAllStringSubmatch(m.Content, -1) {
		card := model.DelegationCard{TaskID: match[3], Title: textutil.ClipRunes(match[1], 120), State: match[2]}
		if ref, ok := model.ParseThreadURL(match[4]); ok {
			card.Thread, card.Agent = ref.URL(), model.AgentName(ref.Backend)
		}
		receipts = append(receipts, card)
	}
	return receipts
}

// DelegationResults falls back to the native receipt while working offline
// with history recorded before the service supplied the result preview.
func DelegationResults(m model.Message) []model.DelegationCard {
	if len(m.Delegations) > 0 {
		return m.Delegations
	}
	return DelegationReceipts(m)
}
