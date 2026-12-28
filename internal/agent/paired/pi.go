package paired

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	pi "miya/internal/agent/pi/native"
	"miya/internal/fsutil"
	"miya/internal/mcp/workspace"
	svcproto "miya/internal/service/protocol"
)

//go:embed pi-tools.ts
var piTools []byte

func runPi(ctx context.Context, cwd string, launch Launch, turn svcproto.AgentTurn, stream svcproto.AgentStream, bridge *workspace.Bridge) error {
	path := filepath.Join(filepath.Dir(cwd), "project-tools.ts")
	if err := fsutil.WritePrivateFile(path, piTools); err != nil {
		return errors.New(tr("Could not configure Pi project tools"))
	}
	specs, _ := json.Marshal(workspace.Tools())
	opts := pi.Options{Binary: launch.Binary, Cwd: cwd, Model: turn.Model, Thinking: turn.Effort, Provider: launch.PiProvider, Models: launch.PiModels}
	opts.Args = append(append([]string(nil), launch.Args...), "--no-session", "--no-builtin-tools", "--no-extensions", "--no-mcp", "--no-skills", "--no-prompt-templates", "--no-context-files", "--system-prompt", instructions, "--extension", path)
	opts.Env = append(append([]string(nil), launch.Env...), "MIYA_PROJECT_URL="+bridge.URL, "MIYA_PROJECT_TOKEN="+bridge.Token, "MIYA_PROJECT_TOOLS="+string(specs))
	if opts.Provider.Usable() {
		var err error
		opts.Extension, err = pi.EnsureExtension()
		if err != nil {
			return errors.New(tr("Could not load the paired Pi provider"))
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	finish := func(err error) {
		select {
		case done <- err:
		default:
		}
	}
	var partial bool
	client, err := pi.Start(ctx, opts, func(e pi.Event) {
		switch e.Type {
		case "message_update":
			if a := e.AssistantMessageEvent; a.Type == "text_delta" && a.Delta != "" {
				if err := stream.Text(a.Delta); err != nil {
					finish(err)
				}
				partial = true
			}
		case "message_end":
			if e.Message.Role == "assistant" {
				if e.Message.StopReason == "error" || e.Message.ErrorMessage != "" {
					finish(errors.New(tr("Pi could not complete this turn. Check the paired account and model")))
				} else if !partial {
					if err := stream.Text(pi.Text(e.Message.Blocks())); err != nil {
						finish(err)
					}
				}
				partial = false
			}
		case "agent_end":
			finish(nil)
		}
	}, func(error) { finish(errors.New(tr("The paired Pi process exited before completing the turn"))) })
	if err != nil {
		return errors.New(tr("Pi did not start on the paired computer"))
	}
	defer stopProcess(cancel, client.Done())
	startup, stop := context.WithTimeout(ctx, time.Minute)
	defer stop()
	// The RPC loop accepts get_state after session_start. Never send the
	// prompt if the extension failed to confirm the exact active tool set.
	if _, err := client.State(startup); err != nil {
		return errors.New(tr("Pi could not start with isolated tools. Check its version and profile"))
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(cwd), "tools.ready")); err != nil {
		return errors.New(tr("Pi could not start with isolated tools. Check its version and profile"))
	}
	if err := client.Prompt(startup, turn.Input, nil); err != nil {
		return errors.New(tr("Pi could not start with isolated tools. Check its version and profile"))
	}
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
