package model

import (
	"regexp"
	"strconv"
	"strings"
)

var diffHunkHeader = regexp.MustCompile(`^@@ -\d+(?:,(\d+))? \+\d+(?:,(\d+))? @@`)

// Count the full protocol diff before its displayed text is bounded. Hunk
// lengths distinguish file headers from changed lines beginning with +++/---.
func CountDiffLines(diff string) DiffLineStats {
	var stats DiffLineStats
	var oldLeft, newLeft int
	for line := range strings.Lines(diff) {
		if strings.HasPrefix(line, "@@ -") {
			if h := diffHunkHeader.FindStringSubmatch(line); h != nil {
				oldLeft, newLeft = 1, 1
				if h[1] != "" {
					oldLeft, _ = strconv.Atoi(h[1])
				}
				if h[2] != "" {
					newLeft, _ = strconv.Atoi(h[2])
				}
				continue
			}
		}
		inHunk := oldLeft > 0 || newLeft > 0
		switch {
		case strings.HasPrefix(line, "diff "):
			oldLeft, newLeft = 0, 0
		case !inHunk && (strings.HasPrefix(line, "+++ ") || strings.HasPrefix(line, "--- ")):
			continue
		case strings.HasPrefix(line, "+"):
			stats.Added++
			if inHunk {
				newLeft--
			}
		case strings.HasPrefix(line, "-"):
			stats.Deleted++
			if inHunk {
				oldLeft--
			}
		case inHunk && strings.HasPrefix(line, " "):
			oldLeft--
			newLeft--
		}
	}
	return stats
}

// CheckpointSupersededMessages marks messages in each user turn that precede a
// non-empty checkpoint:* diff message, since the checkpoint snapshot already
// accounts for the repository edits made earlier in that turn.
func CheckpointSupersededMessages(messages []Message) []bool {
	superseded := make([]bool, len(messages))
	covered := false
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		if m.Role == "user" {
			covered = false
			continue
		}
		if strings.EqualFold(m.Kind, "diff") && strings.HasPrefix(m.ItemID, "checkpoint:") && (m.DiffStats != nil || strings.TrimSpace(m.Content) != "") {
			if covered {
				superseded[i] = true
			}
			covered = true
			continue
		}
		if covered {
			superseded[i] = true
		}
	}
	return superseded
}

// The latest turn diff already includes its fileChange items. Fall back to
// completed file changes for history, where turn/diff events are unavailable.
func TurnDiffStats(messages []Message) DiffLineStats {
	superseded := CheckpointSupersededMessages(messages)
	type turnStats struct {
		diff, files DiffLineStats
		hasDiff     bool
	}
	var checkpointTotal DiffLineStats
	turns := map[string]turnStats{}
	for i, m := range messages {
		if superseded[i] {
			continue
		}
		if strings.EqualFold(m.Kind, "diff") && strings.HasPrefix(m.ItemID, "checkpoint:") {
			var stats DiffLineStats
			if m.DiffStats != nil {
				stats = *m.DiffStats
			} else {
				stats = CountDiffLines(m.Content)
			}
			checkpointTotal.Added += stats.Added
			checkpointTotal.Deleted += stats.Deleted
			continue
		}
		s := turns[m.TurnID]
		switch strings.ToLower(m.Kind) {
		case "diff":
			if m.DiffStats == nil && strings.TrimSpace(m.Content) == "" {
				continue
			}
			s.hasDiff = true
			if m.DiffStats != nil {
				s.diff = *m.DiffStats
			} else {
				s.diff = CountDiffLines(m.Content)
			}
		case "filechange":
			if m.Status != "completed" || m.Item == nil {
				continue
			}
			for _, change := range m.Item.Changes {
				stats := CountDiffLines(change.Diff)
				s.files.Added += stats.Added
				s.files.Deleted += stats.Deleted
			}
		default:
			if m.Status != "completed" || m.Presentation == nil || len(m.Presentation.Changes) == 0 {
				continue
			}
			for _, change := range m.Presentation.Changes {
				stats := CountDiffLines(change.Diff)
				s.files.Added += stats.Added
				s.files.Deleted += stats.Deleted
			}
		}
		turns[m.TurnID] = s
	}
	total := checkpointTotal
	for _, s := range turns {
		stats := s.files
		if s.hasDiff {
			stats = s.diff
		}
		total.Added += stats.Added
		total.Deleted += stats.Deleted
	}
	return total
}
