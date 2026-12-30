package delegation

import (
	"os"
	"path/filepath"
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

func TestDeleteWorkItems(t *testing.T) {
	m, now := harness(t, 4)

	// 1. Folded chain: t1 (failed) -> t2 (completed with result). Deleting t2 must
	// also remove folded t1, its watches, deliveries, follow-ups, operations, and disk files,
	// while preserving session ancestry in s.Parents.
	in1 := input("chain-1")
	in1.Notify = true
	t1 := create(t, m, in1)
	observe(t, m, Event{TaskID: t1.ID, Target: ref("worker-chain"), State: Failed, Result: Result{Error: "timeout"}})

	in2 := input("chain-2")
	in2.Target = ref("worker-chain")
	in2.PreviousTaskID = t1.ID
	in2.Notify = true
	t2 := create(t, m, in2)
	observe(t, m, Event{TaskID: t2.ID, Target: ref("worker-chain"), State: Completed, Result: Result{Text: "Done"}})

	if _, err := m.ScheduleFollowUpItem(FollowUpRequest{
		Notify: t2.From,
		Call:   "fu-t2",
		At:     now.Add(30 * time.Minute),
		Note:   "Check t2",
		TaskID: t2.ID,
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Mutate(Operation{Caller: t2.From, RequestID: "op-t2", Name: "recheck", TaskID: t2.ID}); err != nil {
		t.Fatal(err)
	}

	deleted, err := m.DeleteTask(t2.ID)
	if err != nil {
		t.Fatalf("DeleteTask(t2): %v", err)
	}
	if len(deleted) != 2 {
		t.Fatalf("expected both t2 and folded t1 deleted, got %v", deleted)
	}
	if _, err := m.Read(t1.ID); !IsCode(err, "TASK_NOT_FOUND") {
		t.Fatalf("folded predecessor t1 still readable: %v", err)
	}
	if _, err := m.Read(t2.ID); !IsCode(err, "TASK_NOT_FOUND") {
		t.Fatalf("t2 still readable: %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.store.dir, "tasks", t2.ID)); !os.IsNotExist(err) {
		t.Fatalf("expected deleted task dir pruned, err=%v", err)
	}
	view := m.View()
	if len(view.Watches) != 0 || len(view.Deliveries) != 0 || len(view.Operations) != 0 {
		t.Fatalf("leftover metadata after delete: watches=%d deliveries=%d ops=%d", len(view.Watches), len(view.Deliveries), len(view.Operations))
	}
	if view.Parents[ref("worker-chain")] != t1.From {
		t.Fatalf("session ancestry lost after delete: %+v", view.Parents)
	}

	// 2. Running task cannot be deleted; NeedsAttention task CAN be deleted and frees its slot.
	active := create(t, m, input("active"))
	observe(t, m, Event{TaskID: active.ID, Target: ref("worker-active"), State: Running})
	if _, err := m.DeleteTask(active.ID); !IsCode(err, "INVALID_STATE") {
		t.Fatalf("expected INVALID_STATE deleting running task, got %v", err)
	}

	stuck := create(t, m, input("stuck"))
	observe(t, m, Event{TaskID: stuck.ID, Target: ref("worker-stuck"), State: NeedsAttention})
	if _, err := m.DeleteTask(stuck.ID); err != nil {
		t.Fatalf("DeleteTask(stuck NeedsAttention): %v", err)
	}
	if _, err := m.Read(stuck.ID); !IsCode(err, "TASK_NOT_FOUND") {
		t.Fatalf("stuck task still exists: %v", err)
	}

	// 3. Failed predecessor referenced by active retry cannot be deleted until retry is terminal.
	f1 := create(t, m, input("f1"))
	observe(t, m, Event{TaskID: f1.ID, Target: ref("worker-f"), State: Failed, Result: Result{Error: "err 1"}})
	inF2 := input("f2")
	inF2.Target = ref("worker-f")
	inF2.PreviousTaskID = f1.ID
	f2 := create(t, m, inF2)
	observe(t, m, Event{TaskID: f2.ID, Target: ref("worker-f"), State: Running})
	if _, err := m.DeleteTask(f1.ID); !IsCode(err, "TASK_REFERENCED") {
		t.Fatalf("expected TASK_REFERENCED while retry is running, got %v", err)
	}
	// Once retry also fails (terminal), deleting f1 clears f2.PreviousTaskID cleanly.
	observe(t, m, Event{TaskID: f2.ID, Target: ref("worker-f"), State: Failed, Result: Result{Error: "err 2"}})
	if _, err := m.DeleteTask(f1.ID); err != nil {
		t.Fatalf("DeleteTask(f1) after terminal retry: %v", err)
	}
	f2After, err := m.Read(f2.ID)
	if err != nil || f2After.PreviousTaskID != "" {
		t.Fatalf("expected f2 surviving with cleared PreviousTaskID, got %+v %v", f2After, err)
	}

	// 4. Tracked thread deletion removes tracked item and bound follow-up.
	tr, _, err := m.UpsertTrackedThread(TrackInput{
		ThreadRef:  ref("tracked-1"),
		Workspace:  "/project",
		Goal:       "Verify release",
		BaselineAt: *now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.ScheduleFollowUpItem(FollowUpRequest{
		Notify:  ref("tracked-1"),
		Call:    "fu-tr",
		At:      now.Add(time.Hour),
		Note:    "Check tracked",
		TrackID: tr.ID,
	}); err != nil {
		t.Fatal(err)
	}

	// 5. Batch delete skips active task and deletes eligible f2 + tracked thread.
	delTasks, delTracked, err := m.DeleteWorkItems([]string{active.ID, f2.ID}, []string{tr.ID}, true)
	if err != nil {
		t.Fatalf("batch DeleteWorkItems: %v", err)
	}
	if len(delTasks) != 1 || delTasks[0] != f2.ID || delTracked != 1 {
		t.Fatalf("unexpected batch result: tasks=%v tracked=%d", delTasks, delTracked)
	}
	if _, ok := m.Tracked(tr.ID); ok {
		t.Fatal("tracked item still exists after batch delete")
	}
	if len(m.View().Deliveries) != 0 {
		t.Fatalf("tracked follow-up not cleaned up: %+v", m.View().Deliveries)
	}

	// 6. Store reloads cleanly from disk after deletions.
	restarted, err := Open(NewStore(m.store.dir), Options{})
	if err != nil {
		t.Fatalf("reopen after delete: %v", err)
	}
	if len(restarted.View().Tasks) != 1 {
		t.Fatalf("expected only active task remaining after reload, got %+v", restarted.View().Tasks)
	}
}
