//go:build (darwin && !ios) || (linux && !android)

package quota

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/creack/pty"

	"miya/internal/agent/cli"
	"miya/internal/processenv"
)

func readPlan(ctx context.Context, binary string) string {
	timeout := 10 * time.Second
	if deadline, ok := ctx.Deadline(); ok {
		// Leave time to return the quota reading even if agy never emits a plan.
		timeout = min(timeout, time.Until(deadline)-time.Second)
	}
	if timeout <= 0 || ctx.Err() != nil {
		return ""
	}

	dir, err := os.MkdirTemp("", "miya-agy-status-")
	if err != nil {
		return ""
	}
	defer os.RemoveAll(dir)

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// The interactive status line includes plan_tier. Apply the command to
	// this invocation and publish each payload atomically.
	const settings = `{"statusLine":{"type":"command","enabled":true,"command":"umask 077; cat > status.tmp && mv -f status.tmp status.json"}}`
	cmd := processenv.CommandContext(ctx, binary, "--settings", settings)
	cmd.Dir = dir
	cmd.Env = processenv.Environ(binary, "TERM=xterm-256color")
	cli.IsolateReader(cmd)
	terminal, err := pty.StartWithAttrs(cmd, &pty.Winsize{Rows: 30, Cols: 120}, cmd.SysProcAttr)
	if err != nil {
		return ""
	}
	defer terminal.Close()
	go io.Copy(io.Discard, terminal)

	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	defer func() {
		cancel()
		<-done
	}()

	path := filepath.Join(dir, "status.json")
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	for {
		exited := false
		select {
		case <-ctx.Done():
			return ""
		case <-done:
			exited = true
		case <-ticker.C:
		}
		var status struct {
			Plan string `json:"plan_tier"`
		}
		if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &status) == nil {
			if plan := strings.TrimSpace(status.Plan); plan != "" {
				return plan
			}
		}
		if exited {
			return ""
		}
	}
}
