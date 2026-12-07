package view

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

// groupCache keeps the presentation groups of the open conversation until
// the controller changes it, so a frame does not regroup its history.
type GroupCache struct {
	Thread, Revision, Count int
	Busy                    bool
	turn                    string
	CompletedAt             int64
	Groups                  []msgfmt.MessageGroup
}

func (g *GroupCache) Of(c Host) []msgfmt.MessageGroup {
	return g.ofThread(c.ViewThread(), c.ViewRevision())
}

func (g *GroupCache) ofThread(t model.Thread, revision int) []msgfmt.MessageGroup {
	if g.Groups != nil && g.Thread == t.ID && g.Revision == revision && g.Count == len(t.Messages) && g.Busy == t.Busy && g.turn == t.TurnID && g.CompletedAt == t.CompletedAtMs {
		return g.Groups
	}
	*g = GroupCache{Thread: t.ID, Revision: revision, Count: len(t.Messages), Busy: t.Busy, turn: t.TurnID, CompletedAt: t.CompletedAtMs}
	g.Groups = msgfmt.ThreadMessageGroups(t, msgfmt.GroupMessages(t.Messages))
	if g.Groups == nil {
		g.Groups = []msgfmt.MessageGroup{}
	}
	return g.Groups
}

// Keep the current turn above the composer in both states. Older responses
// retain their historical timing; the latest completed response uses this row.
func currentTurnStatus(t model.Thread, groups []msgfmt.MessageGroup) (string, int) {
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
	ui.Row().Style(s.NoShrink(true), s.Gap(4), s.Align(s.Center)).Children(func() {
		if stats.Added > 0 || showZero {
			ui.Textf("+%d", stats.Added).Style(s.TextColor(widgets.Success), s.FontSize(11))
		}
		if stats.Deleted > 0 || showZero {
			ui.Textf("−%d", stats.Deleted).Style(s.TextColor(widgets.Danger), s.FontSize(11))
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
