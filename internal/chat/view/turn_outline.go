package view

import (
	"strings"

	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
)

// TurnOutlineEntry summarizes one user turn in a conversation for quick
// outline navigation, including aggregate diff stats from its reply.
type TurnOutlineEntry struct {
	Turn       int
	GroupIndex int
	Preview    string
	Timestamp  int64
	Added      int
	Deleted    int
	Files      int
}

// TurnOutline extracts user turns from grouped messages so long conversations
// can jump directly to any prompt and see which turns modified code.
func TurnOutline(groups []msgfmt.MessageGroup) []TurnOutlineEntry {
	var out []TurnOutlineEntry
	for i, g := range groups {
		if len(g.Messages) == 0 {
			continue
		}
		if g.Messages[0].Role == "user" {
			m := g.Messages[0]
			if len(msgfmt.DelegationResults(m)) > 0 || msgfmt.MessageSourceOf(m) != nil {
				continue
			}
			raw := msgfmt.WithoutBotIntro(msgfmt.Message(m).Content)
			preview := strings.Join(strings.Fields(raw), " ")
			if preview == "" && len(m.Images) > 0 {
				preview = tr("Image attachment")
			}
			if preview == "" {
				continue
			}
			runes := []rune(preview)
			if len(runes) > 84 {
				preview = string(runes[:84]) + "…"
			}
			out = append(out, TurnOutlineEntry{
				Turn:       len(out) + 1,
				GroupIndex: i,
				Preview:    preview,
				Timestamp:  g.Timestamp,
			})
			continue
		}
		if len(out) == 0 {
			continue
		}
		last := &out[len(out)-1]
		if len(g.Files) > 0 {
			stats := msgfmt.FilesStats(g.Files)
			last.Added += stats.Added
			last.Deleted += stats.Deleted
			last.Files += len(g.Files)
		} else if g.DiffStats.Added > 0 || g.DiffStats.Deleted > 0 {
			last.Added += g.DiffStats.Added
			last.Deleted += g.DiffStats.Deleted
		}
	}
	return out
}

// TurnOutlineFor returns the turn outline for thread t using the same message
// grouping rules as MessageList.
func TurnOutlineFor(t model.Thread, _ bool) []TurnOutlineEntry {
	if len(t.Messages) == 0 {
		return nil
	}
	return TurnOutline(msgfmt.GroupMessages(t.Messages))
}
