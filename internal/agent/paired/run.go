// Package paired runs one project-side turn on the paired agent computer.
// The native account comes from the selected profile on this computer.
// No window, local project, general-purpose Miya tools or account data cross
// the connection. Conversation continuity belongs to the project computer.
package paired

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"miya/internal/agent/catalog"
	"miya/internal/agent/cli"
	pi "miya/internal/agent/pi/native"
	"miya/internal/mcp/workspace"
	svcproto "miya/internal/service/protocol"
)

type Launch struct {
	cli.Config
	PiProvider pi.Provider
	PiModels   []string
}

// Let the CLI release its temporary working directory before removing it.
func stopProcess(cancel context.CancelFunc, done <-chan struct{}) {
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
	}
}

const instructions = "You are a coding assistant working in the user's project on a paired computer. Use the workspace_* tools for all file, search and program operations. Paths are relative to the project root. The local working directory is empty. Start by checking the project instructions, including AGENTS.md when present. Follow the user's language. Writes and commands require the user's approval on their computer. If declined, respect that decision. Do not ask for account credentials."

// Some native options are additive, including explicit MCP configuration
// and extensions. Appending stricter flags cannot undo them. Keep the
// profile's authentication, but don't inherit a second tool set or session.
func conflictsWithIsolation(id string, args []string) bool {
	for _, arg := range args {
		flag, _, _ := strings.Cut(arg, "=")
		if flag == "--" {
			return true
		}
		switch id {
		case catalog.Claude:
			switch flag {
			case "--mcp-config", "--plugin-dir", "--tools", "--session-id", "--resume", "-r", "--continue", "-c":
				return true
			}
		case catalog.Pi:
			switch flag {
			case "--extension", "-e", "--mcp", "--session", "--resume", "-r", "--continue", "-c":
				return true
			}
		}
	}
	return false
}

func Run(ctx context.Context, launch Launch, turn svcproto.AgentTurn, stream svcproto.AgentStream) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if conflictsWithIsolation(turn.Agent, launch.Args) {
		return errors.New(tr("This profile specifies extra tools or a session. Choose a profile without these launch options."))
	}
	base, err := os.MkdirTemp("", "miya-paired-")
	if err != nil {
		return errors.New(tr("Unable to prepare an isolated working directory"))
	}
	defer os.RemoveAll(base)
	cwd := filepath.Join(base, "empty")
	if err := os.Mkdir(cwd, 0700); err != nil {
		return errors.New(tr("Unable to prepare the agent folder"))
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	switch turn.Agent {
	case catalog.Codex:
		return runCodex(ctx, cwd, launch, turn, stream)
	case catalog.Claude, catalog.Pi:
		bridge, err := workspace.Listen(ctx, stream)
		if err != nil {
			return errors.New(tr("Could not start the project tool service"))
		}
		defer bridge.Close()
		if turn.Agent == catalog.Claude {
			return runClaude(ctx, cwd, launch, turn, stream, bridge)
		}
		return runPi(ctx, cwd, launch, turn, stream, bridge)
	}
	return errors.New(tr("This agent does not support paired projects"))
}
