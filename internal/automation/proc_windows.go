//go:build windows

package automation

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"

	"miya/internal/processenv"
)

// shellExec runs an automation shell check or condition in PowerShell on
// Windows, hidden from the desktop and with process-tree cleanup on cancel.
func shellExec(ctx context.Context, command string) *exec.Cmd {
	var cmd *exec.Cmd
	if shell, err := processenv.LookPath("powershell.exe"); err == nil {
		cmd = exec.CommandContext(ctx, shell, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", command)
	} else if shell, err := processenv.LookPath("pwsh.exe"); err == nil {
		cmd = exec.CommandContext(ctx, shell, "-NoProfile", "-NonInteractive", "-Command", command)
	} else {
		shell := filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")
		cmd = exec.CommandContext(ctx, shell, "/d", "/c", command)
	}
	processenv.Prepare(cmd)
	return cmd
}

// ownGroup is handled by processenv.Prepare on Windows via taskkill /T /F.
func ownGroup(cmd *exec.Cmd) {}
