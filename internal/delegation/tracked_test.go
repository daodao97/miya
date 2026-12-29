package delegation

import (
	"testing"
	"time"
)

func TestTrackedThreadIdempotentBindAndPersistence(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	m, err := Open(NewStore(dir), Options{Now: clock})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	ref := "miya://0123456789abcdef0123456789abcdef/thread/codex/codex-default/thread-ruslink"
	first, created, err := m.UpsertTrackedThread(TrackInput{
		RequestID:     "req-1",
		ThreadRef:     ref,
		Workspace:     "/tmp/ruslink",
		Agent:         "codex",
		Title:         "RusLink file translation",
		Goal:          "Verify Android test APK",
		Criteria:      []string{"APK version & env", "Signature check", "Translation entry"},
		BaselineAt:    now,
		BaselineCount: 4,
	})
	if err != nil || !created {
		t.Fatalf("first upsert: created=%v err=%v", created, err)
	}
	if first.State != TrackActive || len(first.Criteria) != 3 {
		t.Fatalf("unexpected initial state: %+v", first)
	}

	// Duplicate click / request_id replay returns the same item without duplicating.
	replay, created, err := m.UpsertTrackedThread(TrackInput{
		RequestID:  "req-1",
		ThreadRef:  ref,
		Workspace:  "/tmp/ruslink",
		Goal:       "Verify Android test APK",
		Criteria:   []string{"APK version & env"},
		BaselineAt: now.Add(time.Minute),
	})
	if err != nil || created || replay.ID != first.ID {
		t.Fatalf("replay should be idempotent: created=%v id=%s want=%s err=%v", created, replay.ID, first.ID, err)
	}

	// Second upsert on same active thread updates goal/criteria in place.
	updated, created, err := m.UpsertTrackedThread(TrackInput{
		RequestID: "req-2",
		ThreadRef: ref,
		Workspace: "/tmp/ruslink",
		Goal:      "Verify Android test APK before release",
		Criteria:  []string{"APK version & env", "Signature check", "Translation entry", "Crash-free launch"},
	})
	if err != nil || created || updated.ID != first.ID {
		t.Fatalf("second upsert must bind single item: created=%v id=%s want=%s err=%v", created, updated.ID, first.ID, err)
	}
	if len(m.AllTracked()) != 1 || len(updated.Criteria) != 4 {
		t.Fatalf("expected 1 tracked item with 4 criteria, got count=%d criteria=%d", len(m.AllTracked()), len(updated.Criteria))
	}

	// Reopen from disk and verify persistence.
	reopened, err := Open(NewStore(dir), Options{Now: clock})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	got, ok := reopened.ActiveTrackedForThread(ref)
	if !ok || got.ID != first.ID || got.Goal != updated.Goal || len(got.Criteria) != 4 {
		t.Fatalf("reopened mismatch: ok=%v got=%+v", ok, got)
	}
}

func TestTrackedThreadBaselineStaleMissingReportAndBudget(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	m, err := Open(NewStore(dir), Options{Now: clock})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	ref := "miya://0123456789abcdef0123456789abcdef/thread/codex/codex-default/thread-budget"
	tr, _, err := m.UpsertTrackedThread(TrackInput{
		ThreadRef:  ref,
		Workspace:  "/tmp/ruslink",
		Goal:       "Verify Android APK",
		Criteria:   []string{"APK version", "Signature"},
		BaselineAt: now,
		MaxChecks:  2,
		TTL:        24 * time.Hour,
	})
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}

	// Output older than baseline_at must be rejected as stale evidence.
	now = now.Add(10 * time.Minute)
	got, err := m.RecordTrackedCheck(TrackCheckInput{
		ID:           tr.ID,
		HasNewOutput: true,
		OutputText:   "Yesterday APK passed",
		OutputAt:     tr.BaselineAt.Add(-time.Hour),
	})
	if err != nil {
		t.Fatalf("stale check: %v", err)
	}
	if !got.StaleIgnored || got.ResultVersion != 0 || got.LastSummary != "" || got.State != TrackActive {
		t.Fatalf("stale output should be ignored: %+v", got)
	}

	// Empty turn completion marks MissingReport & Blocked (never accepted).
	now = now.Add(5 * time.Minute)
	got, err = m.RecordTrackedCheck(TrackCheckInput{
		ID:            tr.ID,
		MissingReport: true,
	})
	if err != nil {
		t.Fatalf("missing report check: %v", err)
	}
	if !got.MissingReport || got.State != TrackBlocked || got.BlockReason != "no_report" {
		t.Fatalf("expected blocked no_report, got: %+v", got)
	}

	// Check limit reached (MaxChecks == 2): further automatic check stays blocked without incrementing CheckCount.
	now = now.Add(5 * time.Minute)
	got, err = m.RecordTrackedCheck(TrackCheckInput{
		ID:           tr.ID,
		HasNewOutput: true,
		OutputText:   "Should not auto-run past budget",
		OutputAt:     now,
	})
	if err != nil {
		t.Fatalf("budget check: %v", err)
	}
	if got.CheckCount != 2 || got.State != TrackBlocked || got.BlockReason != "check_limit_reached" {
		t.Fatalf("expected check_limit_reached, got: %+v", got)
	}

	// Manual refresh bypasses auto check limit and records genuine post-baseline output.
	got, err = m.RecordTrackedCheck(TrackCheckInput{
		ID:           tr.ID,
		Manual:       true,
		HasNewOutput: true,
		OutputText:   "Gradle passed, APK signature pending",
		OutputAt:     now,
	})
	if err != nil {
		t.Fatalf("manual check: %v", err)
	}
	if got.State != TrackActive || got.ResultVersion != 1 || got.LastSummary == "" || !got.AcceptedAt.IsZero() {
		t.Fatalf("manual check should record version 1 and stay unaccepted: %+v", got)
	}

	// TTL expiry transitions to expired (never automatically accepted).
	now = tr.ExpiresAt.Add(time.Minute)
	if err := m.ExpireTrackedThreads(); err != nil {
		t.Fatalf("expire: %v", err)
	}
	got, _ = m.Tracked(tr.ID)
	if got.State != TrackExpired || !got.AcceptedAt.IsZero() {
		t.Fatalf("expected expired without acceptance: %+v", got)
	}
}

func TestTrackedThreadPauseSurvivesRestartAndBlocksFollowUp(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	m, err := Open(NewStore(dir), Options{Now: clock})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	ref := "miya://0123456789abcdef0123456789abcdef/thread/codex/codex-default/thread-pause"
	tr, _, err := m.UpsertTrackedThread(TrackInput{
		ThreadRef:  ref,
		Workspace:  "/tmp/ruslink",
		Goal:       "Watch APK",
		BaselineAt: now,
	})
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if _, err := m.ScheduleFollowUpItem(FollowUpRequest{
		Notify:  ref,
		Call:    "track-recheck-1",
		Preset:  FollowUpPreset30Min,
		Note:    "Check APK",
		TrackID: tr.ID,
	}); err != nil {
		t.Fatalf("schedule follow-up: %v", err)
	}
	if _, err := m.SetTrackedPaused(tr.ID, true); err != nil {
		t.Fatalf("pause: %v", err)
	}

	// Simulate server restart and advance past follow-up due time.
	now = now.Add(time.Hour)
	reopened, err := Open(NewStore(dir), Options{Now: clock})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	got, ok := reopened.Tracked(tr.ID)
	if !ok || !got.Paused {
		t.Fatalf("pause state must survive restart: %+v", got)
	}
	if pending := reopened.PendingReceivers(); len(pending) != 0 {
		t.Fatalf("paused tracked thread must not wake follow-up: %v", pending)
	}

	// Automatic check while paused is a no-op.
	got, err = reopened.RecordTrackedCheck(TrackCheckInput{
		ID:           tr.ID,
		HasNewOutput: true,
		OutputText:   "New report while paused",
		OutputAt:     now,
	})
	if err != nil || got.CheckCount != 0 || got.ResultVersion != 0 {
		t.Fatalf("auto check while paused must be skipped: %+v err=%v", got, err)
	}

	// Resume unlocks due follow-up.
	if _, err := reopened.SetTrackedPaused(tr.ID, false); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if pending := reopened.PendingReceivers(); len(pending) != 1 {
		t.Fatalf("resumed tracked thread should allow follow-up, got %v", pending)
	}

	// Manual acceptance and undo.
	acc, err := reopened.AcceptTrackedThread(tr.ID, true)
	if err != nil || acc.State != TrackAccepted || acc.AcceptedAt.IsZero() {
		t.Fatalf("accept: %+v err=%v", acc, err)
	}
	undone, err := reopened.AcceptTrackedThread(tr.ID, false)
	if err != nil || undone.State != TrackActive || !undone.AcceptedAt.IsZero() {
		t.Fatalf("undo accept: %+v err=%v", undone, err)
	}

	// Cancel cancels linked follow-up timers too.
	cancelled, err := reopened.CancelTrackedThread(tr.ID)
	if err != nil || cancelled.State != TrackCancelled {
		t.Fatalf("cancel: %+v err=%v", cancelled, err)
	}
	if len(reopened.FollowUps()) != 0 {
		t.Fatalf("cancelling tracked thread should cancel linked follow-ups")
	}
}
