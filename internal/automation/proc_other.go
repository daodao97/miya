//go:build !unix && !windows

package automation

import (
	"context"
	"os"
	"os/exec"

	"miya/internal/textutil"
)

func shellExec(ctx context.Context, command string) *exec.Cmd {
	return exec.CommandContext(ctx, textutil.FirstNonEmpty(os.Getenv("SHELL"), "/bin/sh"), "-lc", command)
}

// ownGroup leaves the command as it is: cancelling it kills the shell.
func ownGroup(cmd *exec.Cmd) {}
