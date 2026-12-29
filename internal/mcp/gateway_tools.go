package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	mcpproto "miya/internal/mcp/protocol"
	"miya/internal/mcpguides"
)

type gatewaySpec struct {
	name        string
	description string
	guideURI    string
	actions     []string
	actionSet   map[string]bool
	annotations map[string]any
}

var gatewaySpecs = []*gatewaySpec{
	{
		name:        "miya_read",
		description: "Read-only Miya inspection gateway (auto-approved). Pass action and optional args object. Read MCP resource miya://guide/workspace or skill miya-workspace for exact args.",
		guideURI:    mcpguides.WorkspaceURI,
		actions: []string{
			"list_agents",
			"list_tasks",
			"list_projects",
			"list_bots",
			"list_automations",
			"runtime_info",
			"search_memory",
			"agent_config_read",
			"panel_read",
			"layout_read",
		},
		annotations: mcpproto.ReadOnly,
	},
	{
		name:        "miya_workspace",
		description: "Local Miya desktop UI and reminder gateway (never edits files or runs commands). Pass action and args object. Read MCP resource miya://guide/workspace or skill miya-workspace for exact args.",
		guideURI:    mcpguides.WorkspaceURI,
		actions: []string{
			"layout_control",
			"update_ui",
			"close_ui",
			"follow_up",
		},
		annotations: map[string]any{"readOnlyHint": false, "destructiveHint": false, "openWorldHint": false},
	},
	{
		name:        "miya_automation",
		description: "Miya automations gateway (create/update/wake scheduled or triggered automations). Pass action and args object. Read MCP resource miya://guide/automation or skill miya-automation for exact args.",
		guideURI:    mcpguides.AutomationURI,
		actions: []string{
			"create_automation",
			"update_automation",
			"wake_automation",
		},
		annotations: map[string]any{"readOnlyHint": false, "destructiveHint": true, "openWorldHint": false},
	},
	{
		name:        "miya_manage",
		description: "Miya management gateway for delegation lifecycle, shared memories, terminal/browser panels, conversation config, Bot rules/memory, and paired remote computers. Pass action and args object. Read MCP resource miya://guide/manage or skill miya-manage for exact args.",
		guideURI:    mcpguides.ManageURI,
		actions: []string{
			"tell_task",
			"send_thread",
			"cancel_task",
			"watch_task",
			"unwatch_task",
			"resolve_task",
			"delegate",
			"remember",
			"forget_memory",
			"panel_control",
			"agent_config_update",
			"bot_rule",
			"bot_memory_forget",
			"remote_work",
		},
		annotations: map[string]any{"readOnlyHint": false, "destructiveHint": true, "openWorldHint": true},
	},
}

var (
	gatewaysByName    = map[string]*gatewaySpec{}
	hiddenLegacyTools = map[string]bool{}
)

func init() {
	for _, spec := range gatewaySpecs {
		spec.actionSet = make(map[string]bool, len(spec.actions))
		for _, act := range spec.actions {
			spec.actionSet[act] = true
			hiddenLegacyTools[act] = true
		}
		gatewaysByName[spec.name] = spec
		Register(gatewayTool, true, mcpproto.Tool{
			Name:        spec.name,
			Description: spec.description,
			Annotations: spec.annotations,
			InputSchema: map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []string{"action"},
				"properties": map[string]any{
					"action": map[string]any{
						"type": "string",
						"enum": spec.actions,
					},
					"args": map[string]any{
						"type":        "object",
						"description": "Action arguments object (omit when none). See " + spec.guideURI + ".",
					},
				},
			},
		})
	}
}

func gatewayTool(s *Server, name string, raw json.RawMessage) (string, error) {
	spec := gatewaysByName[name]
	if spec == nil {
		return "", fmt.Errorf("Unknown gateway %s", name)
	}
	if len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		return "", fmt.Errorf("action is required (read MCP resource %s)", spec.guideURI)
	}
	var env struct {
		Action string          `json:"action"`
		Args   json.RawMessage `json:"args"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return "", fmt.Errorf("Invalid arguments (read MCP resource %s)", spec.guideURI)
	}
	action := strings.TrimSpace(env.Action)
	if !spec.actionSet[action] {
		return "", fmt.Errorf("Unsupported action %q for %s (allowed: %s; read MCP resource %s)", action, name, strings.Join(spec.actions, ", "), spec.guideURI)
	}
	innerArgs := bytes.TrimSpace(env.Args)
	if len(innerArgs) == 0 || string(innerArgs) == "null" {
		innerArgs = json.RawMessage(`{}`)
	} else {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(innerArgs, &obj); err != nil || obj == nil {
			return "", fmt.Errorf("args must be a JSON object (read MCP resource %s for exact %s arguments)", spec.guideURI, action)
		}
	}
	inner := *s
	inner.callerTool = name
	inner.callerArgs = raw
	out, err := inner.CallTool(action, innerArgs)
	if err != nil {
		if looksLikeArgumentError(err) {
			return "", fmt.Errorf("%s (read MCP resource %s for exact %s arguments)", err.Error(), spec.guideURI, action)
		}
		return "", err
	}
	return out, nil
}

func looksLikeArgumentError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	for _, needle := range []string{
		"Invalid ",
		"INVALID_ARGUMENT",
		"Unknown argument:",
		"is required",
		"must be ",
		"Specify ",
		"Choose ",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}
