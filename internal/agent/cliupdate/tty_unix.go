//go:build !windows

package cliupdate

import (
	"os/exec"
	"syscall"
)

// detachTTY runs installers and updaters without a controlling terminal so
// scripts that probe /dev/tty choose their non-interactive defaults instead
// of blocking on prompts when Miya itself was launched from a terminal.
func detachTTY(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setsid = true
}
