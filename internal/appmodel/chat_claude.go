package appmodel

import (
	"fmt"
	"time"

	agentmeta "miya/internal/agent/catalog"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
)

// StalledHint reports when an active agent turn has produced no output for
// longer than its stall threshold while no tool, sub-agent, background task,
// or user confirmation is running.
func StalledHint(t model.Thread, waitingForUser bool, now time.Time) string {
	if !t.Busy || agentmeta.For(model.ThreadAgent(t)).StallAfter <= 0 || t.LastOutputAtMs == 0 || waitingForUser {
		return ""
	}
	if msgfmt.HasActiveTurnTool(t) {
		return ""
	}
	quiet := now.Sub(time.UnixMilli(t.LastOutputAtMs))
	if quiet < agentmeta.For(model.ThreadAgent(t)).StallAfter {
		return ""
	}
	return fmt.Sprintf(tr("No response for %s. Check your network or proxy, or stop and try again."), msgfmt.FormatElapsed(quiet.Milliseconds()))
}
