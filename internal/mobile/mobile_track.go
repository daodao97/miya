package mobile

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

func (m *App) canTrackCurrentThread() (model.Thread, bool) {
	if !m.Connected || m.Open == 0 {
		return model.Thread{}, false
	}
	t := m.Viewer.Current()
	if t.ID == 0 || t.ID != m.Open || t.ServerID == "" || t.ReadOnly {
		return model.Thread{}, false
	}
	if m.chatBot(m.conversationMenuProject).ID != "" || m.chatBot(m.Selected).ID != "" {
		return model.Thread{}, false
	}
	cap := m.State.Collaboration
	if cap == nil || !slices.Contains(cap.Operations, "track_thread") {
		return model.Thread{}, false
	}
	return t, true
}

func (m *App) openTrackThreadMobile(t model.Thread) {
	ref := model.ThreadRef{
		Source:    m.State.ReferenceSource,
		Backend:   model.ThreadAgent(t),
		ProfileID: t.ProfileID,
		SessionID: t.ServerID,
	}.URL()
	if ref == "" {
		return
	}
	trackedID := m.State.Collaboration.TrackedID(m.State.ReferenceSource, t)
	d := &m.Bots.Track
	changed := d.ThreadRef != ref
	if changed {
		d.Goal = strings.TrimSpace(t.Title)
		d.CriteriaRaw = ""
		d.CheckPreset = ""
	}
	d.ResetFor(ref, t.Title, trackedID)
	if trackedID != "" && changed {
		req := appmodel.CollaborationRequest{Operation: "work_inbox"}
		m.collaborationCall(req, func(raw json.RawMessage, err error) {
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
					m.Refresh()
					break
				}
			}
		})
	}
}

func (m *App) submitTrackThreadMobile() {
	d := &m.Bots.Track
	if d.Submitting || d.ThreadRef == "" {
		return
	}
	d.Submitting = true
	d.Err = ""
	req := appmodel.CollaborationRequest{
		Operation: "track_thread",
		Arguments: widgets.CollaborationArgsJSON(appmodel.TrackThreadRequest{
			Source:      m.State.ReferenceSource,
			RequestID:   d.RequestID,
			ThreadRef:   d.ThreadRef,
			Goal:        d.Goal,
			Criteria:    d.CriteriaList(),
			CheckPreset: d.CheckPreset,
		}),
	}
	m.collaborationCall(req, func(_ json.RawMessage, err error) {
		defer m.Refresh()
		d.Submitting = false
		if err != nil {
			d.Err = err.Error()
			return
		}
		d.Open = false
		m.Bots.Feed.Reload()
	})
}

func (m *App) trackThreadSheet() {
	title := tr("Hand off to Miya")
	if m.Bots.Track.TrackedID != "" {
		title = tr("Update follow-through")
	}
	m.mobileBottomSheet("track-thread", &m.Bots.Track.Open, title, func(panel ui.Element) {
		panel.Style(s.Gap(10))
		ui.ScrollView().Key("track-form-scroll").Style(s.Width(s.Fill), s.MinHeight(0), s.Shrink(1), s.Radius(mobileRadiusCard), s.Background(m.groupedSurface())).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(12)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
					widgets.Icon("eye", 18, widgets.LinkInk)
					header := tr("Hand off to Miya")
					if m.Bots.Track.TrackedID != "" {
						header = tr("Update follow-through")
					}
					ui.Text(header).Style(s.FontSize(m.Font(17)), s.FontWeight(600), s.TextColor(m.Pal.ink), s.Grow(1))
					if m.Bots.Track.TrackedID != "" {
						btn := m.phoneButtonBase().Key("mobile-goto-work-items").Label(tr("Work items")).Style(s.MinHeight(44), s.Padding(0, 8), s.Align(s.Center), s.Justify(s.Center))
						btn.Children(func() {
							ui.Text(tr("Work items")).Style(s.FontSize(m.Font(14)), s.FontWeight(500), s.TextColor(widgets.LinkInk))
						})
						btn.OnClick(func() {
							defer m.Refresh()
							m.Bots.Track.Open = false
							m.Bots.Mode = "items"
							m.Bots.Feed.Reset()
							m.OpenDrawerPage("/bots")
						})
					}
				})
				ui.Dynamic(func() {
					m.revision().Get()
					widgets.DrawTrackForm(&m.Bots.Track, m.inboxPalette(), true, m.Font(15), func() {
						m.submitTrackThreadMobile()
						m.Refresh()
					}, func() {
						m.Bots.Track.Open = false
						m.Refresh()
					})
				})
			})
		})
	})
}

func (m *App) botSummaryBannerMobile() {
	type summaryKey struct {
		inBot bool
		att   int
		trk   int
		rdy   int
	}
	ui.DynamicOn(func() summaryKey {
		m.revision().Get()
		if m.botComposer().id == "" {
			return summaryKey{}
		}
		cap := m.State.Collaboration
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
		widgets.BotWorkSummaryBar(cap, m.inboxPalette(), true, m.Font(15), func() {
			defer m.Refresh()
			m.Bots.Mode = "items"
			m.Bots.Err, m.Bots.StatusNote = "", ""
			m.Bots.Feed.Reset()
			m.OpenDrawerPage("/bots")
		})
	})
}
