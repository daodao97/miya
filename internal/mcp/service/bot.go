package service

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	mcpproto "miya/internal/mcp/protocol"
)

func (api *Service) botTool(r mcpproto.Request) (any, error) {
	c := api.host
	caller, ok := api.Caller(r.Tool)
	if !ok && len(r.Arguments) > 0 {
		if matched, _, err := api.CallerWithArguments(r.Tool, r.Arguments); err == nil {
			caller, ok = matched, true
		}
	}
	workspace := c.Cwd()
	if ok {
		workspace = c.ThreadWorkspace(caller.ID)
	} else if r.Workspace != "" {
		workspace = r.Workspace
	}

	switch r.Tool {
	case "list_projects":
		all := c.RegisteredProjects()
		if c.BotIDForWorkspace(workspace) != "" {
			return map[string]any{"projects": all}, nil
		}
		filtered := make([]mcpproto.ProjectInfo, 0, 1)
		for _, p := range all {
			if p.Path == workspace {
				filtered = append(filtered, p)
			}
		}
		if len(filtered) == 0 && workspace != "" {
			filtered = append(filtered, mcpproto.ProjectInfo{Name: filepath.Base(workspace), Path: workspace})
		}
		return map[string]any{"projects": filtered}, nil

	case "list_bots":
		views := c.BotsList()
		out := make([]map[string]any, 0, len(views))
		for _, v := range views {
			out = append(out, map[string]any{
				"id":      v.ID,
				"name":    v.Name,
				"agent":   v.Agent,
				"paused":  v.Paused,
				"purpose": v.Purpose,
			})
		}
		return map[string]any{"bots": out}, nil

	case "bot_memory_forget":
		if !ok {
			return nil, errors.New(mcpproto.CallerUnknown)
		}
		if c.BotIDForWorkspace(workspace) == "" {
			return nil, errors.New("ACCESS_DENIED: bot_memory_forget can only be called from a Bot conversation")
		}
		var args struct {
			Fact string `json:"fact"`
		}
		if err := json.Unmarshal(r.Arguments, &args); err != nil {
			return nil, errors.New("INVALID_ARGUMENT: Invalid arguments")
		}
		args.Fact = strings.TrimSpace(args.Fact)
		if args.Fact == "" {
			return nil, errors.New("INVALID_ARGUMENT: fact is required")
		}
		forgot, err := c.ForgetBotMemory(workspace, args.Fact)
		if err != nil {
			return nil, err
		}
		if !forgot {
			return map[string]any{"forgot": false, "message": "No line in MEMORY.md matched that fact."}, nil
		}
		return map[string]any{"forgot": true, "message": "Removed matching line(s) from MEMORY.md and saved an Undo snapshot."}, nil

	case "bot_rule":
		if !ok {
			return nil, errors.New(mcpproto.CallerUnknown)
		}
		if c.BotIDForWorkspace(workspace) == "" {
			return nil, errors.New("ACCESS_DENIED: bot_rule can only be called from a Bot conversation")
		}
		var args struct {
			Action   string `json:"action"`
			Rule     string `json:"rule"`
			Selector string `json:"selector"`
		}
		if err := json.Unmarshal(r.Arguments, &args); err != nil {
			return nil, errors.New("INVALID_ARGUMENT: Invalid arguments")
		}
		switch strings.ToLower(strings.TrimSpace(args.Action)) {
		case "list":
			rules, err := c.BotRules(workspace)
			if err != nil {
				return nil, err
			}
			if rules == nil {
				rules = []string{}
			}
			return map[string]any{"rules": rules}, nil
		case "add":
			rules, added, err := c.AddBotRule(workspace, args.Rule)
			if err != nil {
				return nil, err
			}
			msg := "Standing rule saved to RULES.md."
			if !added {
				msg = "That standing rule is already in RULES.md."
			}
			return map[string]any{"added": added, "rules": rules, "message": msg}, nil
		case "remove":
			selector := strings.TrimSpace(args.Selector)
			if selector == "" {
				selector = strings.TrimSpace(args.Rule)
			}
			if selector == "" {
				return nil, errors.New("INVALID_ARGUMENT: selector is required")
			}
			rules, removedText, removed, err := c.RemoveBotRule(workspace, selector)
			if err != nil {
				return nil, err
			}
			if !removed {
				return map[string]any{"removed": false, "rules": rules, "message": "No standing rule matched that selector."}, nil
			}
			return map[string]any{"removed": true, "rule": removedText, "rules": rules, "message": "Removed standing rule from RULES.md."}, nil
		default:
			return nil, errors.New("INVALID_ARGUMENT: action must be list, add, or remove")
		}
	}
	return nil, errors.New("Unknown bot tool")
}
