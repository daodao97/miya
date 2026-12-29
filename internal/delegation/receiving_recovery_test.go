package delegation

import (
	"testing"
	"time"
)

// A notification is a delivery attempt, not the stored result. Neither a
// restart nor a repeated completion receipt may resurrect a withdrawn notice.
func TestReceivingRecoveryKeepsReportsAndDoesNotReplay(t *testing.T) {
	m, now := harness(t, 4)
	in := input("paused")
	in.Notify = true
	if err := m.Pause(in.From, true); err != nil {
		t.Fatal(err)
	}
	add := func(key string) Task {
		t.Helper()
		in.RequestID = key
		task := create(t, m, in)
		observe(t, m, Event{TaskID: task.ID, Target: ref(key), State: Completed, SessionEpoch: key, Sequence: 2, Result: Result{Text: key + " report"}})
		result, err := m.Read(task.ID)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	restart := func() {
		t.Helper()
		var err error
		m, err = Open(NewStore(m.store.dir), Options{Now: func() time.Time { return *now }})
		if err != nil {
			t.Fatal(err)
		}
		if err = m.Recover(); err != nil {
			t.Fatal(err)
		}
	}
	check := func(task Task, state NotifyState, paused bool) {
		t.Helper()
		got, err := m.Read(task.ID)
		w, _, p := m.Notification(task.ID, in.From)
		if err != nil || got.Result.Text != task.Result.Text || got.Result.Availability != ResultAvailable || got.Revision != task.Revision || w.State != state || p != paused {
			t.Fatalf("%s after recovery: revision %d, availability %s, watch %s, pause %v, error %v", task.RequestID, got.Revision, got.Result.Availability, w.State, p, err)
		}
	}
	cancelled := add("cancelled")
	if err := m.Unwatch(in.From, cancelled.ID); err != nil {
		t.Fatal(err)
	}
	expired := add("expired")
	restart()
	check(expired, NotifyPending, true)
	*now = now.Add(DeliveryTTL + time.Second)
	if err := m.ExpireDeliveries(); err != nil {
		t.Fatal(err)
	}
	if err := m.Collect(); err != nil {
		t.Fatal(err)
	}
	current := add("current")
	restart()
	for _, task := range []Task{cancelled, expired, current} {
		observe(t, m, Event{TaskID: task.ID, State: Completed, Sequence: 3, Target: task.Target, SessionEpoch: task.SessionEpoch, Result: Result{Text: "duplicate"}})
	}
	check(cancelled, NotifyCancelled, true)
	check(expired, NotifyExpired, true)
	check(current, NotifyPending, true)
	if d, err := m.ClaimDelivery(in.From); err != nil || d.ID != "" {
		t.Fatal("paused result scheduled itself")
	}
	if err := m.Pause(in.From, false); err != nil {
		t.Fatal(err)
	}
	d, err := m.ClaimDelivery(in.From)
	if err != nil || len(d.TaskIDs) != 1 || d.TaskIDs[0] != current.ID {
		t.Fatal("resume included cancelled or expired notices")
	}
	if err = m.BeginDeliveryInput(d.ID); err != nil {
		t.Fatal(err)
	}
	restart()
	check(current, NotifyNeedsAttention, false)
	if d, err := m.ClaimDelivery(in.From); err != nil || d.ID != "" {
		t.Fatal("ambiguous submission was automatically replayed")
	}
	if err := m.DeliveryOutcome(d.ID, "bound-turn", "accepted", ""); err != nil {
		t.Fatal(err)
	}
	restart()
	check(current, NotifyDelivered, false)
	check(cancelled, NotifyCancelled, false)
	check(expired, NotifyExpired, false)
	if d, err := m.ClaimDelivery(in.From); err != nil || d.ID != "" {
		t.Fatal("delivered receipt was replayed")
	}
}
