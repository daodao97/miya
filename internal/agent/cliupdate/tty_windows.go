//go:build windows

package cliupdate

import "os/exec"

func detachTTY(*exec.Cmd) {}
