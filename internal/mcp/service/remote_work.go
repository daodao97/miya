package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	agentpolicy "miya/internal/agent/policy"
	"miya/internal/async"
	"miya/internal/interaction"
	mcpproto "miya/internal/mcp/protocol"
	projectfiles "miya/internal/project/files"
	projectmodel "miya/internal/project/model"
	svcproto "miya/internal/service/protocol"
	"miya/internal/service/workspaces"
)

func (api *Service) RemoteWork(ctx context.Context, req mcpproto.Request) (any, error) {
	if ctx == nil || req.Tool != mcpproto.RemoteWorkTool {
		return nil, errors.New("Remote work requires a local Miya tool call")
	}
	var args mcpproto.RemoteWorkArgs
	dec := json.NewDecoder(bytes.NewReader(req.Arguments))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&args); err != nil {
		return nil, fmt.Errorf("Invalid remote work arguments: %w", err)
	}
	if err := validateRemoteWork(args); err != nil {
		return nil, err
	}
	caller, call, err := api.CallerWithArgumentsForRequest(req)
	if err != nil {
		return nil, err
	}
	if caller.ReadOnly || caller.Automation != "" || agentpolicy.Restricted(caller.PermissionPolicy) {
		return nil, errors.New("Remote work is available in interactive conversations")
	}
	store, err := workspaces.Load()
	if err != nil {
		return nil, err
	}
	if args.Action == "workspaces" {
		type destination struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		items := []destination{}
		for _, w := range store.Items {
			if w.ID != workspaces.Local && !w.AgentOnly() {
				items = append(items, destination{ID: w.ID, Name: w.Name})
			}
		}
		return items, nil
	}
	target, ok := store.Find(args.Workspace)
	if !ok || target.ID == workspaces.Local || target.AgentOnly() {
		return nil, errors.New("Choose a paired computer returned by miya_manage(action=\"remote_work\", args={\"action\":\"workspaces\"})")
	}
	if args.Action != "write" && args.Action != "run" {
		return async.Reply(func() (any, error) { return callRemoteWork(ctx, target, args) }), nil
	}
	scope := interaction.ScopeKey("remote_work", caller.ID, target.ID, filepath.Clean(args.Project), args.Action)
	if api.host.RememberedApprovalScope(scope) {
		return async.Reply(func() (any, error) { return callRemoteWork(ctx, target, args) }), nil
	}
	detail := args.Project
	if args.Path != "" {
		detail += "\nProject-relative path: " + args.Path
	}
	if args.Action == "run" {
		argv, _ := json.Marshal(args.Argv)
		detail += "\nCommand: " + string(argv)
	} else {
		detail += fmt.Sprintf("\nNew content: %d bytes", len(*args.Text))
	}
	id, decision := api.host.AskUserScoped(caller, "Remote "+args.Action+" on "+target.Name, detail, scope)
	return async.Reply(func() (any, error) {
		if !api.host.WaitUserContext(ctx, id, decision) {
			return nil, errors.New("Remote work was canceled or declined")
		}
		_, err := api.host.OnMain(func() (any, error) {
			active, item, err := api.CallerWithArgumentsForRequest(req)
			if err != nil || active.ID != caller.ID || item.ID != call.ID || active.StopRequested {
				return nil, errors.New("The remote work request is no longer active")
			}
			return nil, ctx.Err()
		})
		if err != nil {
			return nil, err
		}
		return callRemoteWork(ctx, target, args)
	}), nil
}

func validateRemoteWork(args mcpproto.RemoteWorkArgs) error {
	switch args.Action {
	case "workspaces", "projects":
	case "list", "read", "write", "run":
		if strings.TrimSpace(args.Project) == "" {
			return errors.New("Specify the exact remote project path")
		}
	default:
		return errors.New("Unknown remote work action")
	}
	if (args.Action == "read" || args.Action == "write") && strings.TrimSpace(args.Path) == "" {
		return errors.New("Specify a project-relative file path")
	}
	if args.Action == "write" && (args.Text == nil || len(*args.Text) > projectfiles.MaxEditableFile) {
		return errors.New("Specify new file content within Miya's text file limit")
	}
	if args.Action == "run" {
		return (svcproto.RemoteWorkRun{Argv: args.Argv}).ValidateCommand()
	}
	return nil
}

func callRemoteWork(ctx context.Context, target workspaces.Workspace, args mcpproto.RemoteWorkArgs) (any, error) {
	client, state, err := workspaces.ConnectRemoteServiceContext(ctx, target.Link)
	if err != nil {
		// Connection failures may contain details from the pairing link.
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("Unable to connect to %q. Check that it is online and paired in Miya", target.Name)
	}
	defer client.Close()
	stop := context.AfterFunc(ctx, client.Close)
	defer stop()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if args.Action == "projects" {
		for _, p := range state.Projects {
			if p.Path == state.Cwd {
				return state.Projects, nil
			}
		}
		if state.Cwd != "" {
			state.Projects = append(state.Projects, projectmodel.Project{Path: state.Cwd})
		}
		return state.Projects, nil
	}
	if args.Action == "run" {
		var output svcproto.RemoteWorkOutput
		err := client.Call(svcproto.RemoteWorkRunOp, svcproto.RemoteWorkRun{
			Project: args.Project, Path: args.Path, Argv: args.Argv,
		}, &output)
		return output, err
	}
	host := svcproto.HostRequest{Action: args.Action, Project: args.Project, Path: args.Path}
	if args.Action == "list" {
		host.Action = "dir"
	}
	if args.Text != nil {
		host.Text = *args.Text
	}
	var result json.RawMessage
	if err := client.Call("host", host, &result); err != nil {
		return nil, err
	}
	if args.Action == "write" {
		return map[string]string{"written": args.Path}, nil
	}
	return result, nil
}
