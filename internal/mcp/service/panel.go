package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	agentpolicy "miya/internal/agent/policy"
	"miya/internal/interaction"
	"strings"

	mcpproto "miya/internal/mcp/protocol"
	svcproto "miya/internal/service/protocol"
)

func (api *Service) Panel(ctx context.Context, op string, r mcpproto.Request) (any, error) {
	var action svcproto.PanelAction
	decoder := json.NewDecoder(bytes.NewReader(r.Arguments))
	decoder.DisallowUnknownFields()
	if len(r.Arguments) > 80<<10 || decoder.Decode(&action) != nil || decoder.Decode(new(any)) != io.EOF ||
		len(action.Text) > 64<<10 || len(action.URL) > 4096 || len(action.ExpectedURL) > 4096 || len(action.Selector) > 4096 || len(action.Panel) > 128 {
		return nil, errors.New("Invalid panel arguments")
	}
	var tool string
	switch action.Action {
	case "list", "terminal_read", "browser_read":
		tool = "panel_read"
	case "open", "select", "close", "terminal_send", "browser_navigate", "browser_reload", "browser_back", "browser_forward", "browser_click", "browser_fill":
		tool = "panel_control"
	}
	if tool == "" || tool != r.Tool || (tool == "panel_read") != (op == mcpproto.PanelOp) || (action.Action != "open" && action.Action != "list" && action.Panel == "") {
		return nil, errors.New("Invalid panel action or missing panel ID")
	}
	if (action.Action == "browser_click" || action.Action == "browser_fill") && (strings.TrimSpace(action.Selector) == "" || action.ExpectedURL == "") {
		return nil, errors.New("A CSS selector and the expected page URL are required")
	}
	caller, call, err := api.CallerWithArguments(r.Tool, r.Arguments)
	if err != nil {
		return nil, err
	}
	if caller.StopRequested || caller.ReadOnly || caller.Automation != "" || agentpolicy.Unattended(caller.PermissionPolicy) {
		return nil, errors.New("Panel tools are available in interactive conversations")
	}
	dispatch := svcproto.PanelDispatch{Request: svcproto.PanelRequest{Thread: caller.ID, PanelAction: action}}
	if agentpolicy.Normalize(caller.PermissionPolicy) != "never" {
		var detail string
		switch action.Action {
		case "terminal_send":
			detail = fmt.Sprintf("Send input to the workspace terminal:\n%q", action.Text)
		case "browser_click", "browser_fill":
			detail = fmt.Sprintf("Perform %s in Miya's browser.\nPage: %s\nSelector: %q", action.Action, action.ExpectedURL, action.Selector)
		}
		if detail != "" {
			scope := interaction.ScopeKey("panel", caller.ID, action.Panel, action.Action)
			if !api.host.RememberedApprovalScope(scope) {
				dispatch.Approval = func() func() error {
					if api.host.RememberedApprovalScope(scope) {
						return func() error { return nil }
					}
					id, ch := api.host.AskUserScoped(caller, "Allow Miya panel action?", detail, scope)
					return func() error {
						if !api.host.WaitUserContext(ctx, id, ch) {
							return errors.New("The panel action was canceled or declined")
						}
						_, err := api.host.OnMain(func() (any, error) {
							active, item, err := api.CallerWithArguments(r.Tool, r.Arguments)
							if err != nil || active.ID != caller.ID || item.ID != call.ID || active.StopRequested {
								return nil, errors.New("The panel action is no longer active")
							}
							return nil, ctx.Err()
						})
						return err
					}
				}
			}
		}
	}
	return dispatch, nil
}
