package view

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	dg "miya/internal/delegation"
	"miya/internal/widgets"
)

func (app *View) imName() string {
	if app.IMName == nil {
		return ""
	}
	return app.IMName()
}

// The author's name opens the member's own session when one is available.
func (app *View) incoming(name, thread string, body func()) {
	if name == "" {
		body()
		return
	}
	ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Start), s.Gap(9)).Children(func() {
		widgets.BotAvatar(name, false, 32)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(5), s.Align(s.Start), s.Padding(0, 18, 0, 0)).Children(func() {
			ref, ok := model.ParseThreadURL(thread)
			linked := ok && app.Md.OnLink != nil
			var header ui.Element
			if linked {
				header = widgets.Quiet().Style(widgets.HoverColors, s.PaddingX(0), s.Height(24))
				if app.Mobile {
					header.Style(s.MinWidth(44), s.Height(44), s.Margin(-8, 0, -4, 0))
				}
				app.bindDelegationLink(header, ref)
			} else {
				header = ui.Row()
			}
			header.Style(s.MaxWidth(s.Percent(100)), s.MinWidth(0), s.Align(s.Center), s.Gap(5)).Children(func() {
				ui.Text(name).Style(s.MinWidth(0), s.Shrink(1), s.FontSize(13), s.FontWeight(500), s.TextColor(widgets.Ink.Mix(widgets.Muted, .68)), s.SingleLine(true), s.Ellipsis("…"))
				if linked {
					widgets.Icon("arrow-up-right", 13, widgets.Muted).Style(s.NoShrink(true))
				}
			})
			ui.Column().Style(s.MaxWidth(s.Percent(100)), s.MinWidth(0), s.Background(widgets.Bubble), s.Radius(4, 16, 16, 16), s.Padding(10, 14), s.Gap(5)).Children(body)
		})
	})
}

// Keep the original Markdown items mounted inside one bubble. In particular,
// adding an activity or a resumed reply must not reset selection or translation.
func (app *View) imReply(sender string, group func() msgfmt.MessageGroup, rows *ListHandle) {
	type parts struct{ text, activity, notices msgfmt.MessageGroup }
	split := ui.NewMemoFunc(func() parts {
		g := group()
		var p parts
		for i, m := range g.Messages {
			part := &p.notices
			switch m.Role {
			case "assistant":
				part = &p.text
			case "tool", "activity", "user": // user here is an internal receipt
				part = &p.activity
			}
			part.ID = g.ID
			part.Messages = append(part.Messages, m)
			part.Streaming = g.Streaming && i == len(g.Messages)-1
		}
		return p
	}, nil)
	hasText := func() bool { return len(split.Get().text.Messages) > 0 }
	// Text deltas should not rebuild an expanded activity or its pages.
	activity := ui.NewMemoFunc(func() msgfmt.MessageGroup { return split.Get().activity }, sameRenderedGroup).Get
	ui.Show(hasText, func() {
		app.incoming(sender, "", func() {
			ui.Column().Style(s.Width(s.Fill), s.MinWidth(0)).Children(func() {
				app.replyRuns(func() msgfmt.MessageGroup { return split.Get().text }, rows, false)
			})
		})
		ui.Show(func() bool { return len(activity().Messages) > 0 }, func() {
			app.imActivities(activity, rows)
		})
		// Errors (including retry) and explicit memory notices stay visible.
		app.replyRuns(func() msgfmt.MessageGroup { return split.Get().notices }, rows, false)
	}, func() {
		// Before the first text arrives show the live action in place.
		app.replyRuns(group, rows, false)
	})
	// Interactive pages are deliverables, even when their calls are folded.
	app.generatedRows(func() msgfmt.ActivityRun {
		return msgfmt.ActivityRun{Activity: true, Messages: activity().Messages}
	}, rows)
}

func (app *View) setIMActivityOpen(id int, open bool) {
	if app.imActivityOpen == nil {
		app.imActivityOpen = make(map[int]bool)
	}
	app.imActivityOpen[id] = open
	app.bumpOpen()
}

func (app *View) imActivities(activity func() msgfmt.MessageGroup, rows *ListHandle) {
	id := ui.Untrack(activity).ID
	open := func() bool {
		_ = app.sigOpenRev().Get()
		return app.imActivityOpen[id]
	}
	ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Padding(2, 0, 0, 41), s.Gap(4)).Children(func() {
		header := widgets.Quiet().Key("im-activity").Label(tr("Agent activity")).Role(ui.RoleDisclosure).Expanded(open).
			Style(widgets.HoverColors, s.Height(app.activityRowHeight()), s.MaxWidth(s.Percent(100)), s.AlignSelf(s.Start), s.PaddingX(0), s.Gap(6))
		header.Children(func() {
			ui.Dynamic(func() {
				label, warn := imActivityLabel(activity().Messages)
				color := widgets.Muted
				if warn {
					color = widgets.WarnInk
				}
				widgets.Icon("stack-2", 14, color)
				ui.Text(label).Style(s.MinWidth(0), s.TextColor(color), s.FontSize(12), s.FontFeatures("tnum"), s.SingleLine(true), s.Ellipsis("…"))
			})
			app.Chevron(open)
		})
		header.OnClick(func() {
			// On a phone, let the last row scroll the newly revealed
			// details above the floating composer. Keep older rows anchored.
			if !app.Mobile || open() || !rows.AtEnd() {
				holdList(rows)
			}
			app.setIMActivityOpen(id, !open())
		})
		ui.Show(open, func() {
			ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), widgets.FoldReveal).Children(func() {
				app.replyRuns(activity, rows, false)
			})
		})
	})
}

// A folded timeline must still signal that the user is needed.
func imActivityLabel(messages []model.Message) (string, bool) {
	label := tr("1 activity")
	if len(messages) > 1 {
		label = fmt.Sprintf(tr("%d activities"), len(messages))
	}
	var running, failed, blocked, attention bool
	for _, m := range messages {
		switch m.Status {
		case "failed", "interrupted":
			failed = true
		case "inProgress", "in_progress", "running":
			running = true
		}
		for _, task := range m.Delegations {
			if task.Waiting {
				return label + " · " + tr("Waiting for you"), true
			}
			blocked = blocked || task.Blocked != ""
			switch dg.State(task.State) {
			case dg.Queued, dg.Starting, dg.Running:
				running = true
			case dg.Failed, dg.Interrupted:
				failed = true
			case dg.NeedsAttention:
				attention = true
			}
		}
	}
	if blocked {
		return label + " · " + tr("Blocked actions"), true
	}
	if attention {
		return label + " · " + tr("Needs attention"), true
	}
	if failed {
		return label + " · " + tr("Failed or stopped"), true
	}
	if running {
		return label + " · " + tr("Working…"), false
	}
	return label, false
}
