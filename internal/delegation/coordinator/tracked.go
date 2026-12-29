package coordinator

import (
	"strings"
	"time"

	"miya/internal/chat/model"
	dg "miya/internal/delegation"
)

func messageTimestamp(m model.Message) time.Time {
	switch {
	case m.CompletedAtMs > 0:
		return time.UnixMilli(m.CompletedAtMs).UTC()
	case m.StartedAtMs > 0:
		return time.UnixMilli(m.StartedAtMs).UTC()
	case m.SentAtMs > 0:
		return time.UnixMilli(m.SentAtMs).UTC()
	default:
		return time.Time{}
	}
}

// InspectTrackedThread performs a strictly read-only inspection of t against
// tr's baseline. It never mutates the conversation or sends messages.
func InspectTrackedThread(t model.Thread, tr dg.TrackedThread, manual, awaiting, turnEnded bool) dg.TrackCheckInput {
	in := dg.TrackCheckInput{
		ID:          tr.ID,
		Manual:      manual,
		WaitingUser: awaiting,
	}
	var latestText string
	var latestAt time.Time
	hasPostBaselineAssistant := false
	hasStaleAssistant := false

	for idx, m := range t.Messages {
		if m.Role != "assistant" {
			continue
		}
		if m.Item != nil && strings.TrimSpace(m.Content) == "" {
			continue
		}
		ts := messageTimestamp(m)
		isAfterBaseline := false
		switch {
		case m.ID > 0 && tr.BaselineMsgID > 0:
			isAfterBaseline = m.ID > tr.BaselineMsgID
		case tr.BaselineCount > 0:
			isAfterBaseline = idx >= tr.BaselineCount
		default:
			isAfterBaseline = true
		}
		if !ts.IsZero() && ts.Before(tr.BaselineAt) {
			isAfterBaseline = false
		}
		if !isAfterBaseline {
			if strings.TrimSpace(m.Content) != "" {
				hasStaleAssistant = true
			}
			continue
		}
		hasPostBaselineAssistant = true
		if txt := strings.TrimSpace(m.Content); txt != "" {
			latestText = txt
			latestAt = ts
		}
	}

	if latestText != "" {
		in.HasNewOutput = true
		in.OutputText = latestText
		in.OutputAt = latestAt
		return in
	}
	if turnEnded || hasPostBaselineAssistant {
		in.MissingReport = true
		return in
	}
	if hasStaleAssistant {
		in.StaleOnly = true
	}
	return in
}

func (s *Coordinator) runTrackedFollowUp(d dg.Delivery) bool {
	tr, ok := s.Manager.Tracked(d.FollowUpTrackID)
	if !ok || tr.Paused || dg.TrackedTerminal(tr.State) {
		_ = s.Manager.DeliveryOutcome(d.ID, "", "not_started", "Tracked follow-through is paused or closed")
		return true
	}
	val, err := s.OnMain(func() (any, error) {
		t, found := s.host.ThreadByRef(tr.ThreadRef)
		if !found {
			return nil, nil
		}
		return InspectTrackedThread(t, tr, false, s.host.AwaitsUser(t), false), nil
	})
	if err == nil && val != nil {
		if check, ok := val.(dg.TrackCheckInput); ok {
			_, _ = s.Manager.RecordTrackedCheck(check)
		}
	}
	_ = s.Manager.DeliveryOutcome(d.ID, "", "accepted", "")
	return true
}
