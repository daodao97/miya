package presentation

import (
	"strconv"
	"strings"

	"miya/internal/chat/model"
	chattext "miya/internal/chat/text"
)

// FileChange is what a reply did to one file: its diff and how many lines
// it added and removed.
type FileChange struct {
	Path  string
	Diff  string
	Stats model.DiffLineStats
}

// TurnFiles are the files a reply changed, in the order it first touched
// them. Codex's diff of a turn, when it sent one, is the account of its
// turn; otherwise its file changes are. Claude Code's and pi's edits give
// diffs of what they replaced: a file written whole counts as added.
func TurnFiles(messages []model.Message) []FileChange {
	var order []string
	files := map[string]*FileChange{}
	add := func(path, diff string) {
		if path = strings.TrimSpace(path); path == "" {
			return
		}
		f := files[path]
		if f == nil {
			f = &FileChange{Path: path}
			files[path] = f
			order = append(order, path)
		}
		if diff != "" {
			if f.Diff != "" && !strings.HasSuffix(f.Diff, "\n") {
				f.Diff += "\n"
			}
			f.Diff += diff
		}
	}
	// A checkpoint diff snapshots the whole reply since the last user prompt;
	// Codex's last turn diff holds the whole turn for its TurnID.
	superseded := model.CheckpointSupersededMessages(messages)
	turnDiff := map[string]string{}
	for i, m := range messages {
		if superseded[i] {
			continue
		}
		if strings.EqualFold(m.Kind, "diff") && !strings.HasPrefix(m.ItemID, "checkpoint:") && strings.TrimSpace(m.Content) != "" {
			turnDiff[m.TurnID] = m.Content
		}
	}
	diffed := map[string]bool{}
	for i, m := range messages {
		if superseded[i] {
			continue
		}
		switch strings.ToLower(m.Kind) {
		case "diff":
			if strings.HasPrefix(m.ItemID, "checkpoint:") {
				for _, part := range splitUnifiedDiff(m.Content) {
					add(part.Path, part.Diff)
				}
				continue
			}
			if diffed[m.TurnID] {
				continue
			}
			diffed[m.TurnID] = true
			for _, part := range splitUnifiedDiff(turnDiff[m.TurnID]) {
				add(part.Path, part.Diff)
			}
		case "filechange":
			if _, ok := turnDiff[m.TurnID]; ok || m.Status != "completed" || m.Item == nil {
				continue
			}
			for _, change := range m.Item.Changes {
				add(change.Path, change.Diff)
			}
		case "claudetool":
			if _, ok := turnDiff[m.TurnID]; ok {
				continue
			}
			if m.Status == "failed" || m.Status == "inProgress" || m.Status == "in_progress" || m.Status == "interrupted" {
				continue
			}
			name, input := chattext.ToolCall(m)
			path := chattext.InputString(input, "file_path", "path")
			switch name {
			case "Edit":
				add(path, editDiff(inputText(input, "old_string", "oldText"), inputText(input, "new_string", "newText")))
			case "MultiEdit":
				edits, _ := input["edits"].([]any)
				for _, e := range edits {
					if e, ok := e.(map[string]any); ok {
						add(path, editDiff(inputText(e, "old_string", "oldText"), inputText(e, "new_string", "newText")))
					}
				}
			case "Write":
				add(path, editDiff("", inputText(input, "content")))
			}
		default:
			if _, ok := turnDiff[m.TurnID]; ok || m.Presentation == nil || len(m.Presentation.Changes) == 0 {
				continue
			}
			if m.Status == "failed" || m.Status == "inProgress" || m.Status == "in_progress" || m.Status == "interrupted" {
				continue
			}
			for _, change := range m.Presentation.Changes {
				add(change.Path, change.Diff)
			}
		}
	}
	out := make([]FileChange, 0, len(order))
	for _, path := range order {
		f := files[path]
		f.Stats = model.CountDiffLines(f.Diff)
		out = append(out, *f)
	}
	return out
}

// FilesStats is the lines files added and removed together.
func FilesStats(files []FileChange) model.DiffLineStats {
	var total model.DiffLineStats
	for _, f := range files {
		total.Added += f.Stats.Added
		total.Deleted += f.Stats.Deleted
	}
	return total
}

func inputText(input map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := input[k].(string); ok {
			return s
		}
	}
	return ""
}

// editDiff is a hunk replacing old with new, as an edit tool did.
func editDiff(old, new string) string {
	if old == new {
		return ""
	}
	lines := func(s string) []string {
		if s == "" {
			return nil
		}
		return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	}
	before, after := lines(old), lines(new)
	var b strings.Builder
	b.WriteString("@@ -1")
	if len(before) != 1 {
		b.WriteString("," + strconv.Itoa(len(before)))
	}
	b.WriteString(" +1")
	if len(after) != 1 {
		b.WriteString("," + strconv.Itoa(len(after)))
	}
	b.WriteString(" @@\n")
	for _, l := range before {
		b.WriteString("-" + l + "\n")
	}
	for _, l := range after {
		b.WriteString("+" + l + "\n")
	}
	return b.String()
}

// splitUnifiedDiff is a diff of several files, as git writes one, file by
// file.
func splitUnifiedDiff(diff string) []FileChange {
	var out []FileChange
	var cur *FileChange
	var body strings.Builder
	// hunks: the file's changes began, and +++/--- lines are changes.
	hunks := false
	flush := func() {
		if cur != nil {
			cur.Diff = body.String()
			out = append(out, *cur)
		}
		cur, hunks = nil, false
		body.Reset()
	}
	for line := range strings.Lines(diff) {
		trimmed := strings.TrimRight(line, "\r\n")
		switch {
		case strings.HasPrefix(trimmed, "diff --git "):
			flush()
			cur = &FileChange{Path: gitHeaderPath(trimmed)}
			continue
		case cur == nil && strings.HasPrefix(trimmed, "--- "):
			// A diff without git's headers starts a file here.
			flush()
			cur = &FileChange{}
		case cur == nil:
			continue
		}
		switch {
		case strings.HasPrefix(trimmed, "@@"):
			hunks = true
		case hunks:
		case strings.HasPrefix(trimmed, "+++ "):
			if p := diffSidePath(trimmed[4:]); p != "" {
				cur.Path = p
			}
		case strings.HasPrefix(trimmed, "--- ") && cur.Path == "":
			cur.Path = diffSidePath(trimmed[4:])
		}
		body.WriteString(line)
	}
	flush()
	return out
}

// gitHeaderPath is the new side's path of "diff --git a/x b/y".
func gitHeaderPath(header string) string {
	rest := strings.TrimPrefix(header, "diff --git ")
	if i := strings.LastIndex(rest, " b/"); i >= 0 {
		return rest[i+3:]
	}
	return ""
}

// diffSidePath is the path of a ---/+++ line, without git's a/ or b/, and
// none for /dev/null.
func diffSidePath(side string) string {
	side, _, _ = strings.Cut(side, "\t")
	if side == "/dev/null" {
		return ""
	}
	if strings.HasPrefix(side, "a/") || strings.HasPrefix(side, "b/") {
		return side[2:]
	}
	return side
}
