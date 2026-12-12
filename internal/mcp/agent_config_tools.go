package mcp

import (
	"encoding/json"

	mcpproto "miya/internal/mcp/protocol"
)

func init() {
	Register(agentConfigTool, false,
		mcpproto.Tool{Name: "agent_config_read", Description: "Read the current conversation's effective model, reasoning effort, permission policy and model choices, or read the application's general settings and agent defaults.",
			InputSchema: map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{
				"scope": map[string]any{"type": "string", "enum": []string{"conversation", "application"}, "description": "Defaults to conversation"},
			}}, Annotations: mcpproto.ReadOnly},
		mcpproto.Tool{Name: "agent_config_update", Description: "Set the model and/or reasoning effort of your own conversation for subsequent ordinary turns, or reset the conversation override to the agent defaults. Read agent_config_read for supported choices first.",
			InputSchema: map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{
				"model":  map[string]any{"type": "string", "description": "Exact model value from agent_config_read"},
				"effort": map[string]any{"type": "string", "description": "Exact effort value for that model. Use an empty string for the model's default."},
				"reset":  map[string]any{"type": "boolean", "description": "Clear the conversation-specific model and effort"},
			}}, Annotations: map[string]any{"readOnlyHint": false, "idempotentHint": true, "openWorldHint": false}},
	)
}

func agentConfigTool(s *Server, name string, raw json.RawMessage) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		raw = json.RawMessage(`{}`)
	}
	var out json.RawMessage
	if err := s.CallService(mcpproto.AgentConfigOp, mcpproto.Request{Tool: name, Arguments: raw}, &out); err != nil {
		return "", err
	}
	return string(out), nil
}
