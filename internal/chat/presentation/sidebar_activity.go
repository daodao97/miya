package presentation

import (
	"fmt"

	"miya/internal/chat/model"
)

// SidebarActivityThreads groups activity across projects in their displayed
// order, independent of the selected project and compact project lists. A
// conversation that waits for the person is listed as waiting only, whether
// its turn runs or the person read it.
func SidebarActivityThreads(projects []model.ProjectSnapshot, waits, unread func(model.Thread) bool) (waiting, running, completed []model.Thread) {
	seen := map[int]bool{}
	for _, project := range projects {
		for _, thread := range project.Threads {
			if seen[thread.ID] {
				continue
			}
			seen[thread.ID] = true
			if thread.Loading {
				continue
			}
			if waits != nil && waits(thread) {
				waiting = append(waiting, thread)
			} else if thread.Busy {
				running = append(running, thread)
			} else if unread != nil && unread(thread) {
				completed = append(completed, thread)
			}
		}
	}
	return DisplayedThreads(waiting, true), DisplayedThreads(running, true), DisplayedThreads(completed, true)
}

// LiveOperation is a coarse, locale-independent hint for unsubscribed
// clients. Never forward tool arguments, command lines or reasoning.
func LiveOperation(t model.Thread) string {
	if !t.Busy {
		return ""
	}
	for i := len(t.Messages) - 1; i >= 0 && i >= len(t.Messages)-32; i-- {
		m := t.Messages[i]
		if m.Role == "user" || (t.TurnID != "" && m.TurnID != "" && m.TurnID != t.TurnID) || (m.StartedAtMs != 0 && m.StartedAtMs < t.StartedAtMs) {
			break
		}
		if m.Status != "inProgress" && m.Status != "in_progress" && m.Status != "running" {
			continue
		}
		if m.Role != "tool" && m.Role != "activity" {
			continue
		}
		switch m.Kind {
		case "reasoning", "plan":
			continue
		case "commandExecution":
			return "command"
		case "fileChange":
			return "edit"
		case "webSearch":
			return "search"
		}
		if m.Item != nil && (m.Item.Command != "" || m.Item.Tool == "Bash") {
			return "command"
		}
		return "tool"
	}
	return ""
}

// ActivityDetail quotes the existing result rather than claiming that a
// task passed validation. Awaiting input takes precedence over live tools.
func ActivityDetail(t model.Thread, waiting bool, reason string) string {
	if waiting {
		return reason
	}
	if !t.Busy {
		return t.CompletionNoticeBody
	}
	if t.StopRequested {
		return tr("Stopping…")
	}
	if label := ThreadReconnectLabel(t); label != "" {
		return label
	}
	switch t.LiveOperation {
	case "command":
		return tr("Running a command")
	case "edit":
		return tr("Editing files")
	case "search":
		return tr("Searching the web")
	case "tool":
		return tr("Running a tool")
	}
	if len(t.BackgroundTasks) > 0 {
		return fmt.Sprintf(tr("Background tasks running (%d) · Waiting for results"), len(t.BackgroundTasks))
	}
	return ""
}
