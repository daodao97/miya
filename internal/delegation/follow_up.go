package delegation

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	MaxFollowUps     = 3
	MaxFollowUpNote  = 400
	MaxFollowUpDelay = 30 * 24 * time.Hour

	FollowUpPreset30Min           = "30m"
	FollowUpPreset2Hours          = "2h"
	FollowUpPresetTomorrowMorning = "tomorrow_morning"
)

// FollowUpPresetTime computes the due time for a user-facing preset relative
// to now (in now's timezone, so tests using a controllable clock are exact).
func FollowUpPresetTime(now time.Time, preset string) (time.Time, error) {
	switch preset {
	case FollowUpPreset30Min:
		return now.Add(30 * time.Minute), nil
	case FollowUpPreset2Hours:
		return now.Add(2 * time.Hour), nil
	case FollowUpPresetTomorrowMorning:
		y, m, d := now.Date()
		return time.Date(y, m, d+1, 9, 0, 0, 0, now.Location()), nil
	default:
		return time.Time{}, errCode("INVALID_ARGUMENT", "Unsupported follow-up schedule preset")
	}
}

func (m *Manager) ScheduleFollowUp(ref, call string, at time.Time, note string) (Delivery, error) {
	return m.ScheduleFollowUpItem(FollowUpRequest{
		Notify: ref,
		Call:   call,
		At:     at,
		Note:   note,
	})
}

func (m *Manager) ScheduleFollowUpItem(req FollowUpRequest) (Delivery, error) {
	if _, ok := referenceSource(req.Notify); !ok || req.Call == "" {
		return Delivery{}, errCode("CALLER_UNAVAILABLE", "A verified conversation and tool call are required")
	}
	if req.TaskID != "" && !taskIDPattern.MatchString(req.TaskID) {
		return Delivery{}, errCode("INVALID_ARGUMENT", "Invalid task reference for follow-up")
	}
	if req.TrackID != "" && !trackIDPattern.MatchString(req.TrackID) {
		return Delivery{}, errCode("INVALID_ARGUMENT", "Invalid tracked item reference for follow-up")
	}
	note := strings.Join(strings.Fields(req.Note), " ")
	if note == "" || utf8.RuneCountInString(note) > MaxFollowUpNote {
		return Delivery{}, errCode("INVALID_ARGUMENT", "Supply a follow-up note of 1 to 400 characters")
	}
	id := "delivery-" + digest([]byte("follow_up\n" + req.Notify + "\n" + req.Call))[:32]
	var result Delivery
	err := m.change(func(s *Snapshot) error {
		now := m.now()
		at := req.At
		presetUsed := false
		if at.IsZero() && req.Preset != "" {
			var err error
			at, err = FollowUpPresetTime(now, req.Preset)
			if err != nil {
				return err
			}
			presetUsed = true
		}
		at = at.UTC()
		if existing, ok := s.Deliveries[id]; ok {
			sameTarget := existing.FollowUpTaskID == req.TaskID &&
				existing.FollowUpTrackID == req.TrackID &&
				existing.FollowUpAutomationID == req.AutomationID &&
				existing.FollowUpRunStarted.Equal(req.RunStarted)
			sameTime := presetUsed || existing.FollowUpAt.Equal(at)
			if !existing.IsFollowUp() || existing.Notify != req.Notify || !sameTime || existing.FollowUpNote != note || !sameTarget {
				return errCode("INVALID_ARGUMENT", "This tool call already scheduled a different follow-up")
			}
			result = existing
			return nil
		}
		if !at.After(now) || at.After(now.Add(MaxFollowUpDelay)) {
			return errCode("INVALID_ARGUMENT", "Choose a follow-up time in the next 30 days")
		}
		count := 0
		for _, d := range s.Deliveries {
			if d.Notify == req.Notify && d.IsFollowUp() && d.State.Live() && d.Resolution == "" {
				count++
			}
		}
		if count >= MaxFollowUps {
			return errCode("LIMIT_REACHED", "A conversation may have at most three outstanding follow-ups")
		}
		result = Delivery{
			ID:                   id,
			Notify:               req.Notify,
			State:                NotifyPending,
			CreatedAt:            now,
			FollowUpAt:           at,
			FollowUpNote:         note,
			FollowUpTaskID:       req.TaskID,
			FollowUpTrackID:      req.TrackID,
			FollowUpAutomationID: req.AutomationID,
			FollowUpRunStarted:   req.RunStarted.UTC(),
		}
		if req.RunStarted.IsZero() {
			result.FollowUpRunStarted = time.Time{}
		}
		s.Deliveries[id] = result
		return nil
	})
	return result, err
}

// FollowUps gives windows and phones the current timers and ambiguous inputs.
func (m *Manager) FollowUps() []Delivery {
	var out []Delivery
	for _, d := range m.view.Load().Deliveries {
		if d.IsFollowUp() && d.State.Live() && d.Resolution == "" {
			out = append(out, d)
		}
	}
	slices.SortFunc(out, func(a, b Delivery) int {
		if order := a.FollowUpAt.Compare(b.FollowUpAt); order != 0 {
			return order
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

func (m *Manager) HasPendingFollowUps() bool {
	for _, d := range m.view.Load().Deliveries {
		if d.IsFollowUp() && d.State == NotifyPending && d.Resolution == "" {
			return true
		}
	}
	return false
}

// CancelFollowUps cancels an individual timer, or all timers for this receiver
// when id is empty. A timer which might already have sent input is never replayed.
func (m *Manager) CancelFollowUps(ref, id string) error {
	return m.change(func(s *Snapshot) error {
		if id != "" {
			d, exists := s.Deliveries[id]
			if !exists || !d.IsFollowUp() || d.Notify != ref {
				return errCode("FOLLOW_UP_NOT_FOUND", "The follow-up is no longer available")
			}
		}
		for key, d := range s.Deliveries {
			if d.Notify != ref || !d.IsFollowUp() || id != "" && key != id || !d.State.Live() {
				continue
			}
			if d.State.InFlight() {
				d.Resolution = ResolutionAbandoned
				d.ResolutionReason = "The user stopped tracking this follow-up"
			} else {
				d.State = NotifyCancelled
				d.NextAttempt = time.Time{}
			}
			s.Deliveries[key] = d
		}
		return nil
	})
}

func deliveryDueInSnapshot(s Snapshot, d Delivery, now time.Time) bool {
	if d.IsFollowUp() && d.FollowUpTrackID != "" {
		if tr, ok := s.Tracked[d.FollowUpTrackID]; ok && (tr.Paused || TrackedTerminal(tr.State)) {
			return false
		}
	}
	return deliveryDue(d, now, s.Paused[d.Notify])
}

func deliveryDue(d Delivery, now time.Time, paused bool) bool {
	return d.State == NotifyPending && d.Resolution == "" && !now.Before(d.NextAttempt) &&
		(d.IsFollowUp() && !now.Before(d.FollowUpAt) || !d.IsFollowUp() && !paused)
}
