package mcp

import (
	"encoding/json"

	mcpproto "miya/internal/mcp/protocol"
)

func init() {
	Register(botTool, true,
		mcpproto.Tool{
			Name:        "list_projects",
			Description: "List registered projects on this computer: name, absolute path, active thread count, waiting count, running state, and live Git branch/dirty/ahead/behind summary. Ordinary conversations see only their own project; Bot conversations see all registered projects.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false},
			Annotations: mcpproto.ReadOnly,
		},
		mcpproto.Tool{
			Name:        "list_bots",
			Description: "List configured personal agents (Bots) on this computer: id, name, agent, paused state and purpose from SOUL.md.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false},
			Annotations: mcpproto.ReadOnly,
		},
		mcpproto.Tool{
			Name:        "bot_memory_forget",
			Description: "Remove lines matching a fact from this Bot's MEMORY.md, saving an Undo snapshot first. Only callable from a Bot conversation.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"fact": map[string]any{"type": "string", "minLength": 1, "maxLength": 500, "description": "Distinctive text of the MEMORY.md line to remove"},
				},
				"required":             []string{"fact"},
				"additionalProperties": false,
			},
			Annotations: map[string]any{"readOnlyHint": false, "destructiveHint": false, "openWorldHint": false},
		},
		mcpproto.Tool{
			Name:        "bot_rule",
			Description: "List, add, or remove standing preference rules in this Bot's RULES.md. Call with action=\"add\" when the owner states an ongoing preference ('from now on…', 'always…') and confirm concisely what was saved. Only callable from a Bot conversation.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action":   map[string]any{"type": "string", "enum": []string{"list", "add", "remove"}, "description": "Operation to perform on standing rules"},
					"rule":     map[string]any{"type": "string", "minLength": 1, "maxLength": 400, "description": "One concise plain sentence when action is add"},
					"selector": map[string]any{"type": "string", "minLength": 1, "maxLength": 400, "description": "1-based rule number (e.g. '1') or distinctive text when action is remove"},
				},
				"required":             []string{"action"},
				"additionalProperties": false,
			},
			Annotations: map[string]any{"readOnlyHint": false, "destructiveHint": false, "openWorldHint": false},
		},
	)
}

func botTool(s *Server, name string, raw json.RawMessage) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		raw = json.RawMessage(`{}`)
	}
	var result json.RawMessage
	if err := s.CallService("mcpBot", mcpproto.Request{Workspace: s.Workspace(), Tool: name, Arguments: raw}, &result); err != nil {
		return "", err
	}
	return string(result), nil
}
