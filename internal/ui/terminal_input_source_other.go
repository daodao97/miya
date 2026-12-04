//go:build !darwin || ios

package desktopui

func selectTerminalInputSource() func() { return nil }
