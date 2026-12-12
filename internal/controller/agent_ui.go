package controller

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	agentpolicy "miya/internal/agent/policy"
	"miya/internal/agentui"
	"miya/internal/async"
	"miya/internal/chat/model"
	mcpproto "miya/internal/mcp/protocol"
	"miya/internal/remote"
)

func (c *Controller) agentUITool(ctx context.Context, req mcpproto.Request) (any, error) {
	if ctx == nil || c.uiStore == nil {
		return nil, errors.New("UI needs a running Miya service")
	}
	args, err := agentui.Parse(req.Tool, req.Arguments)
	if err != nil {
		return nil, err
	}
	caller, item, err := c.MCP().CallerWithArguments(req.Tool, req.Arguments)
	if err != nil {
		return nil, err
	}
	if caller.ReadOnly || caller.StopRequested || caller.Automation != "" || agentpolicy.Unattended(caller.PermissionPolicy) {
		return nil, errors.New("UI tools are available in interactive conversations")
	}
	owner := agentui.Owner{Ref: c.ThreadRef(caller).Canonical(), Workspace: c.ThreadWorkspace(caller.ID), Item: item.ItemID, Message: item.ID}
	return async.Reply(func() (any, error) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		return c.uiStore.Run(ctx, owner, req.Tool, args)
	}), nil
}

func (ps *phoneSession) onAgentUI(r remote.Request) bool {
	var q agentui.Request
	var reply agentui.Reply
	err := json.Unmarshal(r.Result, &q)
	if err == nil {
		reply, err = ps.c.uiStore.Client(q)
	}
	if err != nil {
		reply.Error = err.Error()
	}
	reply.RequestID = r.RequestID
	data, _ := json.Marshal(reply)
	return ps.send(remote.Frame{Type: "agent-ui", Data: data})
}

func (c *Controller) endAgentUI(t model.Thread, deleted bool) {
	if len(c.uiStore.List()) == 0 {
		return
	}
	if err := c.uiStore.End(c.ThreadRef(t).Canonical(), deleted); err != nil && c.SetStatus != nil {
		c.SetStatus(err.Error())
	}
}
