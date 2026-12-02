package view

import (
	"strings"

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
func (app *View) promptRail(c *ui.Context, state *ui.ListState, groups []msgfmt.MessageGroup) {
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
	first, _ := state.Visible()
	reading := 0
	for k, row := range rows {
		if row <= first {
			reading = k
		}
	}
	height, gap := float32(8), float32(2)
	if len(rows) > 30 {
		height, gap = 5, 1
	}
	ui.Column(c.Key("prompt-rail")).Absolute().Left(6).Top(0).Bottom(0).Width(20).Justify(ui.Center).Gap(gap).PassThrough().Children(func() {
		for k, row := range rows {
			content := msgfmt.Message(groups[row].Messages[0]).Content
			preview := textutil.ClipRunes(strings.Join(strings.Fields(content), " "), 90)
			mark := ui.ButtonBase(c.Key(row)).Size(20, height).AlignItems(ui.Center).Cursor(ui.CursorPointer).
				Label(preview).Tooltip(preview)
			width, color := float32(8), widgets.Faint
			switch {
			case mark.Hovered():
				width, color = 16, widgets.Ink
			case k == reading:
				width, color = 14, widgets.Muted
			}
			// The mark grows and brightens on a spring as it is pointed at
			// or read, rather than switch.
			mark.Children(func() {
				bar := ui.Box(c).Height(2).Radius(1).Background(color).Transition(widgets.HoverColors)
				bar.Width(bar.AnimateTo("width", width, widgets.SpringQuick))
			})
			if mark.Clicked() {
				state.ScrollTo(row, ui.Start)
			}
		}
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
