package view

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	msgfmt "miya/internal/chat/presentation"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

// railMarks is how many of a conversation's messages the rail shows at
// most: past it, marks are taken evenly, the first and the last kept.
const railMarks = 60

// promptRail marks the person's messages down the left of a long
// conversation, to find their way in it: a short line each, the one being
// read longer and brighter. Pointing at one shows the message's start; a
// click goes to it. It lets the pointer through to the list but on its
// marks, and shows only with two messages or more.
func (app *View) promptRail(state *ListHandle, groupsFn func() []msgfmt.MessageGroup) {
	ui.Dynamic(func() {
		groups := groupsFn()
		var rows []int
		for i, g := range groups {
			if g.User && len(msgfmt.DelegationResults(g.Messages[0])) == 0 && msgfmt.MessageSourceOf(g.Messages[0]) == nil {
				rows = append(rows, i)
			}
		}
		if len(rows) < 2 {
			return
		}
		rows = railSample(rows, railMarks)
		reading := ui.NewMemo(func() int {
			first, _ := state.visibleTracked()
			idx := 0
			for k, row := range rows {
				if row <= first {
					idx = k
				}
			}
			return idx
		})
		height, gap := float32(8), float32(2)
		if len(rows) > 30 {
			height, gap = 5, 1
		}
		ui.Column().Key("prompt-rail").Style(s.Position(s.Absolute), s.Left(6), s.Top(0), s.Bottom(0), s.Width(20), s.Justify(s.Center), s.Gap(gap)).PassThrough(true).Children(func() {
			for k, row := range rows {
				k, row := k, row
				content := msgfmt.Message(groups[row].Messages[0]).Content
				preview := textutil.CompactClip(content, 90)
				hovered := ui.NewSignal(false)
				mark := ui.ButtonBase().Key(row).Style(s.Width(20), s.Height(height), s.Align(s.Center), s.Cursor(s.CursorPointer)).
					Label(preview).Tooltip(preview).OnHover(func(in bool) { hovered.Set(in) })
				// The mark grows and brightens on a spring as it is pointed at
				// or read, rather than switch.
				mark.Children(func() {
					ui.Box().Style(
						s.Height(2),
						s.Radius(1),
						s.Width(func() s.Length {
							if hovered.Get() {
								return s.Px(16)
							}
							if k == reading.Get() {
								return s.Px(14)
							}
							return s.Px(8)
						}),
						s.Background(func() s.Color {
							if hovered.Get() {
								return widgets.Ink
							}
							if k == reading.Get() {
								return widgets.Muted
							}
							return widgets.Faint
						}),
						ui.Animate(&ui.Transition{Animation: widgets.SpringQuick, Width: true, Colors: true}),
					)
				})
				mark.OnClick(func() {
					state.ScrollTo(row, s.Start)
				})
			}
		})
	})
}

// railSample is at most n of rows, evenly taken, the first and the last
// kept.
func railSample(rows []int, n int) []int {
	if len(rows) <= n || n < 2 {
		return rows
	}
	out := make([]int, 0, n)
	for k := 0; k < n; k++ {
		out = append(out, rows[k*(len(rows)-1)/(n-1)])
	}
	return out
}
