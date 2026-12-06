//go:build !windows

package cli

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// IsolateGroup puts the child process and any tools it spawns in their own
// process group so group signals do not reach a shared parent or daemon.
func IsolateGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// IsolateReader puts the child in its own process group and kills the whole
// group when its context is cancelled.
func IsolateReader(cmd *exec.Cmd) {
	IsolateGroup(cmd)
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
}

// InterruptGroup sends SIGTERM to the child's process group.
func InterruptGroup(cmd *exec.Cmd) {
	if cmd != nil && cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
	}
}

// TerminateGroup sends SIGKILL to the child's process group.
func TerminateGroup(cmd *exec.Cmd) {
	if cmd != nil && cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
