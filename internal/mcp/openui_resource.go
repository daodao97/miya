package mcp

import (
	"miya/internal/automation"
	mcpproto "miya/internal/mcp/protocol"
	"miya/internal/mcpguides"
	"miya/internal/openui"
)

const openUIGuideURI = "miya://openui/guide"

type mcpResource struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
}

type mcpResourceContent struct {
	URI      string `json:"uri"`
	MimeType string `json:"mimeType,omitempty"`
	Text     string `json:"text"`
}

var staticResources = []mcpResource{
	{
		URI:         openUIGuideURI,
		Name:        "openui-guide",
		Title:       "Miya Native Intelligent UI (OpenUI Lang 1.0) Reference",
		Description: "Exact positional component signatures, state bindings, actions, and built-in functions for rendering inline native interactive UI via ```openui blocks on Miya desktop and mobile.",
		MimeType:    "text/markdown",
	},
	{
		URI:         mcpguides.WorkspaceURI,
		Name:        "workspace-guide",
		Title:       "Miya Workspace & Read-Only Gateway Reference",
		Description: "Exact actions and parameters for miya_read (agents, tasks, projects, bots, automations, runtime, memory search, config, panels, layout) and miya_workspace (split-pane layout_control, update_ui, close_ui, follow_up).",
		MimeType:    "text/markdown",
	},
	{
		URI:         mcpguides.AutomationURI,
		Name:        "automation-guide",
		Title:       "Miya Automations & Triggers Reference",
		Description: "Exact parameters for miya_automation (create_automation, update_automation, wake_automation, report_result), including cron schedules, condition/ingress/file/after/system triggers, wake policies, and worktree options.",
		MimeType:    "text/markdown",
	},
	{
		URI:         mcpguides.ManageURI,
		Name:        "manage-guide",
		Title:       "Miya Management Gateway Reference",
		Description: "Exact parameters for miya_manage (tell_task, send_thread, cancel_task, watch_task, unwatch_task, resolve_task, delegate, remember, forget_memory, panel_control, agent_config_update, bot_rule, bot_memory_forget, remote_work).",
		MimeType:    "text/markdown",
	},
}

func listResources() map[string]any {
	return map[string]any{"resources": staticResources}
}

func readResource(uri string) (map[string]any, *mcpproto.Error) {
	var text string
	switch uri {
	case openUIGuideURI:
		text = openui.GuideMarkdown
	case mcpguides.WorkspaceURI:
		text = mcpguides.WorkspaceGuideMarkdown
	case mcpguides.AutomationURI:
		text = mcpguides.AutomationGuideMarkdown(automation.RecipeDir(), automation.RecipeHints())
	case mcpguides.ManageURI:
		text = mcpguides.ManageGuideMarkdown
	default:
		return nil, &mcpproto.Error{Code: -32002, Message: "resource not found: " + uri}
	}
	return map[string]any{
		"contents": []mcpResourceContent{
			{
				URI:      uri,
				MimeType: "text/markdown",
				Text:     text,
			},
		},
	}, nil
}
