//go:build windows

package cli

import "os/exec"

func IsolateGroup(cmd *exec.Cmd) {}

func IsolateReader(cmd *exec.Cmd) {}

// Windows has no SIGTERM for a console-less child; closing stdin is the request.
func InterruptGroup(cmd *exec.Cmd) {}

func TerminateGroup(cmd *exec.Cmd) {
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}
