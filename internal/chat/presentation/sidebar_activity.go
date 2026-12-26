package presentation

import (
	"fmt"
	"sort"
	"strings"

	"miya/internal/chat/model"
	"miya/internal/chat/subagent"
)

const RecentThreadCount = 5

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

// SidebarRecentThreads returns recent cross-project conversations ordered by
// latest activity, excluding conversations already listed in activity groups
// (waiting, running, completed) and unattended automation runs.
func SidebarRecentThreads(projects []model.ProjectSnapshot, waits, unread func(model.Thread) bool) []model.Thread {
	seen := map[int]bool{}
	var recent []model.Thread
	for _, project := range projects {
		for _, thread := range project.Threads {
			if thread.ID == 0 || seen[thread.ID] {
				continue
			}
			seen[thread.ID] = true
			if thread.Loading {
				continue
			}
			if (waits != nil && waits(thread)) || thread.Busy || (unread != nil && unread(thread)) {
				continue
			}
			if automationOnly(thread) {
				continue
			}
			recent = append(recent, thread)
		}
	}
	sort.SliceStable(recent, func(i, j int) bool { return recent[i].LastActivityAt > recent[j].LastActivityAt })
	if len(recent) > RecentThreadCount {
		return recent[:RecentThreadCount]
	}
	return recent
}

// ActiveTurnMessages returns the slice of t.Messages belonging to the running
// turn, preserving earlier active tools across periodic replies and steered
// user messages while excluding prior turns.
func ActiveTurnMessages(t model.Thread) []model.Message {
	msgs := t.Messages
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if t.TurnID != "" && m.TurnID != "" {
			if m.TurnID != t.TurnID {
				return msgs[i+1:]
			}
			continue
		}
		if t.StartedAtMs > 0 {
			ts := max(m.StartedAtMs, m.SentAtMs)
			if ts > 0 && ts < t.StartedAtMs {
				return msgs[i+1:]
			}
			if m.Role == "user" && (m.SentAtMs == 0 || m.SentAtMs <= t.StartedAtMs) {
				return msgs[i:]
			}
			continue
		}
		if m.Role == "user" {
			return msgs[i:]
		}
	}
	return msgs
}

// HasActiveTurnTool reports whether t's running turn currently has an
// in-progress tool, background task, or active sub-agent (excluding model
// reasoning and plan checklists).
func HasActiveTurnTool(t model.Thread) bool {
	if !t.Busy {
		return false
	}
	if len(t.BackgroundTasks) > 0 {
		return true
	}
	if len(t.Messages) == 0 && t.LiveOperation != "" {
		return true
	}
	turn := ActiveTurnMessages(t)
	if len(subagent.ActiveAgents(turn)) > 0 {
		return true
	}
	for i := len(turn) - 1; i >= 0; i-- {
		m := turn[i]
		if m.Status != "inProgress" && m.Status != "in_progress" && m.Status != "running" {
			continue
		}
		if m.Role == "tool" && !strings.EqualFold(m.Kind, "diff") {
			return true
		}
		if m.Role == "activity" && !strings.EqualFold(m.Kind, "reasoning") && !strings.EqualFold(m.Kind, "plan") {
			return true
		}
	}
	return false
}

// LiveOperation is a coarse, locale-independent hint for unsubscribed
// clients. Never forward tool arguments, command lines or reasoning.
func LiveOperation(t model.Thread) string {
	if !t.Busy {
		return ""
	}
	turn := ActiveTurnMessages(t)
	for i := len(turn) - 1; i >= 0; i-- {
		m := turn[i]
		if m.Status != "inProgress" && m.Status != "in_progress" && m.Status != "running" {
			continue
		}
		if m.Role != "tool" && m.Role != "activity" {
			continue
		}
		switch {
		case strings.EqualFold(m.Kind, "reasoning"), strings.EqualFold(m.Kind, "plan"), strings.EqualFold(m.Kind, "diff"):
			continue
		case m.Kind == "commandExecution":
			return "command"
		case m.Kind == "fileChange":
			return "edit"
		case m.Kind == "webSearch":
			return "search"
		}
		if m.Item != nil && (m.Item.Command != "" || m.Item.Tool == "Bash") {
			return "command"
		}
		if m.Presentation != nil {
			switch m.Presentation.Action {
			case "execute":
				return "command"
			case "edit":
				return "edit"
			case "search":
				return "search"
			}
		}
		return "tool"
	}
	if len(subagent.ActiveAgents(turn)) > 0 {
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
