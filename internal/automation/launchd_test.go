package automation

import (
	"strings"
	"testing"
)

// LaunchAgent must never set KeepAlive so in-place app upgrades and idle daemon
// restarts do not fight launchd.
func TestLaunchAgentPlistOmitsKeepAliveAndEscapesPath(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	plist := string(LaunchAgentPlist("/Applications/Miya & Dev/Miya.app/Contents/MacOS/Miya"))
	if strings.Contains(plist, "<key>KeepAlive</key>") {
		t.Fatalf("LaunchAgent plist must omit KeepAlive:\n%s", plist)
	}
	for _, want := range []string{
		"<string>" + LaunchAgentLabel + "</string>",
		"<string>/Applications/Miya &amp; Dev/Miya.app/Contents/MacOS/Miya</string>",
		"<string>-server</string>",
		"<key>RunAtLoad</key><true/>",
		"<key>AbandonProcessGroup</key><true/>",
	} {
		if !strings.Contains(plist, want) {
			t.Errorf("LaunchAgent plist missing %s:\n%s", want, plist)
		}
	}
}
