package view

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/chat/subagent"
	"miya/internal/widgets"
)

const (
	liveTailMaxItems      = 2
	planStreamingMaxSteps = 7
	failedFilterMinItems  = 8
	expandedScrollMinRows = 12
)

func (app *View) sigLiveTick() *ui.Signal[uint64] {
	if app.liveTick == nil {
		app.liveTick = ui.NewSignal[uint64](0)
	}
	return app.liveTick
}

func (app *View) isPlanOpen(groupID int, streaming bool) bool {
	_ = app.sigOpenRev().Get()
	if open, set := app.planOpen[groupID]; set {
		return open
	}
	return streaming
}

func (app *View) togglePlanOpen(groupID int, streaming bool) {
	if app.planOpen == nil {
		app.planOpen = map[int]bool{}
	}
	cur := streaming
	if open, set := app.planOpen[groupID]; set {
		cur = open
	}
	app.planOpen[groupID] = !cur
	app.bumpOpen()
}

func (app *View) isFailedOnly(runID int) bool {
	_ = app.sigOpenRev().Get()
	return app.failedOnly[runID]
}

func (app *View) setFailedOnly(runID int, on bool) {
	if app.failedOnly == nil {
		app.failedOnly = map[int]bool{}
	}
	if app.failedOnly[runID] == on {
		return
	}
	app.failedOnly[runID] = on
	app.bumpOpen()
}

func (app *View) isSubGroupOpen(id int) bool {
	_ = app.sigOpenRev().Get()
	return app.subGroupOpen[id]
}

func (app *View) toggleSubGroupOpen(id int) {
	if app.subGroupOpen == nil {
		app.subGroupOpen = map[int]bool{}
	}
	app.subGroupOpen[id] = !app.subGroupOpen[id]
	app.bumpOpen()
}

func (app *View) activityRunView(run msgfmt.ActivityRun, streaming bool, rows *ListHandle) {
	if !run.Activity || len(run.Messages) == 1 {
		app.messageView(run.Messages[0], streaming, rows)
		return
	}
	summary := msgfmt.SummarizeActivities(run.Messages)
	agents := subagent.Latest(run.Messages)
	label := summary.Label
	if count := subagent.Counts(agents); count != "" {
		label += " · " + count
	}
	isExpanded := func() bool { return app.isOpen(-run.ID) }
	liveItems := msgfmt.LiveTailActivities(run.Messages, liveTailMaxItems)
	failedItems := msgfmt.FailedActivities(run.Messages)
	showLiveTail := streaming && len(liveItems) > 0
	showFailedCue := len(failedItems) > 0 && !showLiveTail
	ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		header := widgets.Quiet().Key("header").Style(widgets.HoverColors, s.Width(s.Fill), s.Height(s.Auto), s.MinHeight(app.activityRowHeight()), s.Padding(0, 0), s.Gap(6)).
			Role(ui.RoleDisclosure).Expanded(isExpanded).Label(label)
		header.Children(func() {
			if summary.Running || subagent.AnyActive(agents) {
				ui.Spinner().Style(s.FontSize(12), s.NoShrink(true))
			}
			widgets.MutedText(label).Style(s.MinWidth(0), s.Shrink(1), s.Wrap(true))
			diffStatsView(summary.DiffStats, false)
			app.Chevron(isExpanded)
		})
		header.OnClick(func() {
			holdList(rows)
			app.toggleOpen(-run.ID)
		})

		// Collapsed live tail: surfaces what is executing right now without
		// auto-expanding the full completed history.
		ui.Show(func() bool { return !isExpanded() && showLiveTail }, func() {
			ui.Column().Key("live-tail").Style(
				s.Width(s.Fill), s.MinWidth(0), s.Gap(2),
				s.Margin(0, 0, 0, 6), s.Padding(2, 0, 2, 12),
				s.BorderColor(widgets.Line), s.BorderWidth(0, 0, 0, 1),
				widgets.SwapFade,
			).Children(func() {
				for _, m := range liveItems {
					m := m
					ui.Column().Key(msgfmt.MessageViewKey(m)).Style(s.Width(s.Fill), s.MinWidth(0)).Children(func() {
						app.liveTailRow(m, func() {
							holdList(rows)
							app.setOpen(-run.ID, true)
						})
					})
				}
			})
		})

		// Collapsed failure cue: lets the user see and jump straight to failed
		// activities instead of hunting through hundreds of collapsed items.
		ui.Show(func() bool { return !isExpanded() && showFailedCue }, func() {
			lastFailed := failedItems[len(failedItems)-1]
			app.failedCueRow(lastFailed, len(failedItems), func() {
				holdList(rows)
				if len(run.Messages) >= failedFilterMinItems {
					app.setFailedOnly(run.ID, true)
				}
				app.setOpen(-run.ID, true)
			})
		})

		// Collapsed activity details are not built until expanded.
		ui.Show(isExpanded, func() {
			app.expandedActivityDetails(run, streaming, len(failedItems), rows)
		})
	})
}

func (app *View) liveTailRow(m model.Message, onOpen func()) {
	presented := msgfmt.Message(m)
	title := msgfmt.NativeText(presented.Title)
	if sub := subagent.Summary(m.Agents); sub != "" {
		title += " · " + msgfmt.NativeText(sub)
	}
	preview := ""
	if strings.EqualFold(m.Kind, "reasoning") {
		preview = msgfmt.ReasoningPreview(presented.Content)
	}
	rowH := float32(24)
	if app.Mobile {
		rowH = 36
	}
	btn := widgets.Quiet().Key("tail-row").Style(
		widgets.HoverColors, s.Width(s.Fill), s.MinWidth(0),
		s.Height(s.Auto), s.MinHeight(rowH), s.Padding(2, 4), s.Gap(6),
	).Label(title)
	btn.Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Gap(6)).Children(func() {
				liveAccentDot()
				widgets.Icon(presented.Icon, 13, widgets.Muted).Style(s.NoShrink(true))
				ui.Text(title).Style(
					s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"),
					s.FontSize(12), s.TextColor(widgets.Ink),
				)
				if m.StartedAtMs > 0 {
					ui.Dynamic(func() {
						_ = app.sigLiveTick().Get()
						elapsed := time.Now().UnixMilli() - m.StartedAtMs
						if elapsed >= 1000 {
							ui.Text(msgfmt.FormatElapsed(elapsed)).Style(
								s.NoShrink(true), s.SingleLine(true),
								s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(widgets.Muted),
							)
						}
					})
				}
			})
			if preview != "" {
				ui.Text(msgfmt.NativeText(preview)).Style(
					s.Width(s.Fill), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"),
					s.Padding(0, 0, 0, 18), s.FontSize(11), s.TextColor(widgets.Muted),
				)
			}
		})
	})
	btn.OnClick(onOpen)
}

func (app *View) failedCueRow(last model.Message, count int, onOpen func()) {
	title := msgfmt.NativeText(msgfmt.Message(last).Title)
	if count > 1 {
		title = fmt.Sprintf("%s (+%d)", title, count-1)
	}
	rowH := float32(24)
	if app.Mobile {
		rowH = 36
	}
	ui.Column().Key("failed-cue").Style(
		s.Width(s.Fill), s.MinWidth(0),
		s.Margin(0, 0, 0, 6), s.Padding(2, 0, 2, 12),
		s.BorderColor(widgets.Failed.Alpha(0.45)), s.BorderWidth(0, 0, 0, 1),
	).Children(func() {
		btn := widgets.Quiet().Key("failed-btn").Style(
			widgets.HoverColors, s.Width(s.Fill), s.MinWidth(0),
			s.Height(s.Auto), s.MinHeight(rowH), s.Padding(2, 4), s.Gap(6),
		).Label(title)
		btn.Children(func() {
			widgets.Icon("alert-circle", 13, widgets.Failed).Style(s.NoShrink(true))
			ui.Text(title).Style(
				s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"),
				s.FontSize(12), s.TextColor(widgets.Failed),
			)
		})
		btn.OnClick(onOpen)
	})
}

func (app *View) expandedActivityDetails(run msgfmt.ActivityRun, streaming bool, failedCount int, rows *ListHandle) {
	showFilter := failedCount > 0 && len(run.Messages) >= failedFilterMinItems
	ui.Column().Key("details").Style(
		s.Width(s.Fill), s.MinWidth(0), s.Gap(4),
		s.Margin(0, 0, 0, 6), s.Padding(2, 0, 2, 12),
		s.BorderColor(widgets.Line), s.BorderWidth(0, 0, 0, 1),
		widgets.FoldReveal,
	).Children(func() {
		if showFilter {
			app.activityFilterBar(run.ID, len(run.Messages), failedCount, rows)
		}
		ui.Dynamic(func() {
			msgs := run.Messages
			filtered := showFilter && app.isFailedOnly(run.ID)
			if filtered {
				msgs = msgfmt.FailedActivities(run.Messages)
			}
			blocks := msgfmt.ExpandedActivityBlocks(msgs)
			renderBlocks := func() {
				ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(2)).Children(func() {
					for _, block := range blocks {
						block := block
						if block.Grouped {
							ui.Column().Key(fmt.Sprintf("sub:%d:%d", run.ID, block.ID)).Style(s.Width(s.Fill), s.MinWidth(0)).Children(func() {
								app.activitySubGroupView(block, streaming, rows)
							})
							continue
						}
						m := block.Messages[0]
						ui.Column().Key(msgfmt.MessageViewKey(m)).Style(s.Width(s.Fill), s.MinWidth(0)).Children(func() {
							app.messageView(m, streaming, rows)
						})
					}
				})
			}
			if len(blocks) > expandedScrollMinRows {
				maxH := float32(420)
				if app.Mobile {
					maxH = 320
				}
				ui.ScrollView().Key(fmt.Sprintf("scroll:%d:%t", run.ID, filtered)).Style(s.Width(s.Fill), s.MaxHeight(maxH)).Children(renderBlocks)
				return
			}
			renderBlocks()
		})
	})
}

func (app *View) activityFilterBar(runID, totalCount, failedCount int, rows *ListHandle) {
	ui.Dynamic(func() {
		failedOnly := app.isFailedOnly(runID)
		btnH := float32(24)
		if app.Mobile {
			btnH = 32
		}
		ui.Row().Key("filter-bar").Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Padding(2, 0, 4, 0)).Children(func() {
			allLabel := fmt.Sprintf(tr("All (%d)"), totalCount)
			allBtn := widgets.Quiet().Key("all").Style(
				widgets.HoverColors, s.Height(btnH), s.Padding(0, 8), s.Radius(6),
			).Label(allLabel)
			if !failedOnly {
				allBtn.Style(s.Background(widgets.SelectedBg))
			}
			allBtn.Children(func() {
				color := widgets.Muted
				if !failedOnly {
					color = widgets.Ink
				}
				ui.Text(allLabel).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(color))
			})
			allBtn.OnClick(func() {
				holdList(rows)
				app.setFailedOnly(runID, false)
			})

			failLabel := fmt.Sprintf(tr("Failed (%d)"), failedCount)
			failBtn := widgets.Quiet().Key("failed").Style(
				widgets.HoverColors, s.Height(btnH), s.Padding(0, 8), s.Radius(6),
			).Label(failLabel)
			if failedOnly {
				failBtn.Style(s.Background(widgets.SelectedBg))
			}
			failBtn.Children(func() {
				ui.Text(failLabel).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(widgets.Failed))
			})
			failBtn.OnClick(func() {
				holdList(rows)
				app.setFailedOnly(runID, true)
			})
		})
	})
}

func (app *View) activitySubGroupView(block msgfmt.ActivityBlock, streaming bool, rows *ListHandle) {
	summary := msgfmt.SummarizeActivities(block.Messages)
	isOpen := func() bool { return app.isSubGroupOpen(block.ID) }
	ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(2)).Children(func() {
		header := widgets.Quiet().Key("sub-header").Style(
			widgets.HoverColors, s.Width(s.Fill), s.Height(s.Auto), s.MinHeight(26), s.Padding(0, 0), s.Gap(6),
		).Role(ui.RoleDisclosure).Expanded(isOpen).Label(summary.Label)
		header.Children(func() {
			widgets.Icon("search", 13, widgets.Muted).Style(s.NoShrink(true))
			widgets.MutedText(summary.Label).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
			app.Chevron(isOpen)
		})
		header.OnClick(func() {
			holdList(rows)
			app.toggleSubGroupOpen(block.ID)
		})
		ui.Show(isOpen, func() {
			ui.Column().Key("sub-details").Style(
				s.Width(s.Fill), s.MinWidth(0), s.Gap(2),
				s.Margin(0, 0, 0, 6), s.Padding(2, 0, 2, 12),
				s.BorderColor(widgets.Line), s.BorderWidth(0, 0, 0, 1),
				widgets.FoldReveal,
			).Children(func() {
				for _, m := range block.Messages {
					m := m
					ui.Column().Key(msgfmt.MessageViewKey(m)).Style(s.Width(s.Fill), s.MinWidth(0)).Children(func() {
						app.messageView(m, streaming, rows)
					})
				}
			})
		})
	})
}

// planChecklistView renders a hoisted turn plan: open and windowed while the
// turn runs so the user tracks live step progress, condensing to a compact
// disclosure row once the turn finishes.
func (app *View) planChecklistView(groupID int, plan msgfmt.TurnPlan, streaming bool, rows *ListHandle) {
	if len(plan.Steps) == 0 {
		return
	}
	label := msgfmt.PlanSummaryLabel(plan.Steps)
	isOpen := func() bool { return app.isPlanOpen(groupID, streaming) }
	ui.Dynamic(func() {
		open := isOpen()
		if !open {
			header := widgets.Quiet().Key("plan-collapsed").Style(
				widgets.HoverColors, s.Width(s.Fill), s.Height(s.Auto),
				s.MinHeight(app.activityRowHeight()), s.Padding(0, 0), s.Gap(6),
			).Role(ui.RoleDisclosure).Expanded(false).Label(label)
			header.Children(func() {
				widgets.Icon("stack-2", 14, widgets.Muted).Style(s.NoShrink(true))
				widgets.MutedText(label).Style(s.MinWidth(0), s.Shrink(1), s.SingleLine(true), s.Ellipsis("…"), s.FontFeatures("tnum"))
				app.Chevron(false)
			})
			header.OnClick(func() {
				holdList(rows)
				app.togglePlanOpen(groupID, streaming)
			})
			return
		}
		visible, hiddenBefore, hiddenAfter := plan.Steps, 0, 0
		if streaming {
			visible, hiddenBefore, hiddenAfter = msgfmt.WindowPlanSteps(plan.Steps, planStreamingMaxSteps)
		}
		ui.Column().Key("plan-open").Style(
			s.Width(s.Fill), s.MinWidth(0), s.Gap(6),
			s.Padding(8, 12), s.Background(widgets.Subtle),
			s.BorderWidth(0.5), s.BorderColor(widgets.Line), s.Radius(10),
			widgets.FoldReveal,
		).Children(func() {
			headerH := float32(24)
			if app.Mobile {
				headerH = 36
			}
			header := widgets.Quiet().Key("plan-header").Style(
				widgets.HoverColors, s.Width(s.Fill), s.Height(s.Auto),
				s.MinHeight(headerH), s.Padding(0, 0), s.Gap(6),
			).Role(ui.RoleDisclosure).Expanded(true).Label(label)
			header.Children(func() {
				widgets.Icon("stack-2", 14, widgets.Muted).Style(s.NoShrink(true))
				ui.Text(label).Style(
					s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"),
					s.FontSize(12), s.FontWeight(500), s.FontFeatures("tnum"), s.TextColor(widgets.Ink),
				)
				app.Chevron(true)
			})
			header.OnClick(func() {
				holdList(rows)
				app.togglePlanOpen(groupID, streaming)
			})
			if hiddenBefore > 0 {
				ui.Text(fmt.Sprintf(tr("… %d earlier"), hiddenBefore)).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(widgets.Muted), s.Padding(0, 0, 0, 22))
			}
			for i, step := range visible {
				step := step
				ui.Row().Key(i).Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(8), s.Align(s.Start)).Children(func() {
					planStepMarker(step.Status)
					textColor := widgets.Muted
					weight := s.Weight(400)
					switch strings.ToLower(step.Status) {
					case "inprogress", "in_progress":
						textColor, weight = widgets.Ink, 500
					case "failed":
						textColor = widgets.Failed
					}
					t := ui.Text(msgfmt.NativeText(step.Step)).Style(
						s.Grow(1), s.MinWidth(0), s.FontSize(12), s.FontWeight(weight),
						s.LineHeight(1.45), s.TextColor(textColor),
					)
					if strings.EqualFold(step.Status, "skipped") {
						t.Style(s.Strikethrough(true))
					}
				})
			}
			if hiddenAfter > 0 {
				ui.Text(fmt.Sprintf(tr("… %d more"), hiddenAfter)).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(widgets.Muted), s.Padding(0, 0, 0, 22))
			}
		})
	})
}

func planStepMarker(status string) {
	ui.Box().Style(s.Width(14), s.Height(18), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		switch strings.ToLower(status) {
		case "completed", "done":
			ui.Text("✓").Style(s.FontSize(12), s.TextColor(widgets.Success))
		case "inprogress", "in_progress":
			liveAccentDot()
		case "failed":
			ui.Text("✕").Style(s.FontSize(12), s.TextColor(widgets.Failed))
		case "skipped":
			ui.Text("–").Style(s.FontSize(12), s.TextColor(widgets.Muted))
		default:
			ui.Text("○").Style(s.FontSize(12), s.TextColor(widgets.Muted))
		}
	})
}

func liveAccentDot() {
	ui.Row().Style(
		s.Width(12), s.Height(12), s.NoShrink(true), s.Radius(6),
		s.Background(widgets.Accent.Alpha(0.16)),
		s.Align(s.Center), s.Justify(s.Center),
	).Children(func() {
		ui.Box().Style(s.Width(5), s.Height(5), s.Radius(2.5), s.Background(widgets.Accent))
	})
}
