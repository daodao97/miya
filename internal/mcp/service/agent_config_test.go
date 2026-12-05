package service_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"miya/internal/chat/model"
	"miya/internal/delegation/coordinator"
	mcpproto "miya/internal/mcp/protocol"
	"miya/internal/mcp/service"
	svcproto "miya/internal/service/protocol"
)

type configHost struct {
	snapshotHost
	botID     string
	appConfig any
	lastAgent *mcpproto.AgentConfigChange
}

func (h *configHost) Collaboration() *coordinator.Coordinator { return nil }
func (h *configHost) ThreadBot(model.Thread) (string, string) { return h.botID, "" }
func (h *configHost) ApplicationConfig() any                  { return h.appConfig }
func (h *configHost) AgentConfig(_ model.Thread, change *mcpproto.AgentConfigChange) (any, error) {
	h.lastAgent = change
	return map[string]any{"ok": true}, nil
}

func TestAgentConfigReadAndUpdateBoundaries(t *testing.T) {
	h := &configHost{appConfig: map[string]any{"scope": "application"}}
	api := service.New(h)
	call := func(tool, args string) (any, error) {
		raw := json.RawMessage(args)
		h.threads = []model.Thread{{
			ID: 5,
			Messages: []model.Message{{
				ID: 1, Role: "tool", Kind: "claudeTool", Status: "inProgress",
				Content: "mcp__miya__" + tool + "\n" + args,
			}},
		}}
		return api.Handle(mcpproto.AgentConfigOp, mcpproto.Request{Tool: tool, Arguments: raw})
	}

	if _, err := call("agent_config_read", `{}`); err != nil || h.lastAgent != nil {
		t.Fatalf("default conversation read failed: %v", err)
	}
	res, err := call("agent_config_read", `{"scope":"application"}`)
	if err != nil || res.(map[string]any)["scope"] != "application" {
		t.Fatalf("application scope read failed: %v %+v", res, err)
	}
	if _, err := call("agent_config_read", `{"scope":"other"}`); err == nil {
		t.Fatal("unknown scope accepted")
	}

	// Reject ambiguous reset + model/effort or empty update.
	for _, bad := range []string{`{}`, `{"reset":true,"model":"o3"}`, `{"reset":true,"effort":"high"}`} {
		if _, err := call("agent_config_update", bad); err == nil {
			t.Fatalf("invalid update accepted: %s", bad)
		}
	}

	// Valid update succeeds in interactive conversation.
	if _, err := call("agent_config_update", `{"model":"gpt-5","effort":"high"}`); err != nil || h.lastAgent == nil || *h.lastAgent.Model != "gpt-5" {
		t.Fatalf("valid update failed: %v %+v", err, h.lastAgent)
	}

	// Non-interactive conversations (read-only, stopping, automation, bot) are rejected.
	rejectCases := []struct {
		name  string
		setup func(*model.Thread, *configHost)
	}{
		{"read_only", func(th *model.Thread, _ *configHost) { th.ReadOnly = true }},
		{"stop_requested", func(th *model.Thread, _ *configHost) { th.StopRequested = true }},
		{"automation", func(th *model.Thread, _ *configHost) { th.Automation = "auto-1" }},
		{"bot", func(_ *model.Thread, ch *configHost) { ch.botID = "bot-1" }},
	}
	for _, tc := range rejectCases {
		h.botID = ""
		raw := json.RawMessage(`{"reset":true}`)
		th := model.Thread{
			ID: 9,
			Messages: []model.Message{{
				ID: 1, Role: "tool", Kind: "claudeTool", Status: "inProgress",
				Content: "mcp__miya__agent_config_update\n" + string(raw),
			}},
		}
		tc.setup(&th, h)
		h.threads = []model.Thread{th}
		if _, err := api.Handle(mcpproto.AgentConfigOp, mcpproto.Request{Tool: "agent_config_update", Arguments: raw}); err == nil || !strings.Contains(err.Error(), "interactive") {
			t.Fatalf("%s: expected interactive-only rejection, got %v", tc.name, err)
		}
	}
}

func TestPanelRejectsNonInteractiveAndGatesTerminalSend(t *testing.T) {
	h := &configHost{}
	api := service.New(h)
	raw := json.RawMessage(`{"action":"terminal_send","panel":"term/1","text":"ls\r"}`)

	// Non-interactive callers cannot use panel tools.
	for _, tc := range []struct {
		name  string
		setup func(*model.Thread, *configHost)
	}{
		{"read_only", func(th *model.Thread, _ *configHost) { th.ReadOnly = true }},
		{"stop_requested", func(th *model.Thread, _ *configHost) { th.StopRequested = true }},
		{"automation", func(th *model.Thread, _ *configHost) { th.Automation = "auto-1" }},
		{"bot", func(_ *model.Thread, ch *configHost) { ch.botID = "bot-1" }},
		{"unattended_edit", func(th *model.Thread, _ *configHost) { th.PermissionPolicy = "edit" }},
	} {
		h.botID = ""
		th := model.Thread{
			ID: 11, PermissionPolicy: "never",
			Messages: []model.Message{{
				ID: 1, Role: "tool", Kind: "claudeTool", Status: "inProgress",
				Content: "mcp__miya__panel_control\n" + string(raw),
			}},
		}
		tc.setup(&th, h)
		h.threads = []model.Thread{th}
		if _, err := api.Panel(context.Background(), mcpproto.PanelControlOp, mcpproto.Request{Tool: "panel_control", Arguments: raw}); err == nil || !strings.Contains(err.Error(), "interactive") {
			t.Fatalf("%s: expected interactive-only panel rejection, got %v", tc.name, err)
		}
	}

	// Interactive terminal_send requires user approval unless permissionPolicy is "never".
	h.botID = ""
	h.threads = []model.Thread{{
		ID: 12, PermissionPolicy: "on-request",
		Messages: []model.Message{{
			ID: 1, Role: "tool", Kind: "claudeTool", Status: "inProgress",
			Content: "mcp__miya__panel_control\n" + string(raw),
		}},
	}}
	res, err := api.Panel(context.Background(), mcpproto.PanelControlOp, mcpproto.Request{Tool: "panel_control", Arguments: raw})
	dispatch, ok := res.(svcproto.PanelDispatch)
	if err != nil || !ok || dispatch.Approval == nil {
		t.Fatalf("terminal_send under on-request must require approval: %+v, %v", res, err)
	}
}
