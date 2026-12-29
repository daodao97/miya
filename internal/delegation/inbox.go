package delegation

import (
	"slices"
	"sort"
	"time"
)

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
