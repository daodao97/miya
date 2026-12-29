package controller

import (
	"sync"
	"testing"
	"time"

	"miya/internal/agent/account"
	agentmeta "miya/internal/agent/catalog"
	"miya/internal/agent/quota"
	"miya/internal/appmodel"
	"miya/internal/chat/model"
	"miya/internal/interaction"
	"miya/internal/uiruntime"
)

func newBareTestController(t *testing.T, cwd string) *Controller {
	t.Helper()
	var mu sync.Mutex
	c := &Controller{
		WindowState: appmodel.WindowState{
			Cwd:          cwd,
			ProjectCache: map[string][]model.Thread{},
		},
		Serial: 100,
		Run: func(fn func()) {
			mu.Lock()
			defer mu.Unlock()
			fn()
		},
	}
	c.Threads, c.SetThreads = uiruntime.CreateSignal([]model.Thread{})
	c.Active, c.SetActive = uiruntime.CreateSignal(0)
	c.Draft, c.SetDraft = uiruntime.CreateSignal("")
	c.Attachments, c.SetAttachments = uiruntime.CreateSignal([]string{})
	c.Approvals, c.SetApprovals = uiruntime.CreateSignal([]interaction.Request{})
	c.Revision, c.SetRevision = uiruntime.CreateSignal(0)
	t.Cleanup(func() {
		c.Dispatch(func() {
			c.ServiceStop()
		})
	})
	return c
}

func newIdleCompactionTestController(t *testing.T) (*Controller, chan int) {
	t.Helper()
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	c := newBareTestController(t, t.TempDir())
	compacted := make(chan int, 8)
	c.idleCompaction.claudeAfter = 25 * time.Millisecond
	c.idleCompaction.codexAfter = 25 * time.Millisecond
	c.idleCompaction.compactFn = func(threadID int) bool {
		compacted <- threadID
		return true
	}
	return c, compacted
}

func TestIdleCompactionTriggersForLargeIdleClaudeAndCodexThreads(t *testing.T) {
	c, compacted := newIdleCompactionTestController(t)
	now := time.Now()
	c.SetThreads([]model.Thread{
		{ID: 1, Agent: agentmeta.Claude, ServerID: "claude-1", Busy: true, Tokens: 210_000},
		{ID: 2, Agent: agentmeta.Codex, ServerID: "codex-1", Busy: true, Tokens: 250_000},
		{ID: 3, Agent: agentmeta.Claude, ServerID: "claude-small", Busy: true, Tokens: 150_000},
		{ID: 4, Agent: agentmeta.Pi, ServerID: "pi-1", Busy: true, Tokens: 300_000},
	})

	for _, id := range []int{1, 2, 3, 4} {
		threadID := id
		c.Dispatch(func() {
			c.Update(threadID, func(th *model.Thread) {
				th.Busy = false
				th.CompletedAtMs = now.UnixMilli()
			})
		})
	}

	got := map[int]bool{}
	for range 2 {
		select {
		case id := <-compacted:
			got[id] = true
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for idle compactions; got %v", got)
		}
	}
	if !got[1] || !got[2] {
		t.Fatalf("expected threads 1 and 2 to compact, got %v", got)
	}
	select {
	case extra := <-compacted:
		t.Fatalf("unexpected compaction for thread %d", extra)
	case <-time.After(80 * time.Millisecond):
	}
}

func TestIdleCompactionGuardsSkipLateNearLimitApprovalAndActiveWork(t *testing.T) {
	c, compacted := newIdleCompactionTestController(t)
	now := time.Now()
	c.idleCompaction.nowFn = func() time.Time { return now }

	// 1. Sleep skew (> 1 min late)
	lateThread := model.Thread{ID: 10, Agent: agentmeta.Claude, ServerID: "s10", Tokens: 250_000}
	c.SetThreads([]model.Thread{lateThread})
	c.fireIdleCompaction(10, now.Add(-2*time.Minute), 25*time.Millisecond, now.Add(-3*time.Minute), false)
	select {
	case id := <-compacted:
		t.Fatalf("late timer should not compact thread %d", id)
	default:
	}

	// 2. Pending approval
	c.SetApprovals([]interaction.Request{{ThreadID: "s10"}})
	c.fireIdleCompaction(10, now, 25*time.Millisecond, now.Add(-25*time.Millisecond), false)
	select {
	case id := <-compacted:
		t.Fatalf("pending approval should block compaction for thread %d", id)
	default:
	}
	c.SetApprovals(nil)

	// 3. Claude quota >= 90%
	c.phoneQuota.windows = map[string][]quota.Window{
		agentmeta.For(agentmeta.Claude).UsageID: {{Name: "5 hours", Used: 92}},
	}
	c.fireIdleCompaction(10, now, 25*time.Millisecond, now.Add(-25*time.Millisecond), false)
	select {
	case id := <-compacted:
		t.Fatalf("near-limit claude quota should block compaction for thread %d", id)
	default:
	}
	c.phoneQuota.windows = nil

	// 4. Codex quota >= 90%
	codexThread := model.Thread{ID: 11, Agent: agentmeta.Codex, ServerID: "s11", Tokens: 250_000}
	c.SetThreads([]model.Thread{lateThread, codexThread})
	c.QuotaLimits.RateLimits = &account.QuotaSnapshot{Primary: &account.QuotaWindow{UsedPercent: 95}}
	c.fireIdleCompaction(11, now, 25*time.Millisecond, now.Add(-25*time.Millisecond), false)
	select {
	case id := <-compacted:
		t.Fatalf("near-limit codex quota should block compaction for thread %d", id)
	default:
	}
	c.QuotaLimits.RateLimits = nil

	// 5. Cleared guards allow compaction
	c.fireIdleCompaction(11, now, 25*time.Millisecond, now.Add(-25*time.Millisecond), false)
	select {
	case id := <-compacted:
		if id != 11 {
			t.Fatalf("compacted thread %d, want 11", id)
		}
	default:
		t.Fatal("expected thread 11 to compact once guards cleared")
	}
}

func TestIdleCompactionRetriesOnceOnFailureWithinCacheLife(t *testing.T) {
	c, compacted := newIdleCompactionTestController(t)
	c.idleCompaction.claudeAfter = 54 * time.Minute
	base := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	now := base
	c.idleCompaction.nowFn = func() time.Time { return now }

	c.SetThreads([]model.Thread{{ID: 20, Agent: agentmeta.Claude, ServerID: "c20", Tokens: 250_000}})
	due := base.Add(54 * time.Minute)
	now = due

	// Initial attempt runs and records attempt state.
	c.fireIdleCompaction(20, due, 54*time.Minute, base, false)
	select {
	case id := <-compacted:
		if id != 20 {
			t.Fatalf("initial compact thread = %d, want 20", id)
		}
	default:
		t.Fatal("expected initial compaction")
	}

	// Simulate compaction turn running and failing 2 minutes later (still within 60m cache life).
	c.Update(20, func(th *model.Thread) { th.Busy = true })
	now = due.Add(2 * time.Minute)
	c.Update(20, func(th *model.Thread) {
		th.Busy = false
		th.Status = "API error"
		th.CompletedAtMs = now.UnixMilli()
	})

	select {
	case id := <-compacted:
		if id != 20 {
			t.Fatalf("retry compact thread = %d, want 20", id)
		}
	default:
		t.Fatal("expected single retry after failed idle compaction")
	}

	// A second failure must not trigger another retry.
	c.Update(20, func(th *model.Thread) { th.Busy = true; th.Status = "" })
	now = now.Add(time.Minute)
	c.Update(20, func(th *model.Thread) {
		th.Busy = false
		th.Status = "API error again"
		th.CompletedAtMs = now.UnixMilli()
	})
	select {
	case id := <-compacted:
		t.Fatalf("unexpected second retry for thread %d", id)
	default:
	}
}

func TestIdleCompactionStaleTimerDoesNotCancelNewerTimerOrFire(t *testing.T) {
	c, compacted := newIdleCompactionTestController(t)
	now := time.Now()
	c.idleCompaction.nowFn = func() time.Time { return now }
	c.idleCompaction.claudeAfter = 10 * time.Millisecond

	// Queue dispatches manually so we can interleave a stale timer callback
	// after a newer turn has already replaced the timer entry.
	var mu sync.Mutex
	var queued []func()
	c.Run = func(fn func()) {
		mu.Lock()
		queued = append(queued, fn)
		mu.Unlock()
	}
	drain := func() {
		for {
			mu.Lock()
			if len(queued) == 0 {
				mu.Unlock()
				return
			}
			fn := queued[0]
			queued = queued[1:]
			mu.Unlock()
			fn()
		}
	}

	c.SetThreads([]model.Thread{
		{ID: 30, Agent: agentmeta.Claude, ServerID: "c30", Busy: true, Tokens: 250_000},
	})
	// Turn 1 ends -> arms timer 1 (10ms).
	c.Update(30, func(th *model.Thread) {
		th.Busy = false
		th.CompletedAtMs = now.UnixMilli()
	})
	// Wait for timer 1's AfterFunc to enqueue its Dispatch callback, without running it yet.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(queued)
		mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	if len(queued) == 0 {
		mu.Unlock()
		t.Fatal("timed out waiting for first timer callback to enqueue")
	}
	mu.Unlock()

	// Before timer 1's dispatched callback runs, turn 2 starts and ends,
	// replacing timers[30] with timer 2 (long wait so it won't fire yet).
	c.idleCompaction.claudeAfter = time.Hour
	c.Update(30, func(th *model.Thread) { th.Busy = true })
	c.Update(30, func(th *model.Thread) {
		th.Busy = false
		th.CompletedAtMs = now.UnixMilli()
	})
	newer := c.idleCompaction.timers[30]
	if newer == nil {
		t.Fatal("expected newer timer to be armed")
	}

	// Now drain timer 1's stale callback: it must NOT delete newer or fire compaction!
	drain()
	if c.idleCompaction.timers[30] != newer {
		t.Fatal("stale timer callback deleted or overwrote newer timer")
	}
	select {
	case id := <-compacted:
		t.Fatalf("stale timer callback unexpectedly compacted thread %d", id)
	default:
	}
}
