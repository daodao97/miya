//go:build darwin && !ios

package desktopui

import "testing"

func TestTerminalInputSourceAPILoads(t *testing.T) {
	if _, err := loadTerminalInputSource(); err != nil {
		t.Fatal(err)
	}
}
