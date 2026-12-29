package widgets

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	dg "miya/internal/delegation"
	"miya/internal/textutil"
)

// TrackDraft holds the minimal 3-field form state for "Hand off to Miya"
// ("交给 Miya 跟进") on desktop and mobile.
type TrackDraft struct {
	Open        bool
	ThreadRef   string
	ThreadTitle string
	TrackedID   string
	Goal        string
	CriteriaRaw string // newline-separated checklist items (up to 4)
	CheckPreset string // "", "30m", "2h", "tomorrow_morning"
	RequestID   string
	Submitting  bool
	Err         string
	Hydrated    int
}

func (d *TrackDraft) CriteriaList() []string {
	var out []string
	for _, line := range strings.Split(d.CriteriaRaw, "\n") {
		line = strings.TrimSpace(strings.TrimLeft(line, "-*• "))
		if line != "" {
			out = append(out, line)
		}
		if len(out) >= dg.MaxTrackCriteria {
			break
		}
	}
	return out
}

func (d *TrackDraft) ResetFor(ref, title, trackedID string) {
	d.Open = true
	d.ThreadRef = ref
	d.ThreadTitle = title
	d.TrackedID = trackedID
	if d.Goal == "" {
		d.Goal = strings.TrimSpace(title)
	}
	d.RequestID = textutil.NewID()
	d.Submitting = false
	d.Err = ""
}

// BotWorkSummaryBar renders a single-line collapsible summary strip at the top
// of a Bot chat when there are active work items requiring attention, being
// followed, or with unread results. It stays completely hidden when all counts
// are zero so the main chat flow has zero regression.
func BotWorkSummaryBar(cap *model.CollaborationStatus, pal InboxPalette, mobile bool, font float32, onOpen func()) {
	if cap == nil {
		return
	}
	att, trk, rdy := cap.AttentionCount, cap.TrackingCount, cap.ReadyCount
	if att == 0 && trk == 0 && rdy == 0 {
		return
	}
	p := pal.resolved()
	if font <= 0 {
		font = 13
	}
	var parts []string
	if att > 0 {
		parts = append(parts, fmt.Sprintf(tr("%d need attention"), att))
	}
	if trk > 0 {
		parts = append(parts, fmt.Sprintf(tr("%d tracking"), trk))
	}
	if rdy > 0 {
		parts = append(parts, fmt.Sprintf(tr("%d with results"), rdy))
	}
	summary := strings.Join(parts, " · ")

	minH := float32(34)
	padX := float32(12)
	textSize := float32(12)
	if mobile {
		minH = 44
		padX = 14
		textSize = max(13, font-2)
	}
	dotColor := p.Accent
	if att > 0 {
		dotColor = p.Warn
	} else if rdy > 0 && trk == 0 {
		dotColor = p.OK
	}

	outer := ui.Row().Key("bot-work-summary").Style(s.Width(s.Fill), s.MinWidth(0), s.NoShrink(true))
	if mobile {
		outer.Style(s.Padding(4, 12, 4, 12))
	} else {
		outer.Style(s.Padding(6, 16, 2, 16), s.Justify(s.Center))
	}
	outer.Children(func() {
		btn := ui.ButtonBase().Key("open-work-summary").Label(summary).Style(
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.Gap(8),
			s.Width(s.Fill),
			s.MinWidth(0),
			s.MinHeight(minH),
			s.Padding(6, padX),
			s.Radius(10),
			s.Background(p.Subtle),
			s.Cursor(s.CursorPointer),
			s.Pressed(s.Background(p.Pressed)),
			HoverColors,
		)
		if !mobile {
			btn.Style(s.MaxWidth(ReadableContentWidth), s.Hover(s.Background(p.Hover)))
		}
		btn.Children(func() {
			ui.Box().Style(s.Width(7), s.Height(7), s.NoShrink(true), s.Radius(3.5), s.Background(dotColor))
			ui.Text(summary).Style(s.Grow(1), s.MinWidth(0), s.FontSize(textSize), s.FontWeight(500), s.TextColor(p.Ink), TabularNums, s.SingleLine(true), s.Ellipsis("…"))
			ui.Text(tr("Work items")).Style(s.NoShrink(true), s.FontSize(textSize), s.FontWeight(500), s.TextColor(p.Link), s.SingleLine(true))
			Icon("chevron-right", 13, p.Link)
		})
		btn.OnClick(func() {
			if onOpen != nil {
				onOpen()
			}
		})
	})
}

// DrawTrackForm renders the minimal 3-field follow-through form:
// 1. Goal, 2. Checklist items (up to 4), 3. Optional read-only check-in timer.
func DrawTrackForm(d *TrackDraft, pal InboxPalette, mobile bool, font float32, onSubmit, onCancel func()) {
	p := pal.resolved()
	if font <= 0 {
		font = 13
	}
	labelSize := max(11.5, font-1.5)
	hintSize := max(11, font-2)
	inputH := float32(34)
	if mobile {
		inputH = 44
	}

	goalSig := ui.NewSignal(d.Goal)
	critSig := ui.NewSignal(d.CriteriaRaw)
	presetSig := ui.NewSignal(d.CheckPreset)
	errSig := ui.NewSignal(d.Err)

	submit := func() {
		d.Goal = strings.TrimSpace(goalSig.Peek())
		d.CriteriaRaw = critSig.Peek()
		d.CheckPreset = presetSig.Peek()
		if d.Goal == "" {
			d.Err = tr("Supply a short follow-through goal")
			errSig.Set(d.Err)
			return
		}
		if onSubmit != nil {
			onSubmit()
		}
	}

	ui.Column().Key("track-form").Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(12)).Children(func() {
		ui.Show(func() bool { return errSig.Get() != "" }, func() {
			ui.Row().Key("track-err").Style(s.Width(s.Fill), s.Padding(8, 10), s.Gap(8), s.Align(s.Center), s.Radius(8), s.Background(p.Danger.Alpha(0.12))).Children(func() {
				Icon("alert-circle", 15, p.Danger)
				ui.Text(errSig.Get).Style(s.Grow(1), s.MinWidth(0), s.FontSize(hintSize), s.TextColor(p.Danger))
			})
		})

		// 1. Goal
		ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			ui.Text(tr("Goal")).Style(s.FontSize(labelSize), s.FontWeight(500), s.TextColor(p.Ink))
			in := ui.TextInput(goalSig).Placeholder(tr("What should Miya verify or watch for?"))
			in.Key("track-goal-input").Label(tr("Goal")).Style(s.Width(s.Fill), s.MinHeight(inputH), s.FontSize(font))
			in.OnChange(func() {
				d.Goal = goalSig.Peek()
				d.Err = ""
				if errSig.Peek() != "" {
					errSig.Set("")
				}
			})
			in.OnSubmit(submit)
		})

		// 2. Evidence checklist (up to 4 items, one per line)
		ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			ui.Text(tr("Evidence to check (optional, up to 4 lines)")).Style(s.FontSize(labelSize), s.FontWeight(500), s.TextColor(p.Ink))
			ta := ui.TextArea(critSig).Placeholder(tr("One item per line, e.g. APK version, signature, manual smoke test"))
			ta.Key("track-criteria-input").Label(tr("Evidence to check")).Style(s.Width(s.Fill), s.MinHeight(76), s.FontSize(font-0.5))
			ta.OnChange(func() {
				d.CriteriaRaw = critSig.Peek()
				d.Err = ""
				if errSig.Peek() != "" {
					errSig.Set("")
				}
			})
		})

		// 3. Optional read-only check-in timing
		ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			ui.Text(tr("Read-only check-in")).Style(s.FontSize(labelSize), s.FontWeight(500), s.TextColor(p.Ink))
			presets := []struct {
				key   string
				label string
			}{
				{"", tr("On reply only")},
				{dg.FollowUpPreset30Min, tr("30 min")},
				{dg.FollowUpPreset2Hours, tr("2 hours")},
				{dg.FollowUpPresetTomorrowMorning, tr("Tomorrow morning")},
			}
			ui.DynamicOn(presetSig.Get, func(selected string) {
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
					for _, preset := range presets {
						preset := preset
						active := selected == preset.key
						inboxActionButton("track-preset:"+preset.key, preset.label, "", active, d.Submitting, mobile, font, p, func() {
							d.CheckPreset = preset.key
							presetSig.Set(preset.key)
						})
					}
				})
			})
			ui.Text(tr("Read-only tracking: Miya checks new replies after now and never sends prompts to this conversation automatically.")).Style(s.Width(s.Fill), s.FontSize(hintSize), s.TextColor(p.Muted), ProseBody(1.4))
		})

		// Footer actions
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Justify(s.End), s.Align(s.Center)).Children(func() {
			if onCancel != nil {
				inboxActionButton("track-cancel", tr("Cancel"), "", false, d.Submitting, mobile, font, p, onCancel)
			}
			saveLabel := tr("Hand off to Miya")
			if d.TrackedID != "" {
				saveLabel = tr("Update follow-through")
			}
			inboxActionButton("track-submit", saveLabel, "eye", true, d.Submitting, mobile, font, p, submit)
		})
	})
}
