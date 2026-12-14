package delegation

import (
	"testing"
	"time"
)

func TestWorkInboxReview(t *testing.T) {
	m, now := harness(t, 4)
	first := create(t, m, input("first"))
	observe(t, m, Event{TaskID: first.ID, State: Completed, Result: Result{Text: "See report"}})
	*now = now.Add(time.Hour)
	failed := create(t, m, input("failed"))
	observe(t, m, Event{TaskID: failed.ID, State: Failed, Result: Result{Text: "failed"}})
	queued := create(t, m, input("next"))
	rows, rev, more := m.InboxTasks(2)
	if !more || rev != m.Revision() || len(rows) != 2 || rows[0].ID != queued.ID || rows[1].ID != failed.ID {
		t.Fatalf("unexpected order %+v", rows)
	}
	for _, item := range rows {
		if m.ReviewResult(item.ID, item.Revision, true) == nil {
			t.Fatal("accepted unfinished or failed task")
		}
	}
	first, _ = m.Read(first.ID)
	if err := m.ReviewResult(first.ID, first.Revision, true); err != nil {
		t.Fatal(err)
	}
	if err := m.ReviewResult(first.ID, first.Revision, false); !IsCode(err, "STALE_REVISION") {
		t.Fatal(err)
	}
	snapshot, err := m.store.Load()
	if err != nil {
		t.Fatal(err)
	}
	saved := snapshot.Tasks[first.ID]
	if !saved.AcceptedAt.Equal(*now) || saved.State != Completed || saved.Result.Text != "See report" {
		t.Fatalf("review not saved %+v", saved)
	}
	if err := m.ReviewResult(first.ID, saved.Revision, false); err != nil {
		t.Fatal(err)
	}
	if got, _ := m.Read(first.ID); !got.AcceptedAt.IsZero() {
		t.Fatal("review not undone")
	}
}
