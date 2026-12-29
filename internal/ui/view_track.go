package desktopui

import (
	"encoding/json"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	"miya/internal/widgets"
)

func (app *App) canTrackThread(t model.Thread) bool {
	if t.ID == 0 || t.ServerID == "" || t.ReadOnly {
		return false
	}
	if _, inBot := app.workspaceBot(); inBot && !t.IsDelegatedRun() {
		return false
	}
	cap := app.C.CollaborationCapabilities()
	return cap != nil && slices.Contains(cap.Operations, "track_thread")
}

func (app *App) openTrackThreadPopover(t model.Thread) {
	ref := app.C.ThreadRef(t).URL()
	if ref == "" {
		return
	}
	cap := app.C.CollaborationCapabilities()
	trackedID := ""
	if cap != nil {
		trackedID = cap.TrackedID(app.C.State().ReferenceSource, t)
	}
	d := &app.Bots.Track
	changed := d.ThreadRef != ref
	if changed {
		d.Goal = strings.TrimSpace(t.Title)
		d.CriteriaRaw = ""
		d.CheckPreset = ""
	}
	d.ResetFor(ref, t.Title, trackedID)
	if trackedID != "" && changed {
		req := appmodel.CollaborationRequest{Operation: "work_inbox"}
		app.CollaborationCall(req, func(raw json.RawMessage, err error) {
			if err != nil || d.ThreadRef != ref {
				return
			}
			var inbox appmodel.WorkInbox
			if json.Unmarshal(raw, &inbox) != nil {
				return
			}
			for _, it := range inbox.Items {
				if it.TrackedID == trackedID {
					if it.Goal != "" {
						d.Goal = it.Goal
					}
					if len(it.Criteria) > 0 {
						lines := make([]string, 0, len(it.Criteria))
						for _, cr := range it.Criteria {
							lines = append(lines, cr.Label)
						}
						d.CriteriaRaw = strings.Join(lines, "\n")
					}
					d.Hydrated++
					app.Bump()
					break
				}
			}
		})
	}
}

func (app *App) submitTrackThread() {
	d := &app.Bots.Track
	if d.Submitting || d.ThreadRef == "" {
		return
	}
	d.Submitting = true
	d.Err = ""
	req := appmodel.CollaborationRequest{
		Operation: "track_thread",
		Arguments: widgets.CollaborationArgsJSON(appmodel.TrackThreadRequest{
			Source:      app.C.State().ReferenceSource,
			RequestID:   d.RequestID,
			ThreadRef:   d.ThreadRef,
			Goal:        d.Goal,
			Criteria:    d.CriteriaList(),
			CheckPreset: d.CheckPreset,
		}),
	}
	app.CollaborationCall(req, func(_ json.RawMessage, err error) {
		defer app.Bump()
		d.Submitting = false
		if err != nil {
			d.Err = err.Error()
			return
		}
		d.Open = false
		app.Bots.Feed.Reload()
		app.Notice = tr("Miya is tracking this conversation (read-only)")
	})
}

// headerTrackButtonSlot mounts the follow-through button and its popover keyed
// solely on identity & tracking state so streaming message updates never
// unmount or replay the popover animation.
func (app *App) headerTrackButtonSlot() {
	type trackBtnKey struct {
		show      bool
		threadID  int
		serverID  string
		trackedID string
	}
	ui.DynamicOn(func() trackBtnKey {
		app.track()
		if app.Section != "" {
			return trackBtnKey{}
		}
		if _, inBot := app.chatBot(); inBot {
			return trackBtnKey{}
		}
		t := app.C.Current()
		if !app.canTrackThread(t) {
			return trackBtnKey{}
		}
		trackedID := ""
		if cap := app.C.CollaborationCapabilities(); cap != nil {
			trackedID = cap.TrackedID(app.C.State().ReferenceSource, t)
		}
		return trackBtnKey{
			show:      true,
			threadID:  t.ID,
			serverID:  t.ServerID,
			trackedID: trackedID,
		}
	}, func(k trackBtnKey) {
		if !k.show {
			return
		}
		app.headerTrackButton(k.trackedID)
	})
}

func (app *App) headerTrackButton(trackedID string) {
	label := tr("Hand off to Miya")
	fg := widgets.Muted
	if trackedID != "" {
		label = tr("Tracked by Miya")
		fg = widgets.LinkInk
	}
	open := app.boundBool(func() bool { return app.Bots.Track.Open }, func(v bool) { app.Bots.Track.Open = v })
	btn := widgets.Quiet().Key("hand-off-miya").Label(label).Tooltip(label).Style(s.PaddingX(8), s.Gap(5), s.NoShrink(true), widgets.HoverColors)
	btn.Children(func() {
		widgets.Icon("eye", 14, fg)
		ui.Text(label).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(fg), s.SingleLine(true))
	})
	btn.OnClick(func() {
		defer app.Bump()
		if app.Bots.Track.Open {
			app.Bots.Track.Open = false
			return
		}
		app.openTrackThreadPopover(app.C.Current())
	})
	ui.PopoverBase(btn, open, func(panel ui.Element) {
		panel.Style(
			s.Width(360),
			s.Padding(14),
			s.Gap(10),
			s.Background(widgets.Canvas),
			s.BorderWidth(1),
			s.BorderColor(widgets.Border),
			s.Radius(12),
			s.Shadow(s.BoxShadow{Y: 10, Blur: 28, Color: widgets.Shadow}),
			widgets.PopoverMotion,
		)
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			widgets.Icon("eye", 16, widgets.LinkInk)
			title := tr("Hand off to Miya")
			if app.Bots.Track.TrackedID != "" {
				title = tr("Update follow-through")
			}
			ui.Text(title).Style(s.FontSize(14), s.FontWeight(600), s.TextColor(widgets.Ink), s.Grow(1))
			if app.Bots.Track.TrackedID != "" {
				openItems := widgets.Quiet().Key("goto-work-items").Style(s.Height(26), s.PaddingX(8), widgets.HoverColors)
				openItems.Children(func() {
					ui.Text(tr("Work items")).Style(s.FontSize(12), s.TextColor(widgets.LinkInk))
				})
				openItems.OnClick(func() {
					defer app.Bump()
					app.Bots.Track.Open = false
					app.Bots.Mode = "items"
					app.Bots.Feed.Reset()
					app.Section = "Bots"
				})
			}
		})
		type formKey struct {
			ref        string
			trackedID  string
			hydrated   int
			submitting bool
			err        string
		}
		ui.DynamicOn(func() formKey {
			app.revSignal().Get()
			d := &app.Bots.Track
			return formKey{
				ref:        d.ThreadRef,
				trackedID:  d.TrackedID,
				hydrated:   d.Hydrated,
				submitting: d.Submitting,
				err:        d.Err,
			}
		}, func(formKey) {
			widgets.DrawTrackForm(&app.Bots.Track, widgets.DesktopInboxPalette(), false, 13, func() {
				app.submitTrackThread()
				app.Bump()
			}, func() {
				app.Bots.Track.Open = false
				app.Bump()
			})
		})
	})
}

func (app *App) botSummaryBanner() {
	type summaryKey struct {
		inBot bool
		att   int
		trk   int
		rdy   int
	}
	ui.DynamicOn(func() summaryKey {
		app.track()
		_, inBot := app.chatBot()
		if !inBot {
			return summaryKey{}
		}
		cap := app.C.CollaborationCapabilities()
		if cap == nil {
			return summaryKey{}
		}
		return summaryKey{
			inBot: true,
			att:   cap.AttentionCount,
			trk:   cap.TrackingCount,
			rdy:   cap.ReadyCount,
		}
	}, func(k summaryKey) {
		if !k.inBot || (k.att == 0 && k.trk == 0 && k.rdy == 0) {
			return
		}
		cap := &model.CollaborationStatus{
			AttentionCount: k.att,
			TrackingCount:  k.trk,
			ReadyCount:     k.rdy,
		}
		widgets.BotWorkSummaryBar(cap, widgets.DesktopInboxPalette(), false, 13, func() {
			app.Bots.Mode = "items"
			app.Bots.Feed.Reset()
			app.Section = "Bots"
			app.closeMenus()
			app.Bump()
		})
	})
}
