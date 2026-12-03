package service_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"miya/internal/chat/model"
	mcpproto "miya/internal/mcp/protocol"
	"miya/internal/mcp/service"
	svcproto "miya/internal/service/protocol"
)

type panelCallerHost struct{ snapshotHost }

func (*panelCallerHost) ThreadBot(model.Thread) (string, string) { return "", "" }

func TestPanelUsesVerifiedCallerAndRequiresCurrentBrowserURL(t *testing.T) {
	h := &panelCallerHost{}
	h.threads = []model.Thread{{ID: 8, PermissionPolicy: "never"}}
	api := service.New(h)
	raw := json.RawMessage(`{"action":"browser_click","panel":"window/2","selector":"#continue","expected_url":"https://example.com/"}`)
	r := mcpproto.Request{Tool: "panel_control", Arguments: raw}
	if _, err := api.Panel(context.Background(), mcpproto.PanelControlOp, r); err == nil || !strings.Contains(err.Error(), mcpproto.CallerUnknown) {
		t.Fatalf("unverified caller accepted: %v", err)
	}
	h.threads[0].Messages = []model.Message{{ID: 4, Role: "tool", Kind: "claudeTool", Status: "inProgress", Content: "mcp__miya__panel_control\n" + string(raw)}}
	result, err := api.Panel(context.Background(), mcpproto.PanelControlOp, r)
	dispatch, ok := result.(svcproto.PanelDispatch)
	if err != nil || !ok || dispatch.Request.Thread != 8 || dispatch.Approval != nil {
		t.Fatalf("wrong panel dispatch: %+v, %v", result, err)
	}
	h.threads[0].PermissionPolicy = "on-request"
	result, err = api.Panel(context.Background(), mcpproto.PanelControlOp, r)
	dispatch, ok = result.(svcproto.PanelDispatch)
	if err != nil || !ok || dispatch.Approval == nil {
		t.Fatalf("controlled browser write should require confirmation: %+v, %v", result, err)
	}
	r.Arguments = json.RawMessage(`{"action":"browser_click","panel":"window/2","selector":"#continue"}`)
	if _, err := api.Panel(context.Background(), mcpproto.PanelControlOp, r); err == nil || !strings.Contains(err.Error(), "expected page URL") {
		t.Fatalf("missing page URL accepted: %v", err)
	}
}
