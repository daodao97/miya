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
	avatar, builtin := "", false
	if app.IMAvatar != nil {
		avatar, builtin = app.IMAvatar(name)
	}
	ref, ok := model.ParseThreadURL(thread)
	linked := ok && app.Md.OnLink != nil
	if app.Mobile {
		// On phones, render bot replies full-width directly on the canvas (like
		// ChatGPT/Claude/Poe iOS) with a compact top speaker header so long
		// Markdown, code blocks, and OpenUI cards avoid narrow bubbles and
		// card-in-card nesting.
		ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(6), s.Align(s.Start)).Children(func() {
			var header ui.Element
			if linked {
				header = widgets.Quiet().Style(widgets.HoverColors, s.PaddingX(0), s.MinWidth(44), s.MinHeight(44), s.Margin(-10, 0, -10, 0))
				app.bindDelegationLink(header, ref)
			} else {
				header = ui.Row()
			}
			header.Style(s.MaxWidth(s.Percent(100)), s.MinWidth(0), s.Align(s.Center), s.Gap(8)).Children(func() {
				widgets.BotAvatarBySpec(avatar, name, name, false, builtin, 22, widgets.Chosen, widgets.Ink)
				ui.Text(name).Style(s.MinWidth(0), s.Shrink(1), s.FontSize(14), s.FontWeight(600), s.TextColor(widgets.Ink), s.SingleLine(true), s.Ellipsis("…"))
				if linked {
					widgets.Icon("arrow-up-right", 13, widgets.Muted).Style(s.NoShrink(true))
				}
			})
			ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(6)).Children(body)
		})
		return
	}
	ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Start), s.Gap(9)).Children(func() {
		widgets.BotAvatarBySpec(avatar, name, name, false, builtin, 32, widgets.Chosen, widgets.Ink)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(5), s.Align(s.Start), s.Padding(0, 18, 0, 0)).Children(func() {
			var header ui.Element
			if linked {
				header = widgets.Quiet().Style(widgets.HoverColors, s.PaddingX(0), s.Height(24))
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
			ui.Column().Style(s.MaxWidth(s.Percent(100)), s.MinWidth(0), s.Background(widgets.Bubble), s.Radius(4, 16, 16, 16), s.Padding(12, 16), s.Gap(6)).Children(body)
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
	// Interactive pages and generated images are deliverables, even when their calls are folded.
	pad := s.Padding(0, 0, 0, 41)
	if app.Mobile {
		pad = s.Padding(0)
	}
	ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), pad).Children(func() {
		app.generatedImagesView(func() msgfmt.ActivityRun {
			return msgfmt.ActivityRun{Activity: true, Messages: activity().Messages}
		})
	})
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
	pad := s.Padding(2, 0, 0, 41)
	if app.Mobile {
		pad = s.Padding(4, 0, 0, 0)
	}
	ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), pad, s.Gap(4)).Children(func() {
		header := widgets.Quiet().Key("im-activity").Label(tr("Agent activity")).Role(ui.RoleDisclosure).Expanded(open).
			Style(widgets.HoverColors, s.Height(app.activityRowHeight()), s.MaxWidth(s.Percent(100)), s.AlignSelf(s.Start), s.PaddingX(0), s.Gap(6))
		if app.Mobile {
			header.Children(func() {
				ui.Dynamic(func() {
					label, warn := imActivityLabel(activity().Messages)
					color, bg, border := widgets.Muted, widgets.Bubble, widgets.Line
					if warn {
						color, bg, border = widgets.WarnInk, widgets.WarnBg, widgets.WarnLine
					}
					ui.Row().Style(
						s.Height(30), s.MaxWidth(s.Percent(100)), s.MinWidth(0),
						s.Padding(0, 10, 0, 9), s.Radius(15), s.Gap(6), s.Align(s.Center),
						s.Background(bg), s.BorderWidth(0.5), s.BorderColor(border),
					).Children(func() {
						widgets.Icon("stack-2", 13, color)
						ui.Text(label).Style(s.MinWidth(0), s.Shrink(1), s.TextColor(color), s.FontSize(12), s.FontWeight(500), s.FontFeatures("tnum"), s.SingleLine(true), s.Ellipsis("…"))
						app.Chevron(open)
					})
				})
			})
		} else {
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
		}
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
	var running, failed, blocked, attention, missing, ready bool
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
			missing = missing || task.MissingReport
			ready = ready || task.ResultReady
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
	if missing {
		return label + " · " + tr("No report received"), true
	}
	if failed {
		return label + " · " + tr("Failed or stopped"), true
	}
	if running {
		return label + " · " + tr("Working…"), false
	}
	if ready {
		return label + " · " + tr("Result ready"), false
	}
	return label, false
}
