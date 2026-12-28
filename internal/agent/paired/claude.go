package paired

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	claude "miya/internal/agent/claude/native"
	"miya/internal/fsutil"
	"miya/internal/mcp/workspace"
	svcproto "miya/internal/service/protocol"
)

func runClaude(ctx context.Context, cwd string, launch Launch, turn svcproto.AgentTurn, stream svcproto.AgentStream, bridge *workspace.Bridge) error {
	config := filepath.Join(filepath.Dir(cwd), "workspace.json")
	if err := fsutil.WritePrivateJSON(config, map[string]any{"mcpServers": map[string]any{"miya_project": map[string]any{
		"type": "http", "url": bridge.URL, "headers": map[string]string{"Authorization": "Bearer " + bridge.Token},
	}}}); err != nil {
		return errors.New(tr("Could not configure Claude project tools"))
	}
	args := append([]string(nil), launch.Args...)
	allowed := map[string]bool{}
	var names []string
	for _, tool := range workspace.Tools() {
		name := "mcp__miya_project__" + tool.Name
		allowed[name] = true
		names = append(names, name)
	}
	args = append(args, "--strict-mcp-config", "--mcp-config", config, "--restricted", "--no-session-persistence",
		"--disable-slash-commands", "--system-prompt", instructions, "--allowedTools", strings.Join(names, ","))
	none := ""
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	frames := make(chan claude.Frame, 32)
	client, err := claude.Start(ctx, claude.Options{
		Binary: launch.Binary, Args: args, Env: append(append([]string(nil), launch.Env...), "MCP_TOOL_TIMEOUT=1500000"),
		Cwd: cwd, Tools: &none, PermissionMode: "default", Model: turn.Model, Effort: turn.Effort,
		Content: []map[string]any{{"type": "text", "text": turn.Input}},
	}, func(f claude.Frame) {
		select {
		case frames <- f:
		case <-ctx.Done():
		}
	}, func(error) { close(frames) })
	if err != nil {
		return errors.New(tr("Claude Code did not start on the paired computer"))
	}
	defer stopProcess(cancel, client.Done())
	sent, partial := false, false
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case f, ok := <-frames:
			if !ok {
				return errors.New(tr("Claude Code exited. Check its version, model and sign-in on the paired computer"))
			}
			switch f.Type {
			case "control_request":
				resp := map[string]any{"behavior": "deny", "message": "Only paired project tools are available"}
				if f.Request.Subtype == "can_use_tool" && allowed[f.Request.ToolName] {
					resp = map[string]any{"behavior": "allow", "updatedInput": f.Request.Input}
				}
				if err := client.Reply(f.RequestID, resp); err != nil {
					return errors.New(tr("Claude Code stopped accepting tool replies"))
				}
			case "stream_event":
				var e struct {
					Type  string
					Delta struct{ Type, Text string }
				}
				if json.Unmarshal(f.Event, &e) == nil && e.Type == "content_block_delta" && e.Delta.Type == "text_delta" && e.Delta.Text != "" {
					if err := stream.Text(e.Delta.Text); err != nil {
						return err
					}
					partial, sent = true, true
				}
			case "assistant":
				if f.IsError || f.Error != "" {
					return errors.New(tr("Claude Code could not complete this turn. Check the paired account and model"))
				}
				if !partial {
					for _, block := range f.Message.Content {
						if block.Type == "text" && block.Text != "" {
							if err := stream.Text(block.Text); err != nil {
								return err
							}
							sent = true
						}
					}
				}
				partial = false
			case "result":
				if f.IsError {
					return errors.New(tr("Claude Code could not complete this turn. Check the paired account and model"))
				}
				if !sent && f.Result != "" {
					return stream.Text(f.Result)
				}
				return nil
			}
		}
	}
}
