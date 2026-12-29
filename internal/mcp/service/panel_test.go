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

func TestLayoutValidatesCallerAndActions(t *testing.T) {
	h := &panelCallerHost{}
	h.threads = []model.Thread{{ID: 8, PermissionPolicy: "on-request"}}
	api := service.New(h)

	// layout_read dispatches with Action="read" and no approval gate.
	readRaw := json.RawMessage(`{}`)
	h.threads[0].Messages = []model.Message{{ID: 1, Role: "tool", Kind: "claudeTool", Status: "inProgress", Content: "mcp__miya__layout_read\n{}"}}
	res, err := api.Layout(context.Background(), mcpproto.LayoutOp, mcpproto.Request{Tool: "layout_read", Arguments: readRaw})
	dispatch, ok := res.(svcproto.PanelDispatch)
	if err != nil || !ok || dispatch.Request.Thread != 8 || dispatch.Request.Layout == nil || dispatch.Request.Layout.Action != "read" || dispatch.Approval != nil {
		t.Fatalf("unexpected layout_read dispatch: %+v, err=%v", res, err)
	}

	// layout_control validates bounds and never asks for approval (non-destructive view layout).
	gridRaw := json.RawMessage(`{"action":"grid","rows":2,"cols":2}`)
	h.threads[0].Messages = []model.Message{{ID: 2, Role: "tool", Kind: "claudeTool", Status: "inProgress", Content: "mcp__miya__layout_control\n" + string(gridRaw)}}
	res, err = api.Layout(context.Background(), mcpproto.LayoutControlOp, mcpproto.Request{Tool: "layout_control", Arguments: gridRaw})
	dispatch, ok = res.(svcproto.PanelDispatch)
	if err != nil || !ok || dispatch.Request.Layout == nil || dispatch.Request.Layout.Action != "grid" || dispatch.Request.Layout.Rows != 2 || dispatch.Request.Layout.Cols != 2 || dispatch.Approval != nil {
		t.Fatalf("unexpected layout_control dispatch: %+v, err=%v", res, err)
	}

	// Invalid grid bounds and unknown actions are rejected.
	if _, err := api.Layout(context.Background(), mcpproto.LayoutControlOp, mcpproto.Request{Tool: "layout_control", Arguments: json.RawMessage(`{"action":"grid","rows":9,"cols":2}`)}); err == nil {
		t.Fatalf("expected invalid grid bounds error")
	}
	if _, err := api.Layout(context.Background(), mcpproto.LayoutControlOp, mcpproto.Request{Tool: "layout_control", Arguments: json.RawMessage(`{"action":"swap","pane":1,"target_pane":1}`)}); err == nil {
		t.Fatalf("expected invalid swap identical panes error")
	}

	// Thin gateway dispatch verifies CallerTool + CallerArguments against the transcript.
	gwOuter := json.RawMessage(`{"action":"layout_control","args":{"action":"grid","rows":2,"cols":2}}`)
	h.threads[0].Messages = []model.Message{{ID: 3, Role: "tool", Kind: "claudeTool", Status: "inProgress", Content: "mcp__miya__miya_workspace\n" + string(gwOuter)}}
	res, err = api.Layout(context.Background(), mcpproto.LayoutControlOp, mcpproto.Request{
		Tool:            "layout_control",
		Arguments:       gridRaw,
		CallerTool:      "miya_workspace",
		CallerArguments: gwOuter,
	})
	dispatch, ok = res.(svcproto.PanelDispatch)
	if err != nil || !ok || dispatch.Request.Thread != 8 || dispatch.Request.Layout == nil || dispatch.Request.Layout.Action != "grid" {
		t.Fatalf("gateway layout_control dispatch failed: %+v, err=%v", res, err)
	}
}
