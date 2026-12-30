package claude

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"miya/internal/agent/cli"
	agentpolicy "miya/internal/agent/policy"
	"miya/internal/appdir"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/fsutil"
	"miya/locales"
)

// claudeErrorMessage explains an empty result, which Claude Code reports as
// a diagnostic such as "[ede_diagnostic] … stop_reason=null" when the
// request got no answer, keeping its own words below.
func ErrorMessage(message string, hadOutput, customCommand bool) string {
	if hadOutput && !strings.Contains(message, "ede_diagnostic") {
		return message
	}
	hint := "Claude Code returned no response. Check your connection and sign-in status, then try again."
	if customCommand {
		hint = "Claude Code returned no response. Check proxy or API settings in the custom launch command under Settings → General, or clear the command and try again."
	}
	return hint + "\n\nOriginal error: " + message
}

func HistoryPath(id string) string {
	if id == "" || filepath.Base(id) != id {
		return ""
	}
	dir := appdir.File("quickgui-claude")
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, id+".json")
}

// HistoryPathFor returns the local history file path for a conversation under
// profileID. Empty or legacy profileID keeps the original path; non-legacy
// profiles store under an isolated per-profile subdirectory so identical
// session IDs across profiles never overwrite one another.
func HistoryPathFor(profileID, id string) string {
	pid := strings.TrimSpace(profileID)
	if pid == "" || pid == "claude-code-default" {
		return HistoryPath(id)
	}
	if id == "" || filepath.Base(id) != id {
		return ""
	}
	if filepath.Base(pid) != pid || strings.Contains(pid, "..") || strings.ContainsAny(pid, `/\`) {
		return ""
	}
	dir := appdir.File("quickgui-claude")
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "profiles", pid, id+".json")
}

func Input(text string, paths []string) ([]map[string]any, error) {
	blocks := []map[string]any{{"type": "text", "text": text}}
	for _, p := range paths {
		typ, data, isImage, err := cli.ReadImageAttachment(p, 20<<20)
		if isImage {
			if errors.Is(err, cli.ErrImageTooLarge) {
				return nil, fmt.Errorf("Image is too large: %s", filepath.Base(p))
			}
			if err != nil {
				return nil, err
			}
			blocks = append(blocks, map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": typ, "data": data}})
		} else {
			blocks = append(blocks, map[string]any{"type": "text", "text": "Attached file: " + p})
		}
	}
	return blocks, nil
}

// claudePermissionMode maps the app's permission choices to Claude Code's
// modes, so one picker serves both agents.
func PermissionMode(policy string) string {
	switch agentpolicy.Normalize(policy) {
	case "never":
		return "bypassPermissions"
	case "on-failure":
		return "auto"
	// An automation's access level. Read asks for everything, and Miya
	// allows only read-only commands: plan mode would send Bash to a safety
	// check that is unavailable here and refuse even git log. Edit takes
	// file edits and asks for anything else, which Miya answers.
	case agentpolicy.Read, agentpolicy.Query:
		return "manual"
	case agentpolicy.Edit:
		return "acceptEdits"
	default:
		return "manual"
	}
}

// claudeTextKey is the message a complete text block of a reply fills in.
// Claude Code sends each block of a reply in its own assistant frame, where
// it is at index 0, while streamed deltas carry the block's index in the
// whole reply; so the block completes the streamed message of its text, and
// an unstreamed block takes the first key no other text holds.
func TextKey(t *model.Thread, messageID string, index int, text string) string {
	return blockKey(t, messageID+":", index, text, "assistant")
}

// Thinking blocks use a separate namespace because complete assistant frames
// carry one block at index zero, while stream events use the original index.
func ThinkingKey(t *model.Thread, messageID string, index int, text string) string {
	return blockKey(t, messageID+":thinking:", index, text, "activity")
}

func blockKey(t *model.Thread, prefix string, index int, text, role string) string {
	partial := ""
	used := map[string]bool{}
	for _, m := range t.Messages {
		if m.Role != role || !strings.HasPrefix(m.ItemID, prefix) {
			continue
		}
		if m.Content == text {
			return m.ItemID
		}
		if partial == "" && (m.Content != "" || role == "activity") && strings.HasPrefix(text, m.Content) {
			partial = m.ItemID
		}
		used[m.ItemID] = true
	}
	if partial != "" {
		return partial
	}
	for k := index; ; k++ {
		if key := fmt.Sprintf("%s%d", prefix, k); !used[key] {
			return key
		}
	}
}

func SaveHistory(t model.Thread) {
	SaveHistoryFor(t.ProfileID, t)
}

func SaveHistoryFor(profileID string, t model.Thread) {
	p := HistoryPathFor(profileID, t.ServerID)
	if p == "" {
		return
	}
	_ = fsutil.WritePrivateJSON(p, t)
}

// turnHasOutput reports whether the turn since the last prompt produced a
// reply or a tool call.
func TurnHasOutput(messages []model.Message) bool {
	return msgfmt.TurnHasOutput(messages)
}

func ModelName(v string) string {
	if n, ok := claudeModelNames[v]; ok {
		return n
	}
	return v
}

// claudeModelNames are the names of Claude's models and aliases.
var claudeModelNames = map[string]string{
	"claude-fable-5-1":  "Claude Fable 5.1",
	"claude-opus-5-5":   "Claude Opus 5.5",
	"claude-sonnet-5-5": "Claude Sonnet 5.5",
	"claude-haiku-5-5":  "Claude Haiku 5.5",
	"fable":             tr("Fable (latest)"),
	"opus":              tr("Opus (latest)"),
	"sonnet":            tr("Sonnet (latest)"),
	"haiku":             tr("Haiku (latest)"),
}

func tr(s string) string { return locales.T(s) }
