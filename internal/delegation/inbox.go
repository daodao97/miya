package delegation

import (
	"slices"
	"sort"
	"time"
)

// DeleteTask deletes one non-running delegated task (and any predecessors folded
// exclusively into it) from the store, cleaning up its watches, deliveries,
// follow-up timers, and operation receipts while preserving session ancestry.
func (m *Manager) DeleteTask(id string) ([]string, error) {
	deleted, _, err := m.DeleteWorkItems([]string{id}, nil, false)
	return deleted, err
}

// DeleteTrackedThread permanently removes one tracked thread and cancels/removes
// any follow-up timers bound to it without modifying the original conversation.
func (m *Manager) DeleteTrackedThread(id string) error {
	_, _, err := m.DeleteWorkItems(nil, []string{id}, false)
	return err
}

// DeleteWorkItems atomically deletes delegated tasks and/or tracked threads.
// When skipBlocked is true (batch clear), individual items that are currently
// active, submitting a notification, or referenced by a non-terminal task are
// skipped instead of failing the whole batch.
func (m *Manager) DeleteWorkItems(taskIDs, trackedIDs []string, skipBlocked bool) ([]string, int, error) {
	var deletedTasks []string
	deletedTrackedCount := 0
	var firstErr error
	err := m.change(func(s *Snapshot) error {
		removeTasks := map[string]bool{}
		removeTracked := map[string]bool{}

		// Build reverse reference map (ParentTaskID and PreviousTaskID).
		children := map[string][]string{}
		for cid, ct := range s.Tasks {
			if ct.ParentTaskID != "" {
				children[ct.ParentTaskID] = append(children[ct.ParentTaskID], cid)
			}
			if ct.PreviousTaskID != "" && ct.PreviousTaskID != ct.ParentTaskID {
				children[ct.PreviousTaskID] = append(children[ct.PreviousTaskID], cid)
			}
		}

		hasDeliveryState := func(taskID string, match func(Delivery) bool) bool {
			for _, d := range s.Deliveries {
				if d.IsFollowUp() || !match(d) {
					continue
				}
				if slices.Contains(d.TaskIDs, taskID) {
					return true
				}
			}
			return false
		}
		isSubmitting := func(taskID string) bool {
			return hasDeliveryState(taskID, func(d Delivery) bool {
				return d.State == NotifySubmitting && d.Resolution != ResolutionAbandoned
			})
		}
		hasUnresolvedDelivery := func(taskID string) bool {
			return hasDeliveryState(taskID, func(d Delivery) bool {
				return d.State == NotifyNeedsAttention && d.Resolution != ResolutionAbandoned
			})
		}

		// Pre-screen explicitly requested tasks so batch deletion can validate
		// mutual references accurately (e.g. both parent and child in one batch).
		candidateRequested := map[string]bool{}
		for _, id := range taskIDs {
			if id == "" || candidateRequested[id] {
				continue
			}
			t, ok := s.Tasks[id]
			if !ok {
				if !skipBlocked {
					return errCode("TASK_NOT_FOUND", "The work item no longer exists")
				}
				if firstErr == nil {
					firstErr = errCode("TASK_NOT_FOUND", "The work item no longer exists")
				}
				continue
			}
			if !Terminal(t.State) && t.State != NeedsAttention {
				if !skipBlocked {
					return errCode("INVALID_STATE", "Cannot delete a work item while it is still running")
				}
				if firstErr == nil {
					firstErr = errCode("INVALID_STATE", "Cannot delete a work item while it is still running")
				}
				continue
			}
			if isSubmitting(id) {
				if !skipBlocked {
					return errCode("INVALID_STATE", "Notification is currently being delivered; try again shortly")
				}
				if firstErr == nil {
					firstErr = errCode("INVALID_STATE", "Notification is currently being delivered; try again shortly")
				}
				continue
			}
			candidateRequested[id] = true
		}

		// Iteratively reject any requested task still referenced by a
		// non-terminal surviving task (fixed point for multi-level chains).
		for {
			changed := false
			for id := range candidateRequested {
				for _, cid := range children[id] {
					if candidateRequested[cid] {
						continue
					}
					if ct, ok := s.Tasks[cid]; ok && !Terminal(ct.State) {
						delete(candidateRequested, id)
						changed = true
						if !skipBlocked {
							return errCode("TASK_REFERENCED", "Cannot delete this work item while a follow-up or child task is still active")
						}
						if firstErr == nil {
							firstErr = errCode("TASK_REFERENCED", "Cannot delete this work item while a follow-up or child task is still active")
						}
						break
					}
				}
			}
			if !changed {
				break
			}
		}
		for id := range candidateRequested {
			removeTasks[id] = true
		}

		// Also remove folded PreviousTaskID predecessors belonging exclusively to
		// removed tasks so older attempts do not reappear in Work items.
		var roots []string
		for id := range removeTasks {
			roots = append(roots, id)
		}
		sort.Strings(roots)
		for _, rootID := range roots {
			cur := s.Tasks[rootID]
			hasCompletedAbove := cur.State == Completed && cur.Result.Availability == ResultAvailable
			seen := map[string]bool{rootID: true}
			for prevID := cur.PreviousTaskID; prevID != "" && !seen[prevID]; {
				seen[prevID] = true
				prev, ok := s.Tasks[prevID]
				if !ok {
					break
				}
				if removeTasks[prevID] {
					if prev.State == Completed && prev.Result.Availability == ResultAvailable {
						hasCompletedAbove = true
					}
					prevID = prev.PreviousTaskID
					continue
				}
				if !(Terminal(prev.State) || (prev.State == NeedsAttention && prev.Resolution == ResolutionAbandoned)) {
					break
				}
				if prev.State == Failed && !hasCompletedAbove {
					break
				}
				if isSubmitting(prevID) || hasUnresolvedDelivery(prevID) {
					break
				}
				referencedOutside := false
				for _, cid := range children[prevID] {
					if !removeTasks[cid] {
						referencedOutside = true
						break
					}
				}
				if referencedOutside {
					break
				}
				removeTasks[prevID] = true
				if prev.State == Completed && prev.Result.Availability == ResultAvailable {
					hasCompletedAbove = true
				}
				prevID = prev.PreviousTaskID
			}
		}

		for _, tid := range trackedIDs {
			if tid == "" || removeTracked[tid] {
				continue
			}
			if _, ok := s.Tracked[tid]; !ok {
				if !skipBlocked {
					return errCode("TRACK_NOT_FOUND", "Tracked item no longer exists")
				}
				if firstErr == nil {
					firstErr = errCode("TRACK_NOT_FOUND", "Tracked item no longer exists")
				}
				continue
			}
			removeTracked[tid] = true
		}

		if len(removeTasks) == 0 && len(removeTracked) == 0 {
			return firstErr
		}

		// Clear dangling ParentTaskID / PreviousTaskID links on surviving terminal
		// tasks so validateSnapshot stays clean when an independent terminal task
		// is deleted while another terminal task still linked to it.
		for id, t := range s.Tasks {
			if removeTasks[id] {
				continue
			}
			changed := false
			if t.ParentTaskID != "" && removeTasks[t.ParentTaskID] {
				t.ParentTaskID = ""
				changed = true
			}
			if t.PreviousTaskID != "" && removeTasks[t.PreviousTaskID] {
				t.PreviousTaskID = ""
				changed = true
			}
			if changed {
				s.Tasks[id] = t
			}
		}

		for id := range removeTasks {
			delete(s.Tasks, id)
			deletedTasks = append(deletedTasks, id)
		}
		sort.Strings(deletedTasks)

		for id := range removeTracked {
			delete(s.Tracked, id)
			deletedTrackedCount++
		}

		for key, w := range s.Watches {
			if removeTasks[w.TaskID] {
				delete(s.Watches, key)
			}
		}
		for key, op := range s.Operations {
			if op.Name != "cancel_all" && removeTasks[op.TaskID] {
				delete(s.Operations, key)
			}
		}
		for key, d := range s.Deliveries {
			if d.IsFollowUp() {
				if (d.FollowUpTaskID != "" && removeTasks[d.FollowUpTaskID]) || (d.FollowUpTrackID != "" && removeTracked[d.FollowUpTrackID]) {
					if d.State.InFlight() {
						d.Resolution = ResolutionAbandoned
						d.ResolutionReason = "The user deleted the work item"
						s.Deliveries[key] = d
					} else {
						delete(s.Deliveries, key)
					}
				}
				continue
			}
			var kept []string
			for _, id := range d.TaskIDs {
				if !removeTasks[id] {
					kept = append(kept, id)
				}
			}
			if len(kept) == 0 {
				delete(s.Deliveries, key)
			} else if len(kept) != len(d.TaskIDs) {
				d.TaskIDs = kept
				s.Deliveries[key] = d
			}
		}
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	if len(deletedTasks) > 0 {
		_ = m.store.Prune()
	}
	return deletedTasks, deletedTrackedCount, nil
}

// CancelAutomationFollowUps removes or abandons scheduled check-in timers bound
// to a dismissed automation run.
func (m *Manager) CancelAutomationFollowUps(autoID string, runStarted time.Time) error {
	if autoID == "" || runStarted.IsZero() {
		return nil
	}
	return m.change(func(s *Snapshot) error {
		for key, d := range s.Deliveries {
			if !d.IsFollowUp() || d.FollowUpAutomationID != autoID || !d.FollowUpRunStarted.Equal(runStarted) {
				continue
			}
			if d.State.InFlight() {
				d.Resolution = ResolutionAbandoned
				d.ResolutionReason = "The user dismissed the automation work item"
				s.Deliveries[key] = d
			} else {
				delete(s.Deliveries, key)
			}
		}
		return nil
	})
}

// InboxSnapshot returns a consistent read-only cut of non-expired tasks,
// watches, deliveries, and pause states without copying operation receipts.
type InboxCut struct {
	Revision   uint64
	Tasks      map[string]Task
	Watches    map[string]Watch
	Deliveries map[string]Delivery
	Paused     map[string]bool
	Tracked    map[string]TrackedThread
}

func (m *Manager) InboxSnapshot() InboxCut {
	view := m.view.Load()
	cut := InboxCut{
		Revision:   view.Revision,
		Tasks:      make(map[string]Task, len(view.Tasks)),
		Watches:    make(map[string]Watch, len(view.Watches)),
		Deliveries: make(map[string]Delivery, len(view.Deliveries)),
		Paused:     make(map[string]bool, len(view.Paused)),
		Tracked:    make(map[string]TrackedThread, len(view.Tracked)),
	}
	for id, t := range view.Tasks {
		if t.Result.Availability != ResultExpired {
			cut.Tasks[id] = cloneTask(t)
		}
	}
	for k, w := range view.Watches {
		cut.Watches[k] = w
	}
	for id, d := range view.Deliveries {
		d.TaskIDs = slices.Clone(d.TaskIDs)
		cut.Deliveries[id] = d
	}
	for ref, paused := range view.Paused {
		cut.Paused[ref] = paused
	}
	for id, tr := range view.Tracked {
		cut.Tracked[id] = cloneTracked(tr)
	}
	return cut
}

// InboxTasks takes a consistent cut without copying the historical prompts,
// deliveries or operation receipts. Keep live work ahead of recent results.
func (m *Manager) InboxTasks(limit int) ([]Task, uint64, bool) {
	view := m.view.Load()
	ids := make([]string, 0, len(view.Tasks))
	for id, t := range view.Tasks {
		if t.Result.Availability != ResultExpired {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := view.Tasks[ids[i]], view.Tasks[ids[j]]
		if Terminal(a.State) != Terminal(b.State) {
			return !Terminal(a.State)
		}
		x, y := a.CreatedAt, b.CreatedAt
		if Terminal(a.State) {
			x, y = a.FinishedAt, b.FinishedAt
		}
		if x.Equal(y) {
			return a.ID > b.ID
		}
		return x.After(y)
	})
	more := len(ids) > limit
	if more {
		ids = ids[:limit]
	}
	out := make([]Task, 0, len(ids))
	for _, id := range ids {
		out = append(out, cloneTask(view.Tasks[id]))
	}
	return out, view.Revision, more
}

// ReviewResult is a person's decision about one immutable execution result.
// It neither changes the outcome nor acknowledges delivery to the parent.
func (m *Manager) ReviewResult(id string, revision uint64, accept bool) error {
	return m.change(func(s *Snapshot) error {
		t, ok := s.Tasks[id]
		if !ok {
			return errCode("TASK_NOT_FOUND", "Unknown execution")
		}
		if t.Revision != revision {
			return errCode("STALE_REVISION", "The result changed; refresh before reviewing")
		}
		if t.State != Completed || t.Result.Availability != ResultAvailable {
			return errCode("INVALID_STATE", "No completed result to review")
		}
		if accept && t.AcceptedAt.IsZero() {
			t.AcceptedAt = m.now()
		} else if !accept {
			t.AcceptedAt = time.Time{}
		}
		s.Tasks[id] = t
		return nil
	})
}
