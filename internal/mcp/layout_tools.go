package mcp

import (
	"encoding/json"

	mcpproto "miya/internal/mcp/protocol"
)

func init() {
	Register(layoutTool, false, mcpproto.Tool{
		Name:        "layout_read",
		Description: "Inspect the Miya desktop window's tiled split-pane workspace: layout mode (single, tiled, or delegation), active and zoomed pane IDs, and every open pane's conversation link, title, agent, busy state, and delegated role.",
		Annotations: mcpproto.ReadOnly,
		InputSchema: map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"properties":           map[string]any{},
		},
	})
	Register(layoutTool, false, mcpproto.Tool{
		Name: "layout_control",
		Description: "Arrange the Miya desktop window's multi-pane split workspace. Split a pane right or down (optionally opening an existing miya:// conversation), open a conversation in a split pane, set up a master-detail delegation layout (main conversation on the left, subtasks stacked on the right), apply a rows×cols grid, focus/swap/zoom/close a pane, or return to single-pane mode. Never edits files or runs commands.",
		Annotations: map[string]any{"readOnlyHint": false, "destructiveHint": false, "openWorldHint": false},
		InputSchema: map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"action"},
			"properties": map[string]any{
				"action": map[string]any{
					"type": "string",
					"enum": []string{
						"split_right",
						"split_down",
						"open_split",
						"delegation_layout",
						"grid",
						"focus",
						"swap",
						"zoom",
						"close",
						"single",
					},
				},
				"pane":        map[string]any{"type": "integer", "minimum": 1, "description": "Target pane ID from layout_read (defaults to active pane)"},
				"target_pane": map[string]any{"type": "integer", "minimum": 1, "description": "Second pane ID for swap"},
				"thread":      map[string]any{"type": "string", "description": "Full miya:// session link from list_threads or start_task"},
				"threads": map[string]any{
					"type":        "array",
					"maxItems":    4,
					"items":       map[string]any{"type": "string"},
					"description": "Full miya:// session links for delegation_layout right-hand stack (omit to use active delegated subtasks)",
				},
				"rows":  map[string]any{"type": "integer", "minimum": 1, "maximum": 3, "description": "Grid row count (1–3) for grid action"},
				"cols":  map[string]any{"type": "integer", "minimum": 1, "maximum": 4, "description": "Grid column count (1–4) for grid action"},
				"ratio": map[string]any{"type": "number", "minimum": 0.15, "maximum": 0.85, "description": "Optional primary column ratio (0.15–0.85) for delegation_layout"},
				"zoom":  map[string]any{"type": "boolean", "description": "For zoom action: true to zoom pane, false to restore split layout (omit to toggle)"},
			},
		},
	})
}

func layoutTool(s *Server, name string, raw json.RawMessage) (string, error) {
	var out json.RawMessage
	op := mcpproto.LayoutOp
	if name == "layout_control" {
		op = mcpproto.LayoutControlOp
	}
	if len(raw) == 0 || string(raw) == "null" {
		raw = json.RawMessage(`{}`)
	}
	if err := s.CallService(op, mcpproto.Request{Tool: name, Arguments: raw}, &out); err != nil {
		return "", err
	}
	return string(out), nil
}
