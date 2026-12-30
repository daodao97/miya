package view

import (
	"fmt"
	"path/filepath"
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
	return streaming && ui.Untrack(app.imName) == ""
}

func (app *View) togglePlanOpen(groupID int, streaming bool) {
	if app.planOpen == nil {
		app.planOpen = map[int]bool{}
	}
	app.planOpen[groupID] = !app.isPlanOpen(groupID, streaming)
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
	if !run.Activity {
		app.messageView(run.Messages[0], streaming, rows)
		return
	}

	summary := msgfmt.SummarizeActivities(run.Messages)
	single := len(run.Messages) == 1
	running := summary.RunningCount > 0
	first := run.Messages[0]
	var detail model.MessagePresentation
	var singleApp string
	expandable := true
	title, label := summary.TitleLabel, summary.Label
	if title == "" {
		title = summary.CompactLabel
	}
	if single {
		detail = msgfmt.Message(first)
		title = activityStepTitle(detail, first.Agents)
		singleApp = msgfmt.ActivityApp(first, detail)
		expandable = strings.TrimSpace(detail.Content) != "" || len(detail.Plan) > 0 || len(detail.Changes) > 0 || len(first.Agents) > 0 || len(first.Images) > 0
	} else if count := subagent.Counts(subagent.Latest(run.Messages)); count != "" {
		label += " · " + count
		title += " · " + count
	}

	// Keep the same disclosure as the first step grows into a group.
	isExpanded := func() bool { return expandable && app.isOpen(-run.ID) }
	live := streaming && !isExpanded()
	showPreview := func() activityPreview {
		if single && running {
			return activityPreview{title: title, icon: detail.Icon, app: singleApp}
		}
		return activityPreview{title: title, icon: "stack-2"}
	}
	if live {
		showPreview = liveActivityPreview(run.Messages, summary)
	}
	filter := summary.Failed > 0 && len(run.Messages) >= failedFilterMinItems
	height := app.activityRowHeight()
	ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(4)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(height), s.Align(s.Center), s.Gap(6)).Children(func() {
			var header ui.Element
			if expandable {
				header = widgets.Quiet().Style(widgets.HoverColors).Role(ui.RoleDisclosure).Expanded(isExpanded)
				header.OnClick(func() {
					holdList(rows)
					if single {
						// Keep the open output visible if a second step arrives.
						app.setOpen(first.ID, !isExpanded())
					}
					if filter && !isExpanded() {
						app.setFailedOnly(run.ID, false)
					}
					app.toggleOpen(-run.ID)
				})
			} else {
				header = ui.Row().Style(s.Align(s.Center))
			}
			header.Key("header").Style(s.Grow(1), s.MinWidth(0), s.Height(height), s.Padding(0, 0), s.Gap(6))
			if single {
				header.Label(func() string { return showPreview().title })
			} else {
				header.Label(label)
			}
			header.Children(func() {
				color := widgets.Muted
				switch {
				case live || running:
					color = widgets.Ink
					ui.Dynamic(func() {
						preview := showPreview()
						if preview.app != "" && widgets.HasAppIcon(preview.app) {
							ui.Box().Key("app:"+preview.app).Style(s.Width(15), s.Height(15), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), widgets.CrossFade).Children(func() {
								widgets.AppIcon(preview.app, 15)
							})
							return
						}
						icon := preview.icon
						if icon == "" {
							if single && detail.Icon != "" {
								icon = detail.Icon
							} else {
								icon = "stack-2"
							}
						}
						iconColor := widgets.Muted
						if running {
							iconColor = widgets.Accent
						}
						key := "icon:" + icon
						if running {
							key += ":active"
						}
						ui.Box().Key(key).Style(s.Width(15), s.Height(15), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), widgets.CrossFade).Children(func() {
							widgets.Icon(icon, 14, iconColor).Style(s.NoShrink(true))
						})
					})
				case single:
					activityStepIcon(detail.Icon, first.Status, singleApp, false)
				case summary.Failed > 0:
					// The count already conveys failures; don't flag the whole run.
					widgets.Icon("stack-2", 14, widgets.Muted).Style(s.NoShrink(true))
				case !summary.Interrupted:
					widgets.Icon("check", 14, widgets.Muted).Style(s.NoShrink(true))
				}
				ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(6)).Children(func() {
					ui.Dynamic(func() {
						preview := showPreview()
						// Fade when the action changes, not on every summary delta.
						ui.Row().Key(preview.title).Style(s.MinWidth(0), s.Shrink(1), s.Align(s.Center), s.Gap(6), widgets.CrossFade).Children(func() {
							heading := ui.Text(preview.title).Style(s.Shrink(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"),
								s.FontSize(app.activityFontSize()), s.FontFeatures("tnum"), s.TextColor(color))
							if preview.detail != "" {
								heading.Style(s.NoShrink(true), s.MaxWidth(s.Percent(50)))
								widgets.MutedText(preview.detail).Style(s.MinWidth(0), s.Shrink(1), s.SingleLine(true), s.Ellipsis("…"))
							}
						})
					})
					if live && summary.RunningCount > 1 {
						activityStat(fmt.Sprintf("+%d", summary.RunningCount-1))
					}
				})
				if live {
					activityStat(summary.CompactLabel)
				} else if !single {
					diffStatsView(summary.DiffStats, false)
				}
				if summary.Failed > 0 && !filter && (live || !single) {
					activityStat(summary.FailureLabel)
				}
				if live || !single {
					app.activityElapsed(summary, live || running)
				}
				if expandable {
					app.Chevron(isExpanded)
				}
			})
			if filter {
				// Keep failures reachable even as later steps are running.
				btn := widgets.Quiet().Key("failures").Style(widgets.HoverColors, s.NoShrink(true), s.Height(height), s.MinWidth(height), s.Justify(s.Center), s.Padding(0, 4)).Label(summary.FailureLabel)
				btn.Children(func() {
					activityStat(summary.FailureLabel)
				})
				btn.OnClick(func() {
					holdList(rows)
					app.setFailedOnly(run.ID, true)
					app.setOpen(-run.ID, true)
				})
			}
		})
		ui.Show(isExpanded, func() {
			if single {
				ui.Column().Key("detail").Style(
					s.Width(s.Fill), s.MinWidth(0), s.Margin(0, 0, 0, 6), s.Padding(2, 0, 2, 14),
					s.BorderColor(widgets.Line), s.BorderWidth(0, 0, 0, 1), widgets.FoldReveal,
				).Children(func() {
					first.Content = detail.Content
					app.activityDetail(first, detail)
				})
				return
			}
			app.expandedActivityDetails(run, streaming, summary.Failed, rows)
		})
	})
}

func activityStepTitle(detail model.MessagePresentation, agents []model.SubAgent) string {
	title := msgfmt.NativeText(detail.Title)
	if sub := subagent.Summary(agents); sub != "" {
		title += " · " + msgfmt.NativeText(sub)
	}
	return title
}

type activityPreview struct {
	title, detail, icon, app string
}

// Only use the user-facing summary and structured paths. Arbitrary tool
// content may contain arguments, raw output or a whole diff.
func stepPreview(m model.Message, p model.MessagePresentation) activityPreview {
	preview := activityPreview{
		title: activityStepTitle(p, m.Agents),
		icon:  p.Icon,
		app:   msgfmt.ActivityApp(m, p),
	}
	if strings.EqualFold(m.Kind, "reasoning") {
		preview.detail = msgfmt.ReasoningPreview(p.Content)
		return preview
	}
	var path string
	if len(p.Changes) > 0 {
		path = p.Changes[0].Path
	} else if len(p.Paths) > 0 {
		path = p.Paths[0]
	}
	if path != "" {
		name := filepath.Base(path)
		if !strings.Contains(preview.title, name) {
			preview.detail = name
		}
	}
	return preview
}

// A turn can stay busy for seconds after a tool finishes. Keep its result
// in the row, using the finished title rather than a stale running label.
func lastActivityPreview(messages []model.Message) activityPreview {
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		if strings.EqualFold(m.Kind, "diff") {
			continue
		}
		preview := stepPreview(m, msgfmt.Message(m))
		if preview.detail == "" && (preview.title == "" || preview.title == tr("Activity") || preview.title == tr("Working…")) {
			continue
		}
		return preview
	}
	return activityPreview{title: tr("Working…"), icon: "stack-2"}
}

func liveActivityPreview(messages []model.Message, summary msgfmt.ActivitySummary) func() activityPreview {
	if summary.RunningCount == 0 {
		latest := lastActivityPreview(messages)
		latest.app = ""
		return func() activityPreview { return latest }
	}
	i := summary.LatestRunningIndex
	m := messages[i]
	preview := stepPreview(m, msgfmt.Message(m))
	if strings.EqualFold(m.Kind, "reasoning") {
		if preview.detail == "" && i > 0 {
			if last := lastActivityPreview(messages[:i]); last.title != tr("Working…") {
				preview.detail = last.title
			}
		}
	} else if m.StartedAtMs > 0 {
		// Keep the previous preview through the short-command debounce.
		// A newer activity or a finished run cancels the row-owned timer.
		delay := 300*time.Millisecond - max(0, time.Since(time.UnixMilli(m.StartedAtMs)))
		if delay > 0 {
			prev := lastActivityPreview(messages[:i])
			prev.app = ""
			shown := ui.NewSignal(prev)
			ui.OnCleanup(ui.Current().After(delay, func() { shown.Set(preview) }))
			return shown.Get
		}
	}
	return func() activityPreview { return preview }
}

func activityStepIcon(icon, status, appID string, active bool) {
	if status == "failed" {
		widgets.Icon("x", 14, widgets.Muted).Style(s.NoShrink(true))
		return
	}
	if appID != "" && widgets.HasAppIcon(appID) {
		widgets.AppIcon(appID, 14)
		return
	}
	color := widgets.Muted
	if active {
		color = widgets.Accent
	}
	widgets.Icon(icon, 14, color).Style(s.NoShrink(true))
}

func activityStat(text string) {
	ui.Text(text).Style(s.NoShrink(true), s.SingleLine(true), s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(widgets.Muted))
}

func (app *View) activityElapsed(summary msgfmt.ActivitySummary, active bool) {
	if summary.StartedAtMs <= 0 {
		return
	}
	ui.Dynamic(func() {
		end := summary.CompletedAtMs
		if active {
			_ = app.sigLiveTick().Get()
			end = time.Now().UnixMilli()
		}
		if elapsed := end - summary.StartedAtMs; elapsed >= 1000 {
			activityStat(msgfmt.FormatElapsed(elapsed))
		}
	})
}

func (app *View) expandedActivityDetails(run msgfmt.ActivityRun, streaming bool, failedCount int, rows *ListHandle) {
	showFilter := failedCount > 0 && len(run.Messages) >= failedFilterMinItems
	ui.Column().Key("details").Style(
		s.Width(s.Fill), s.MinWidth(0), s.Gap(4),
		s.Padding(2, 0, 2, 12),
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
			btnH = 44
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
				color := widgets.Muted
				if failedOnly {
					color = widgets.Ink
				}
				ui.Text(failLabel).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(color))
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
func (app *View) planChecklistView(groupID int, steps func() []model.PresentedPlanStep, streaming func() bool, rows *ListHandle) {
	label := ui.NewMemo(func() string { return msgfmt.PlanSummaryLabel(steps()) })
	isOpen := func() bool { return app.isPlanOpen(groupID, streaming()) }
	toggle := func() {
		holdList(rows)
		app.togglePlanOpen(groupID, streaming())
	}
	// Only opening the plan should play FoldReveal. A progress update or
	// toggling another disclosure must leave the card at full opacity.
	ui.DynamicOn(isOpen, func(open bool) {
		if !open {
			header := widgets.Quiet().Key("plan-collapsed").Style(
				widgets.HoverColors, s.Width(s.Fill), s.Height(s.Auto),
				s.MinHeight(app.activityRowHeight()), s.Padding(0, 0), s.Gap(6),
			).Role(ui.RoleDisclosure).Expanded(false).Label(label)
			header.Children(func() {
				widgets.Icon("stack-2", 14, widgets.Muted).Style(s.NoShrink(true))
				ui.Text(label).Style(s.TextColor(widgets.Muted), s.FontSize(app.activityFontSize()), s.MinWidth(0), s.Shrink(1), s.SingleLine(true), s.Ellipsis("…"), s.FontFeatures("tnum"))
				app.Chevron(false)
			})
			header.OnClick(toggle)
			return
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
					s.FontSize(app.activityFontSize()), s.FontWeight(500), s.FontFeatures("tnum"), s.TextColor(widgets.Ink),
				)
				app.Chevron(true)
			})
			header.OnClick(toggle)
			ui.Dynamic(func() { planChecklistSteps(steps(), streaming()) })
		})
	})
}

func planChecklistSteps(steps []model.PresentedPlanStep, streaming bool) {
	visible, hiddenBefore, hiddenAfter := steps, 0, 0
	if streaming {
		visible, hiddenBefore, hiddenAfter = msgfmt.WindowPlanSteps(steps, planStreamingMaxSteps)
	}
	if hiddenBefore > 0 {
		ui.Text(fmt.Sprintf(tr("… %d earlier"), hiddenBefore)).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(widgets.Muted), s.Padding(0, 0, 0, 22))
	}
	for i, step := range visible {
		ui.Row().Key(i).Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(8), s.Align(s.Start)).Children(func() {
			planStepMarker(step.Status)
			textColor := widgets.Muted
			weight := s.Weight(400)
			switch strings.ToLower(step.Status) {
			case "inprogress", "in_progress":
				textColor, weight = widgets.Ink, 500
			}
			t := ui.Text(msgfmt.NativeText(step.Step)).Style(
				s.Grow(1), s.MinWidth(0), s.FontSize(12), s.FontWeight(weight),
				widgets.ProseBody(1.5), s.TextColor(textColor),
			)
			if strings.EqualFold(step.Status, "skipped") {
				t.Style(s.Strikethrough(true))
			}
		})
	}
	if hiddenAfter > 0 {
		ui.Text(fmt.Sprintf(tr("… %d more"), hiddenAfter)).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(widgets.Muted), s.Padding(0, 0, 0, 22))
	}
}

func planStepMarker(status string) {
	ui.Box().Style(s.Width(14), s.Height(18), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		switch strings.ToLower(status) {
		case "completed", "done":
			ui.Text("✓").Style(s.FontSize(12), s.TextColor(widgets.Success))
		case "inprogress", "in_progress":
			liveAccentDot()
		case "failed":
			ui.Text("✕").Style(s.FontSize(12), s.TextColor(widgets.Muted))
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
