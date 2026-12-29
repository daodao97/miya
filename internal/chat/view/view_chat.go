package view

import (
	"reflect"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

// sameRenderedGroup reports whether two message groups render identically.
// Runtime IDs reassigned across history reloads are ignored when messages carry
// stable ItemIDs so unchanged rows do not re-parse Markdown or re-layout text.
func sameRenderedGroup(a, b msgfmt.MessageGroup) bool {
	if a.User != b.User || a.TurnID != b.TurnID || a.Streaming != b.Streaming ||
		a.Timestamp != b.Timestamp || a.ShowTimestamp != b.ShowTimestamp ||
		a.DiffStats != b.DiffStats || len(a.Files) != len(b.Files) ||
		len(a.Messages) != len(b.Messages) {
		return false
	}
	if len(a.Files) > 0 && !slices.Equal(a.Files, b.Files) {
		return false
	}
	for i := range a.Messages {
		if !sameRenderedMessage(a.Messages[i], b.Messages[i]) {
			return false
		}
	}
	return true
}

func sameRenderedMessage(a, b model.Message) bool {
	if a.Role != b.Role || a.Content != b.Content || a.Kind != b.Kind ||
		a.Status != b.Status || a.ItemID != b.ItemID || a.TurnID != b.TurnID ||
		a.SentAtMs != b.SentAtMs || a.StartedAtMs != b.StartedAtMs ||
		a.CompletedAtMs != b.CompletedAtMs || a.ExecutionID != b.ExecutionID ||
		a.MemoryControl != b.MemoryControl || a.MemoryTurnID != b.MemoryTurnID ||
		a.HandoffTitle != b.HandoffTitle {
		return false
	}
	if (a.ItemID == "" || a.ItemID == "pending-user") && a.ID != b.ID {
		return false
	}
	if len(a.Images) != len(b.Images) || len(a.Attachments) != len(b.Attachments) ||
		len(a.Parts) != len(b.Parts) || len(a.Delegations) != len(b.Delegations) ||
		len(a.Plan) != len(b.Plan) || len(a.Agents) != len(b.Agents) {
		return false
	}
	if (a.Presentation != nil) != (b.Presentation != nil) ||
		(a.Memory != nil) != (b.Memory != nil) ||
		(a.QuestionAnswer != nil) != (b.QuestionAnswer != nil) ||
		(a.From != nil) != (b.From != nil) ||
		(a.Item != nil) != (b.Item != nil) ||
		(a.DiffStats != nil) != (b.DiffStats != nil) {
		return false
	}
	if len(a.Images) > 0 && !slices.Equal(a.Images, b.Images) {
		return false
	}
	if len(a.Attachments) > 0 && !slices.Equal(a.Attachments, b.Attachments) {
		return false
	}
	if len(a.Parts) > 0 && !reflect.DeepEqual(a.Parts, b.Parts) {
		return false
	}
	if len(a.Delegations) > 0 && !reflect.DeepEqual(a.Delegations, b.Delegations) {
		return false
	}
	if len(a.Plan) > 0 && !reflect.DeepEqual(a.Plan, b.Plan) {
		return false
	}
	if len(a.Agents) > 0 && !reflect.DeepEqual(a.Agents, b.Agents) {
		return false
	}
	if a.Presentation != nil && !reflect.DeepEqual(a.Presentation, b.Presentation) {
		return false
	}
	if a.Memory != nil && !reflect.DeepEqual(a.Memory, b.Memory) {
		return false
	}
	if a.QuestionAnswer != nil && !reflect.DeepEqual(a.QuestionAnswer, b.QuestionAnswer) {
		return false
	}
	if a.From != nil && !reflect.DeepEqual(a.From, b.From) {
		return false
	}
	if a.Item != nil && !reflect.DeepEqual(a.Item, b.Item) {
		return false
	}
	if a.DiffStats != nil && *a.DiffStats != *b.DiffStats {
		return false
	}
	return true
}

// dirtyHintHost is optionally implemented by Host implementations that know
// the earliest message index modified in the latest revision.
type dirtyHintHost interface {
	ViewDirtyHint() (revision, dirtyFrom int)
}

func hostDirtyHint(c Host) (int, int) {
	if h, ok := c.(dirtyHintHost); ok {
		return h.ViewDirtyHint()
	}
	return -1, 0
}

// groupCache keeps the presentation groups of the open conversation until
// the controller changes it, so a frame does not regroup its history.
type GroupCache struct {
	Thread, Revision, Count int
	Busy                    bool
	im                      bool
	turn                    string
	CompletedAt             int64
	StartedAt               int64
	Groups                  []msgfmt.MessageGroup
	starts                  []int
	msgs                    []model.Message
	version                 uint64
}

type groupsSnapshot struct {
	version uint64
	groups  []msgfmt.MessageGroup
}

func (g *GroupCache) Of(c Host) []msgfmt.MessageGroup {
	rev := c.ViewRevision()
	hintRev, dirtyFrom := hostDirtyHint(c)
	return g.ofThread(c.ViewThread(), rev, hintRev, dirtyFrom)
}

func (g *GroupCache) snapshotOf(t model.Thread, revision, hintRev, dirtyFrom int) groupsSnapshot {
	groups := g.ofThread(t, revision, hintRev, dirtyFrom)
	return groupsSnapshot{version: g.version, groups: groups}
}

func (g *GroupCache) group(messages []model.Message) ([]msgfmt.MessageGroup, []int) {
	if g.im {
		return msgfmt.GroupIMMessagesWithStarts(messages)
	}
	return msgfmt.GroupMessagesWithStarts(messages)
}

func (g *GroupCache) ofThread(t model.Thread, revision, hintRev, dirtyFrom int) []msgfmt.MessageGroup {
	if g.Groups != nil && g.Thread == t.ID && g.Revision == revision && g.Count == len(t.Messages) && g.Busy == t.Busy && g.turn == t.TurnID && g.CompletedAt == t.CompletedAtMs && g.StartedAt == t.StartedAtMs {
		return g.Groups
	}
	// Incremental tail regrouping when only messages at >= dirtyFrom changed
	// since the immediately preceding cached revision. Checked before the
	// full-thread renumber check so O(1) tail streaming never scans O(N) history.
	if g.Groups != nil && len(g.Groups) > 0 && len(g.starts) == len(g.Groups) &&
		g.Thread == t.ID && hintRev == revision && g.Revision+1 == revision &&
		dirtyFrom > 0 && dirtyFrom <= len(t.Messages) &&
		g.Busy == t.Busy && g.turn == t.TurnID && g.CompletedAt == t.CompletedAtMs && g.StartedAt == t.StartedAtMs {
		// Find the last group whose start index is strictly before dirtyFrom so
		// its boundary with groups[k-1] is guaranteed unchanged.
		k := len(g.starts) - 1
		for k >= 0 && g.starts[k] >= dirtyFrom {
			k--
		}
		if k > 0 {
			baseIdx := g.starts[k]
			if baseIdx <= len(t.Messages) {
				tail, tailStarts := g.group(t.Messages[baseIdx:])
				if len(tail) > 0 {
					if tail[0].Timestamp != 0 {
						prevTs := g.Groups[k-1].Timestamp
						tail[0].ShowTimestamp = prevTs == 0 || tail[0].Timestamp-prevTs >= 10*60*1000
					}
					tail = msgfmt.ThreadMessageGroups(t, tail)
					for i := range tailStarts {
						tailStarts[i] += baseIdx
					}
					g.Groups = append(g.Groups[:k], tail...)
					g.starts = append(g.starts[:k], tailStarts...)
					if len(g.msgs) >= dirtyFrom {
						g.msgs = append(g.msgs[:dirtyFrom], t.Messages[dirtyFrom:]...)
					} else {
						g.msgs = append(g.msgs[:0], t.Messages...)
					}
					g.Revision = revision
					g.Count = len(t.Messages)
					g.version++
					return g.Groups
				}
			}
		}
	}
	// Fast path: when only runtime message IDs were renumbered (with stable
	// ItemIDs) and every rendered message is visually identical, reuse the
	// cached groups without regrouping or bumping version.
	if g.Groups != nil && g.Thread == t.ID && g.Count == len(t.Messages) && len(g.msgs) == len(t.Messages) &&
		g.Busy == t.Busy && g.turn == t.TurnID && g.CompletedAt == t.CompletedAtMs && g.StartedAt == t.StartedAtMs {
		same := true
		for i := range t.Messages {
			if !sameRenderedMessage(g.msgs[i], t.Messages[i]) {
				same = false
				break
			}
		}
		if same {
			g.Revision = revision
			return g.Groups
		}
	}
	nextVersion := g.version + 1
	msgs := append(g.msgs[:0], t.Messages...)
	*g = GroupCache{
		im:          g.im,
		Thread:      t.ID,
		Revision:    revision,
		Count:       len(t.Messages),
		Busy:        t.Busy,
		turn:        t.TurnID,
		CompletedAt: t.CompletedAtMs,
		StartedAt:   t.StartedAtMs,
		msgs:        msgs,
		version:     nextVersion,
	}
	groups, starts := g.group(t.Messages)
	g.Groups = msgfmt.ThreadMessageGroups(t, groups)
	g.starts = starts
	if g.Groups == nil {
		g.Groups = []msgfmt.MessageGroup{}
	}
	return g.Groups
}

// A project keeps the latest response actions above the composer. A chat
// keeps them with the bubble and shows only live status above the input.
func turnFooterStatus(t model.Thread, groups []msgfmt.MessageGroup, im bool) (string, int) {
	if im {
		if !t.Busy {
			return "", -1
		}
		t.TurnOutputTokens = nil // Omit tokens/s in chat.
	}
	if t.Busy {
		return msgfmt.ThreadWorkingLabel(t), -1
	}
	if last := len(groups) - 1; last >= 0 && !groups[last].User {
		if len(t.BackgroundTasks) > 0 {
			return "", last
		}
		return msgfmt.TurnElapsedLabel(groups[last].Messages, false), last
	}
	return "", -1
}

func diffStatsView(stats model.DiffLineStats, showZero bool) {
	if stats.Added == 0 && stats.Deleted == 0 {
		return
	}
	ui.Row().Style(s.NoShrink(true), s.Gap(3), s.Align(s.Center)).Children(func() {
		if stats.Added > 0 || showZero {
			ui.Textf("+%d", stats.Added).Style(s.TextColor(widgets.Success), s.FontSize(11), widgets.TabularNums)
		}
		if stats.Deleted > 0 || showZero {
			ui.Textf("−%d", stats.Deleted).Style(s.TextColor(widgets.Danger), s.FontSize(11), widgets.TabularNums)
		}
	})
}

func ActivityTitle(m model.Message) string { return msgfmt.Message(m).Title }

func diffView(diff string) {
	ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Background(widgets.CodeBg), s.BorderWidth(1), s.BorderColor(widgets.CodeBorder), s.Radius(8), s.Overflow(s.Clip), s.Padding(6, 0)).Selectable().Children(func() {
		for i, l := range strings.Split(textutil.Bounded(diff), "\n") {
			color := widgets.CodeInk
			var bg s.Color
			switch {
			case strings.HasPrefix(l, "+++") || strings.HasPrefix(l, "---"):
				color = widgets.Muted
			case strings.HasPrefix(l, "+"):
				color, bg = widgets.Added, widgets.AddedBg
			case strings.HasPrefix(l, "-"):
				color, bg = widgets.Failed, widgets.FailedBg
			case strings.HasPrefix(l, "@@"):
				color, bg = widgets.Hunk, widgets.HunkBg
			}
			line := ui.Row().Key(i).Style(s.Width(s.Fill), s.Padding(1, 12))
			if bg.IsSet() {
				line.Style(s.Background(bg))
			}
			line.Children(func() {
				ui.Text(l).Style(s.Grow(1), s.MinWidth(0), s.Font(widgets.MonoFont), s.FontSize(12), s.LineHeight(1.5), s.TextColor(color))
			})
		}
	})
}
