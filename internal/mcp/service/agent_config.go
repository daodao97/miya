package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"

	mcpproto "miya/internal/mcp/protocol"
)

func (api *Service) agentConfig(r mcpproto.Request) (any, error) {
	caller, _, err := api.CallerWithArguments(r.Tool, r.Arguments)
	if err != nil {
		return nil, err
	}
	if r.Tool == "agent_config_read" {
		var args struct{ Scope string }
		decoder := json.NewDecoder(bytes.NewReader(r.Arguments))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&args) != nil || decoder.Decode(new(any)) != io.EOF {
			return nil, errors.New("Invalid configuration scope")
		}
		switch args.Scope {
		case "", "conversation":
			return api.host.AgentConfig(caller, nil)
		case "application":
			return api.host.ApplicationConfig(), nil
		default:
			return nil, errors.New("Choose conversation or application scope")
		}
	}
	if r.Tool != "agent_config_update" {
		return nil, errors.New("Invalid configuration action")
	}
	var change mcpproto.AgentConfigChange
	decoder := json.NewDecoder(bytes.NewReader(r.Arguments))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&change) != nil || decoder.Decode(new(any)) != io.EOF ||
		change.Reset == (change.Model != nil || change.Effort != nil) {
		return nil, errors.New("Specify a model and/or effort, or reset alone")
	}
	bot, _ := api.host.ThreadBot(caller)
	if caller.ReadOnly || caller.StopRequested || caller.Automation != "" || bot != "" {
		return nil, errors.New("Conversation configuration updates are available in interactive conversations")
	}
	return api.host.AgentConfig(caller, &change)
}
