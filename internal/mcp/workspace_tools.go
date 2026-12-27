package mcp

import (
	"encoding/json"

	mcpproto "miya/internal/mcp/protocol"
)

func init() {
	Register(remoteWorkTool, true, mcpproto.Tool{
		Name: mcpproto.RemoteWorkTool,
		Description: "Work on a paired Miya computer using this conversation's agent. Use when the user asks to work on that computer. " +
			"List workspaces, then list projects using the workspace ID returned. Use the exact remote project path. " +
			"Remote files and commands must use this tool. The agent's built-in shell and file tools still address its own machine. Writes and commands require confirmation.",
		InputSchema: map[string]any{
			"type": "object", "required": []string{"action"}, "additionalProperties": false,
			"properties": map[string]any{
				"action":    map[string]any{"type": "string", "enum": []string{"workspaces", "projects", "list", "read", "write", "run"}},
				"workspace": map[string]any{"type": "string", "description": "Paired workspace ID from workspaces"},
				"project":   map[string]any{"type": "string", "description": "Exact project path from projects, required for list, read, write and run"},
				"path":      map[string]any{"type": "string", "description": "Project-relative file for read/write or optional directory for list/run"},
				"text":      map[string]any{"type": "string", "description": "Entire new file content for write, possibly empty"},
				"argv":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Executable and arguments for run"},
			},
		},
		Annotations: map[string]any{"readOnlyHint": false, "destructiveHint": true, "openWorldHint": true},
	})
}

func remoteWorkTool(s *Server, name string, raw json.RawMessage) (string, error) {
	var result json.RawMessage
	err := s.CallService(mcpproto.RemoteWorkOp, mcpproto.Request{Tool: name, Arguments: raw}, &result)
	return string(result), err
}
