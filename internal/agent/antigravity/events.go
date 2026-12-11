package antigravity

import (
	"encoding/json"
	"fmt"
	"strings"

	"miya/internal/agent/antigravity/native"
	"miya/internal/chat/model"
	"miya/internal/memory"
)

type projection struct {
	prefix    string
	serial    int
	openKey   string
	openIndex int
	items     map[string]int
}

func (p *projection) apply(messages *[]model.Message, u native.Update, now int64, nextID func() int) {
	switch u.Type {
	case "user_message_chunk", "agent_message_chunk", "agent_thought_chunk":
		text := contentText(u.Content)
		if text == "" {
			return
		}
		// Older peers omit message IDs. For those peers, only contiguous
		// chunks of the same role are part of the same block.
		key := u.Type + ":" + u.MessageID
		if p.openKey != key {
			p.completeChunk(*messages, now)
		}
		i, exists := p.items[key]
		if u.MessageID == "" {
			i, exists = p.openIndex, p.openKey == key
		}
		if exists && i < len(*messages) {
			// A peer can resume a known message ID after a tool, plan, or
			// another chunk. Reopen the same item while it receives text.
			p.openKey, p.openIndex = key, i
			m := &(*messages)[i]
			m.Status, m.CompletedAtMs = "inProgress", 0
			m.Content += text
			view := *m.Presentation
			view.Content = m.Content
			m.Presentation = &view
			return
		}
		role, kind := "assistant", "agentMessage"
		view := model.MessagePresentation{Content: text, Format: "markdown"}
		switch u.Type {
		case "user_message_chunk":
			role, kind = "user", ""
			delete(p.items, "plan")
		case "agent_thought_chunk":
			role, kind = "activity", "reasoning"
			view.Icon = "bulb"
		}
		p.serial++
		p.openKey, p.openIndex = key, len(*messages)
		if u.MessageID != "" {
			if p.items == nil {
				p.items = map[string]int{}
			}
			p.items[key] = p.openIndex
		}
		*messages = append(*messages, model.Message{ID: nextID(), ItemID: fmt.Sprintf("%s:chunk:%d", p.prefix, p.serial),
			Role: role, Kind: kind, Content: text, Presentation: &view, Status: "inProgress", SentAtMs: now, StartedAtMs: now})
	case "tool_call", "tool_call_update":
		p.completeChunk(*messages, now)
		if u.ID == "" {
			return
		}
		m := p.item(messages, "tool:"+u.ID, "tool", now, nextID)
		view := *m.Presentation
		if u.ToolCall.Title != "" {
			view.Title = u.ToolCall.Title
		} else if view.Title == "" {
			if summary := rawInputSummary(u.RawInput); summary != "" {
				view.Title = summary
			}
		}
		if u.Kind != "" {
			switch u.Kind {
			case "execute":
				view.Icon, view.Action = "terminal-2", "execute"
			case "edit", "delete", "move":
				view.Icon, view.Action = "file", "edit"
			case "read":
				view.Icon, view.Action = "file-text", "read"
			case "search":
				view.Icon, view.Action = "search", "search"
			case "fetch":
				view.Icon, view.Action = "globe", "search"
			case "list":
				view.Icon, view.Action = "folder", "list"
			}
		}
		for _, loc := range u.ToolCall.Locations {
			view.Paths = appendUniquePath(view.Paths, loc.Path)
		}
		if u.ToolCall.Content != nil {
			view.Content, view.Changes = "", nil
			for _, c := range u.ToolCall.Content {
				if c.Type == "diff" {
					old := ""
					if c.OldText != nil {
						old = *c.OldText
					}
					view.Changes = append(view.Changes, model.PresentedFileChange{
						Path: c.Path, Diff: diffLines(old, c.NewText),
					})
					view.Paths = appendUniquePath(view.Paths, c.Path)
					continue
				}
				if text := contentText(c); text != "" {
					if view.Content != "" {
						view.Content += "\n"
					}
					view.Content += text
				}
			}
			if len(view.Changes) > 0 {
				view.Format = "files"
				if view.Action == "" {
					view.Action = "edit"
				}
			} else if view.Format == "files" {
				view.Format = "text"
			}
		} else if len(u.RawOutput) > 0 && string(u.RawOutput) != "null" {
			view.Content = string(u.RawOutput)
		} else if view.Content == "" && len(u.RawInput) > 0 && string(u.RawInput) != "null" {
			view.Content = string(u.RawInput)
		}
		m.Presentation = &view
		if name, ok := mcpTool(view.Title); ok && len(u.RawInput) > 0 && string(u.RawInput) != "null" {
			m.Kind = "mcpToolCall"
			m.Item = &model.Activity{Server: "miya", Tool: name, Arguments: mcpArguments(u.RawInput)}
		}
		m.Content = view.Content
		switch u.Status {
		case "completed", "failed":
			m.Status, m.CompletedAtMs = u.Status, now
		case "pending", "in_progress":
			m.Status, m.CompletedAtMs = "inProgress", 0
		}
	case "plan":
		p.completeChunk(*messages, now)
		m := p.item(messages, "plan", "plan", now, nextID)
		view := model.MessagePresentation{Title: tr("Plan"), Format: "text"}
		allTerminal := len(u.Entries) > 0
		for _, entry := range u.Entries {
			status := normalizePlanStatus(entry.Status)
			if status != "completed" && status != "skipped" && status != "failed" {
				allTerminal = false
			}
			view.Plan = append(view.Plan, model.PresentedPlanStep{Step: entry.Content, Status: status})
		}
		m.Presentation = &view
		if allTerminal {
			m.Status, m.CompletedAtMs = "completed", now
		} else {
			m.Status, m.CompletedAtMs = "inProgress", 0
		}
	}
}

func normalizePlanStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "in_progress", "inprogress":
		return "inProgress"
	case "done", "completed":
		return "completed"
	case "skipped":
		return "skipped"
	case "failed":
		return "failed"
	default:
		return "pending"
	}
}

func rawInputSummary(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var args map[string]any
	if json.Unmarshal(raw, &args) != nil {
		return ""
	}
	for _, key := range []string{"toolSummary", "toolAction", "description"} {
		if s, ok := args[key].(string); ok {
			if s = strings.TrimSpace(s); s != "" {
				return s
			}
		}
	}
	return ""
}

func appendUniquePath(paths []string, p string) []string {
	p = strings.TrimSpace(p)
	if p == "" {
		return paths
	}
	for _, existing := range paths {
		if existing == p {
			return paths
		}
	}
	return append(paths, p)
}

// AGY includes toolSummary in the ACP activity and strips it before tools/call.
func mcpArguments(raw json.RawMessage) json.RawMessage {
	var args map[string]json.RawMessage
	if err := json.Unmarshal(raw, &args); err != nil || args["toolSummary"] == nil {
		return raw
	}
	delete(args, "toolSummary")
	encoded, _ := json.Marshal(args)
	return encoded
}

func (p *projection) completeChunk(messages []model.Message, now int64) {
	if p.openKey == "" {
		return
	}
	if p.openIndex < len(messages) {
		m := &messages[p.openIndex]
		m.Status, m.CompletedAtMs = "completed", now
	}
	p.openKey = ""
}

func (p *projection) item(messages *[]model.Message, key, kind string, now int64, nextID func() int) *model.Message {
	if p.items == nil {
		p.items = map[string]int{}
	}
	if i, ok := p.items[key]; ok {
		return &(*messages)[i]
	}
	i := len(*messages)
	p.items[key] = i
	*messages = append(*messages, model.Message{ID: nextID(), ItemID: p.prefix + ":" + key, Role: "activity",
		Kind: kind, Status: "inProgress", StartedAtMs: now, SentAtMs: now, Presentation: &model.MessagePresentation{Format: "text"}})
	return &(*messages)[i]
}

func contentText(c native.Content) string {
	if c.Content != nil {
		return contentText(*c.Content)
	}
	if c.Resource != nil {
		return c.Resource.Text
	}
	return c.Text
}

func finishMessages(messages []model.Message, status string, now int64) {
	for i := range messages {
		if messages[i].Status == "inProgress" {
			messages[i].Status, messages[i].CompletedAtMs = status, now
		}
	}
}

func finishHistory(messages []model.Message) {
	finishMessages(messages, "completed", 0)
	for i := range messages {
		m := &messages[i]
		if m.Role != "user" {
			continue
		}
		m.Content = strings.TrimSpace(memory.StripLegacyContact(memory.StripContext(m.Content)))
		own, _ := model.SplitReferenceContext(m.Content)
		m.Parts = model.MessageParts(own)
		m.Presentation = nil
	}
}

func diffLines(old, current string) string {
	var out strings.Builder
	for _, revision := range []struct{ sign, text string }{{"-", old}, {"+", current}} {
		if revision.text == "" {
			continue
		}
		for _, line := range strings.Split(strings.TrimSuffix(revision.text, "\n"), "\n") {
			out.WriteString(revision.sign)
			out.WriteString(line)
			out.WriteByte('\n')
		}
	}
	return out.String()
}

func applyUsageUpdate(t *model.Thread, u native.Update) {
	if u.Used > 0 {
		t.Tokens = u.Used
	} else if u.TotalTokens > 0 {
		t.Tokens = u.TotalTokens
	} else if u.Usage != nil && u.Usage.TotalTokens > 0 {
		t.Tokens = u.Usage.TotalTokens
	}
	out := u.OutputTokens + u.ThoughtTokens
	if u.Usage != nil {
		if n := u.Usage.OutputTokens + u.Usage.ThoughtTokens; n > out {
			out = n
		}
	}
	if out <= 0 {
		return
	}
	if t.TurnOutputTokens != nil {
		out += *t.TurnOutputTokens
	}
	t.TurnOutputTokens = new(out)
}
