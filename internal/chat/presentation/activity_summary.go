package presentation

import (
	"fmt"
	"strings"

	"miya/internal/chat/model"
	"miya/internal/chat/subagent"
	chattext "miya/internal/chat/text"
)

type ActivitySummary struct {
	Label        string
	CompactLabel string // Total number of activities, independent of status.
	TitleLabel   string // Summary without the separately displayed failure count.
	FailureLabel string
	DiffStats    model.DiffLineStats
	Interrupted  bool
	Failed       int

	RunningCount       int // Includes messages tracking active sub-agents, once per message.
	LatestRunningIndex int // Index into the original messages when RunningCount > 0.
	StartedAtMs        int64
	CompletedAtMs      int64
}

// SummarizeActivities describes one consecutive run of activities. The turn
// diff can include edits from other runs, so only count patches on the items.
func SummarizeActivities(messages []model.Message) ActivitySummary {
	edited, read := map[string]struct{}{}, map[string]struct{}{}
	var searches, listings, commands, other, running, failed, interrupted int
	var summary ActivitySummary
	// A later message may update an earlier sub-agent. Count only its
	// latest status, even when the earlier call still says it was running.
	seenAgents := map[string]bool{}
	sharedTiming := len(messages) > 1
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		sharedTiming = sharedTiming && m.StartedAtMs == messages[0].StartedAtMs && m.CompletedAtMs == messages[0].CompletedAtMs
		if m.StartedAtMs > 0 && (summary.StartedAtMs == 0 || m.StartedAtMs < summary.StartedAtMs) {
			summary.StartedAtMs = m.StartedAtMs
		}
		summary.CompletedAtMs = max(summary.CompletedAtMs, m.CompletedAtMs)
		active := m.Status == "inProgress" || m.Status == "in_progress" || m.Status == "running"
		for _, agent := range m.Agents {
			if agent.ID == "" || !seenAgents[agent.ID] {
				active = active || subagent.Active(agent.Status)
				seenAgents[agent.ID] = true
			}
		}
		if active {
			if summary.RunningCount == 0 {
				summary.LatestRunningIndex = i
			}
			summary.RunningCount++
		}
		kind := strings.ToLower(m.Kind)
		if kind == "diff" {
			continue
		}
		// The full summary displays tracked sub-agent states separately.
		if active && len(m.Agents) == 0 {
			running++
			continue
		}
		switch m.Status {
		case "failed":
			failed++
			continue
		case "interrupted":
			interrupted++
			continue
		}
		switch kind {
		case "filechange":
			changes := Message(m).Changes
			if len(changes) == 0 {
				other++
			}
			for _, change := range changes {
				if change.Path == "" {
					other++
				} else {
					edited[change.Path] = struct{}{}
				}
				if m.Status == "completed" {
					stats := model.CountDiffLines(change.Diff)
					summary.DiffStats.Added += stats.Added
					summary.DiffStats.Deleted += stats.Deleted
				}
			}
		case "commandexecution":
			if m.Item == nil || len(m.Item.CommandActions) == 0 {
				commands++
				continue
			}
			var ranCommand bool
			for _, action := range m.Item.CommandActions {
				switch action.Type {
				case "read":
					path := action.Path
					if path == "" {
						path = action.Name
					}
					if path != "" {
						read[path] = struct{}{}
					} else {
						ranCommand = true
					}
				case "search":
					searches++
				case "listFiles":
					listings++
				default:
					ranCommand = true
				}
			}
			if ranCommand {
				commands++
			}
		case "websearch":
			searches++
		case "claudetool":
			name, input := chattext.ToolCall(m)
			switch name {
			case "Bash":
				commands++
			case "Read", "NotebookRead":
				if path := chattext.InputString(input, "file_path", "notebook_path", "path"); path != "" {
					read[path] = struct{}{}
				} else {
					other++
				}
			case "Edit", "MultiEdit", "Write", "NotebookEdit":
				if path := chattext.InputString(input, "file_path", "notebook_path", "path"); path != "" {
					edited[path] = struct{}{}
				} else {
					other++
				}
			case "Grep", "WebSearch":
				searches++
			case "Glob", "LS":
				listings++
			default:
				other++
			}
		default:
			if m.Presentation != nil {
				if len(m.Presentation.Changes) > 0 || m.Presentation.Action == "edit" {
					counted := false
					for _, change := range m.Presentation.Changes {
						if change.Path != "" {
							edited[change.Path] = struct{}{}
							counted = true
						}
						if m.Status == "completed" {
							stats := model.CountDiffLines(change.Diff)
							summary.DiffStats.Added += stats.Added
							summary.DiffStats.Deleted += stats.Deleted
						}
					}
					if !counted {
						for _, p := range m.Presentation.Paths {
							if p != "" {
								edited[p] = struct{}{}
								counted = true
							}
						}
					}
					if !counted {
						other++
					}
					continue
				}
				switch m.Presentation.Action {
				case "read":
					counted := false
					for _, p := range m.Presentation.Paths {
						if p != "" {
							read[p] = struct{}{}
							counted = true
						}
					}
					if !counted {
						if title := strings.TrimSpace(m.Presentation.Title); title != "" {
							read[title] = struct{}{}
						} else {
							other++
						}
					}
					continue
				case "search":
					searches++
					continue
				case "list":
					listings++
					continue
				case "execute":
					commands++
					continue
				}
			}
			other++
		}
	}

	countLabel := func(n int, singular, plural string) string {
		if n == 1 {
			return singular
		}
		if n > 1 {
			return fmt.Sprintf(plural, n)
		}
		return ""
	}
	var parts []string
	add := func(n int, singular, plural string) {
		if label := countLabel(n, singular, plural); label != "" {
			parts = append(parts, label)
		}
	}
	add(len(edited), tr("Edited 1 file"), tr("Edited %d files"))
	add(len(read), tr("Read 1 file"), tr("Read %d files"))
	add(searches, tr("1 search"), tr("%d searches"))
	add(listings, tr("1 file listing"), tr("%d file listings"))
	add(commands, tr("Ran 1 command"), tr("Ran %d commands"))
	if len(parts) == 0 {
		add(other, tr("1 activity"), tr("%d activities"))
	} else {
		add(other, tr("1 other activity"), tr("%d other activities"))
	}
	add(running, tr("1 running"), tr("%d running"))
	summary.CompactLabel = countLabel(len(messages), tr("1 activity"), tr("%d activities"))
	summary.FailureLabel = countLabel(failed, tr("1 failed"), tr("%d failed"))
	summary.Interrupted = interrupted > 0
	// Keep failures in the full accessibility label. The visible title
	// has a separate, always visible count that cannot be ellipsized.
	status := func(includeFailures bool) string {
		all := parts
		if includeFailures && failed > 0 {
			all = append(all, summary.FailureLabel)
		}
		if interrupted > 0 {
			all = append(all, countLabel(interrupted, tr("1 interrupted"), tr("%d interrupted")))
		}
		return strings.Join(all, " · ")
	}
	summary.TitleLabel = status(false)
	summary.Label = summary.TitleLabel
	if failed > 0 {
		summary.Label = status(true)
	} else if summary.Label == "" {
		summary.Label = summary.CompactLabel
	}
	// Several providers stamp the entire turn's times onto every item.
	// Such a range belongs in the turn footer, not on each activity group.
	if sharedTiming {
		summary.CompletedAtMs = 0
	}
	summary.Failed = failed
	return summary
}
