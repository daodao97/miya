package desktopui

import (
	"testing"
	"time"

	agentusage "miya/internal/agent/quota"
)

func TestUsageTrayRotation(t *testing.T) {
	start := time.Now()
	windows := []agentusage.Window{{Used: 100}}
	d := DesktopUsage{
		Prefs: UsagePreferences{AgentIcon: true},
		Readings: []agentusage.Reading{
			{Agent: "antigravity", Windows: windows},
			{Agent: "claude", Error: "unavailable", Windows: windows},
			{Agent: "codex", Windows: windows},
		},
	}
	check := func(elapsed time.Duration, want string, next time.Duration) {
		t.Helper()
		got := d.updateTrayReading(start.Add(elapsed))
		agent := ""
		if got != nil {
			agent = got.Agent
		}
		var deadline time.Time
		if next != 0 {
			deadline = start.Add(next)
		}
		if agent != want || d.rotationAt != deadline {
			t.Fatalf("after %v, got %q with deadline %v, want %q with deadline %v", elapsed, agent, d.rotationAt, want, deadline)
		}
	}
	check(0, "codex", 5*time.Minute)
	check(3*time.Minute, "codex", 5*time.Minute)
	check(5*time.Minute, "antigravity", 10*time.Minute)
	check(6*time.Minute, "antigravity", 10*time.Minute)
	check(10*time.Minute, "codex", 15*time.Minute)

	// An empty result drops the current account immediately. The remaining
	// account stays visible until there is another valid account to rotate to.
	d.Readings[2].Windows = nil
	check(11*time.Minute, "antigravity", 0)
	d.Readings[1].Error = ""
	check(12*time.Minute, "antigravity", 17*time.Minute)
	check(17*time.Minute, "claude", 22*time.Minute)

	d.Prefs.AgentIcon = false
	check(18*time.Minute, "claude", 0)
	d.Prefs.AgentIcon, d.Prefs.Agent = true, "antigravity"
	check(23*time.Minute, "antigravity", 0)
	d.Readings[0].Windows = nil
	check(24*time.Minute, "", 0)
	d.Prefs.Agent = ""
	d.Readings[1].Windows = nil
	check(25*time.Minute, "", 0)
}
