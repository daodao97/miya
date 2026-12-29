package controller

import (
	"errors"
	"strings"
	"time"

	"miya/internal/appmodel"
	"miya/internal/async"
	"miya/internal/chat/model"
	dg "miya/internal/delegation"
	"miya/internal/delegation/coordinator"
	"miya/internal/textutil"
)

func (c *Controller) trackThreadFromUI(req appmodel.TrackThreadRequest) (any, error) {
	s := c.Collaboration
	if req.Source != c.ReferenceSource || req.Source == "" {
		return nil, errors.New("Invalid follow-through source")
	}
	t, found := c.ThreadByReference(req.ThreadRef)
	if !found {
		return nil, errors.New("THREAD_NOT_FOUND: Conversation is unavailable")
	}
	workspace := c.ThreadWorkspace(t.ID)
	title := textutil.FirstNonEmpty(strings.TrimSpace(t.Title), strings.TrimSpace(req.Goal))
	lastMsgID := 0
	for _, m := range t.Messages {
		if m.ID > lastMsgID {
			lastMsgID = m.ID
		}
	}
	var ttl time.Duration
	if req.TTLHours > 0 {
		ttl = time.Duration(req.TTLHours) * time.Hour
	}
	in := dg.TrackInput{
		RequestID:     strings.TrimSpace(req.RequestID),
		ThreadRef:     req.ThreadRef,
		Workspace:     workspace,
		Agent:         model.ThreadAgent(t),
		Title:         title,
		Goal:          req.Goal,
		Criteria:      req.Criteria,
		AnchorExcerpt: req.AnchorExcerpt,
		BaselineAt:    time.Now().UTC(),
		BaselineMsgID: lastMsgID,
		BaselineCount: len(t.Messages),
		TTL:           ttl,
	}
	preset := strings.TrimSpace(req.CheckPreset)
	return async.Reply(func() (any, error) {
		return s.Call(func() (any, error) {
			tr, created, err := s.Manager.UpsertTrackedThread(in)
			if err != nil {
				return nil, err
			}
			if preset != "" {
				callID := "track-init:" + tr.ID + ":" + textutil.FirstNonEmpty(in.RequestID, textutil.NewID())
				_, _ = s.Manager.ScheduleFollowUpItem(dg.FollowUpRequest{
					Notify:  tr.ThreadRef,
					Call:    callID,
					Preset:  preset,
					Note:    "Check progress: " + tr.Goal,
					TrackID: tr.ID,
				})
			}
			return map[string]any{
				"track_id": tr.ID,
				"created":  created,
				"state":    string(tr.State),
			}, nil
		})
	}), nil
}

func (c *Controller) updateTrackedThreadFromUI(req appmodel.TrackThreadUpdate) (any, error) {
	s := c.Collaboration
	if req.Source != c.ReferenceSource || req.Source == "" || req.TrackedID == "" {
		return nil, errors.New("Invalid follow-through update")
	}
	criteria := make([]dg.TrackCriterion, 0, len(req.Criteria))
	for _, item := range req.Criteria {
		criteria = append(criteria, dg.TrackCriterion{
			ID:        item.ID,
			Label:     item.Label,
			Met:       item.Met,
			UpdatedAt: item.UpdatedAt,
		})
	}
	in := dg.TrackUpdateInput{
		ID:           req.TrackedID,
		Goal:         req.Goal,
		Criteria:     criteria,
		ReplaceItems: req.ReplaceItems,
		ToggleItemID: req.ToggleItemID,
		ResetChecks:  req.ResetChecks,
	}
	if req.ExtendHours > 0 {
		in.ExtendTTL = time.Duration(req.ExtendHours) * time.Hour
	}
	return async.Reply(func() (any, error) {
		return s.Call(func() (any, error) {
			tr, err := s.Manager.UpdateTrackedThread(in)
			if err != nil {
				return nil, err
			}
			return map[string]any{"track_id": tr.ID, "revision": tr.Revision}, nil
		})
	}), nil
}

func (c *Controller) pauseTrackedThreadFromUI(req appmodel.TrackThreadAction) (any, error) {
	s := c.Collaboration
	if req.Source != c.ReferenceSource || req.Source == "" || req.TrackedID == "" {
		return nil, errors.New("Invalid follow-through action")
	}
	return async.Reply(func() (any, error) {
		return s.Call(func() (any, error) {
			tr, err := s.Manager.SetTrackedPaused(req.TrackedID, req.Paused)
			if err != nil {
				return nil, err
			}
			return map[string]any{"track_id": tr.ID, "paused": tr.Paused}, nil
		})
	}), nil
}

func (c *Controller) checkTrackedThreadFromUI(req appmodel.TrackThreadAction) (any, error) {
	s := c.Collaboration
	if req.Source != c.ReferenceSource || req.Source == "" || req.TrackedID == "" {
		return nil, errors.New("Invalid follow-through check")
	}
	tr, ok := s.Manager.Tracked(req.TrackedID)
	if !ok {
		return nil, errors.New("TRACK_NOT_FOUND: Tracked item no longer exists")
	}
	t, found := c.ThreadByReference(tr.ThreadRef)
	if !found {
		return nil, errors.New("THREAD_NOT_FOUND: Original conversation is unavailable")
	}
	check := coordinator.InspectTrackedThread(t, tr, true, c.WaitingThreads().Has(t), false)
	return async.Reply(func() (any, error) {
		return s.Call(func() (any, error) {
			updated, err := s.Manager.RecordTrackedCheck(check)
			if err != nil {
				return nil, err
			}
			return map[string]any{
				"track_id":       updated.ID,
				"state":          string(updated.State),
				"result_version": updated.ResultVersion,
			}, nil
		})
	}), nil
}

func (c *Controller) acceptTrackedThreadFromUI(req appmodel.TrackThreadAction) (any, error) {
	s := c.Collaboration
	if req.Source != c.ReferenceSource || req.Source == "" || req.TrackedID == "" {
		return nil, errors.New("Invalid follow-through acceptance")
	}
	return async.Reply(func() (any, error) {
		return s.Call(func() (any, error) {
			tr, err := s.Manager.AcceptTrackedThread(req.TrackedID, req.Accept)
			if err != nil {
				return nil, err
			}
			return map[string]any{"track_id": tr.ID, "state": string(tr.State)}, nil
		})
	}), nil
}

func (c *Controller) cancelTrackedThreadFromUI(req appmodel.TrackThreadAction) (any, error) {
	s := c.Collaboration
	if req.Source != c.ReferenceSource || req.Source == "" || req.TrackedID == "" {
		return nil, errors.New("Invalid follow-through cancellation")
	}
	return async.Reply(func() (any, error) {
		return s.Call(func() (any, error) {
			tr, err := s.Manager.CancelTrackedThread(req.TrackedID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"track_id": tr.ID, "state": string(tr.State)}, nil
		})
	}), nil
}

// askTrackedThreadFromUI sends one user-confirmed message to the bound
// conversation. It is strictly manual and idempotent by request_id.
func (c *Controller) askTrackedThreadFromUI(req appmodel.TrackThreadAsk) (any, error) {
	s := c.Collaboration
	msg := strings.TrimSpace(req.Message)
	if req.Source != c.ReferenceSource || req.Source == "" || req.TrackedID == "" || msg == "" {
		return nil, errors.New("Invalid follow-through message")
	}
	reqID := strings.TrimSpace(req.RequestID)
	if reqID == "" {
		reqID = "ui-track-ask-" + textutil.NewID()
	}
	if prev, ok := c.uiFollowUpReceipts[reqID]; ok {
		return prev, nil
	}
	tr, ok := s.Manager.Tracked(req.TrackedID)
	if !ok {
		return nil, errors.New("TRACK_NOT_FOUND: Tracked item no longer exists")
	}
	target, found := c.ThreadByReference(tr.ThreadRef)
	if !found || target.ReadOnly {
		return nil, errors.New("THREAD_NOT_FOUND: Original conversation is unavailable")
	}
	tid := c.SubmitExpanded(model.SendRequest{
		ThreadID:  target.ID,
		Project:   c.ThreadWorkspace(target.ID),
		Agent:     model.ThreadAgent(target),
		ProfileID: model.ThreadProfileID(target),
		Text:      msg,
	})
	if tid == 0 {
		errMsg := c.LastSubmitError
		if errMsg == "" {
			errMsg = "Failed to send message to original conversation"
		}
		return nil, errors.New(errMsg)
	}
	return c.rememberUIFollowUp(reqID, map[string]any{
		"track_id":  tr.ID,
		"thread_id": tid,
		"sent":      true,
	}), nil
}

// trackedThreadOnUpdate observes ordinary conversation lifecycle transitions in
// strictly read-only mode. It never sends prompts or mutates the conversation.
func (c *Controller) trackedThreadOnUpdate(old, next model.Thread, _ string) {
	s := c.Collaboration
	if s == nil || s.Manager == nil || next.ServerID == "" {
		return
	}
	turnEnded := old.Busy && !next.Busy
	if !turnEnded {
		return
	}
	ref := c.ThreadRef(next).URL()
	if ref == "" {
		return
	}
	tr, ok := s.Manager.ActiveTrackedForThread(ref)
	if !ok || tr.Paused || dg.TrackedTerminal(tr.State) {
		return
	}
	awaiting := c.WaitingThreads().Has(next)
	check := coordinator.InspectTrackedThread(next, tr, false, awaiting, true)
	s.Post(func() {
		_, _ = s.Manager.RecordTrackedCheck(check)
	})
}
