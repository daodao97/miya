// Package testenv isolates tests that create real Miya controllers.
package testenv

import (
	"os"
	"testing"
)

// Run gives the whole test process a disposable home, including callbacks
// that outlive a test's t.Setenv. MIYA_DIR alone leaves the sidebar and
// native history in ~/.codex. Tests may still set their own directories.
func Run(m *testing.M, keepAgentHome bool) {
	dir, err := os.MkdirTemp("", "miya-test-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	set := func(key, value string) {
		if err := os.Setenv(key, value); err != nil {
			panic(err)
		}
	}
	if keepAgentHome {
		// Opt-in tests with real agents need the CLI's own configuration.
		set("MIYA_ISOLATED_DIR", dir)
	} else {
		set("HOME", dir)
		set("USERPROFILE", dir)
		set("AppData", dir)
		// On Linux, os.UserConfigDir must follow each test's temporary HOME.
		// A fixed XDG_CONFIG_HOME would share service state across tests.
		set("XDG_CONFIG_HOME", "")
		set("MIYA_DIR", "")
		set("MIYA_ISOLATED_DIR", "")
	}
	m.Run()
}
