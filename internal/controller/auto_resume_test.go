package controller

import (
	"path/filepath"
	"testing"
	"time"

	agentmeta "miya/internal/agent/catalog"
	"miya/internal/agent/quota"
	"miya/internal/chat/model"
)

func TestQuotaLimitAutoResumeSchedulesFiresAndCancels(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	c := newBareTestController(t, t.TempDir())
	c.autoResume.journalPath = filepath.Join(t.TempDir(), "active-turns.json")
	c.autoResume.afterResetDelay = 20 * time.Millisecond

	now := time.Now()
	resetSec := now.Add(20 * time.Millisecond).Unix()
	if resetSec <= now.Unix() {
		resetSec = now.Unix() + 1
	}
	c.phoneQuota.windows = map[string][]quota.Window{
		agentmeta.For(agentmeta.Claude).UsageID: {{Name: "5 hours", Used: 100, ResetsAt: resetSec}},
	}
	// Shrink reset delay via fake clock? Better: arm with real timer ~40ms using nowFn slightly before resetSec.
	c.autoResume.nowFn = func() time.Time { return time.Unix(resetSec, 0).Add(-15 * time.Millisecond) }

	resumed := make(chan string, 2)
	c.autoResume.resumeFn = func(threadID int, reason string) bool {
		resumed <- reason
		return true
	}

	c.Dispatch(func() {
		c.SetThreads([]model.Thread{{ID: 1, Agent: agentmeta.Claude, ServerID: "c1", Busy: true}})
		c.Update(1, func(th *model.Thread) {
			th.Busy = false
			th.Status = "You've hit your usage limit"
		})
	})

	// Task badge and keep-awake should both reflect the scheduled auto-resume.
	var taskFound bool
	c.Dispatch(func() {
		th := c.ThreadWithID(1)
		for _, task := range th.Tasks {
			if task.Kind == "auto_resume" && task.ID == autoResumeLimitTaskID {
				taskFound = true
			}
		}
		if !c.ServiceKeepAwake() {
			t.Error("ServiceKeepAwake() = false while auto-resume is due within 30m")
		}
	})
	if !taskFound {
		t.Fatal("expected auto_resume task on thread after quota limit failure")
	}

	select {
	case reason := <-resumed:
		if reason != "usage_limit" {
			t.Fatalf("resume reason = %q, want usage_limit", reason)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for quota auto-resume")
	}

	// Verify cancelling via TaskAction stops a scheduled auto-resume.
	c.autoResume.afterResetDelay = 5 * time.Second
	c.Dispatch(func() {
		c.Update(1, func(th *model.Thread) { th.Busy = true; th.Status = "" })
		c.Update(1, func(th *model.Thread) { th.Busy = false; th.Status = "HTTP 429 rate limit exceeded" })
		if msg := c.TaskAction(1, autoResumeLimitTaskID, "cancel"); msg != "" {
			t.Fatalf("TaskAction cancel returned %q", msg)
		}
		for _, task := range c.ThreadWithID(1).Tasks {
			if task.Kind == "auto_resume" {
				t.Fatalf("auto_resume task still present after cancel: %+v", task)
			}
		}
	})
}

func TestRestartRecoveryJournalAndMaxChain(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	journal := filepath.Join(t.TempDir(), "active-turns.json")

	// Session 1: a turn starts running and the host stops without finishing it.
	c1 := newBareTestController(t, t.TempDir())
	c1.autoResume.journalPath = journal
	c1.Dispatch(func() {
		c1.SetThreads([]model.Thread{{ID: 1, Agent: agentmeta.Claude, ServerID: "srv-1", Title: "Build feature"}})
		c1.Update(1, func(th *model.Thread) { th.Busy = true })
		c1.Closed = true
		c1.ServiceStop()
	})

	// Session 2: host starts up and recovers interrupted turn after restart delay.
	c2 := newBareTestController(t, t.TempDir())
	c2.autoResume.journalPath = journal
	c2.autoResume.afterRestart = 25 * time.Millisecond
	resumed := make(chan string, 2)
	c2.autoResume.resumeFn = func(threadID int, reason string) bool {
		resumed <- reason
		return true
	}
	c2.Dispatch(func() {
		c2.SetThreads([]model.Thread{{ID: 7, Agent: agentmeta.Claude, ServerID: "srv-1", Title: "Build feature"}})
		c2.RestoreInterruptedTurns()
	})
	select {
	case reason := <-resumed:
		if reason != "host_restart" {
			t.Fatalf("restart resume reason = %q, want host_restart", reason)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for restart recovery")
	}

	// Entries at Chain >= autoResumeMaxRestartLoop must not keep looping.
	c3 := newBareTestController(t, t.TempDir())
	c3.autoResume.journalPath = journal
	c3.autoResume.afterRestart = 15 * time.Millisecond
	c3.autoResume.resumeFn = func(threadID int, reason string) bool {
		t.Errorf("unexpected resume for thread %d at max restart chain", threadID)
		return true
	}
	_ = c3.writeActiveTurns([]activeTurnEntry{{
		ServerID:  "srv-loop",
		Agent:     agentmeta.Claude,
		Chain:     autoResumeMaxRestartLoop,
		UpdatedAt: time.Now().UnixMilli(),
	}})
	c3.Dispatch(func() {
		c3.SetThreads([]model.Thread{{ID: 9, Agent: agentmeta.Claude, ServerID: "srv-loop"}})
		c3.RestoreInterruptedTurns()
	})
	time.Sleep(50 * time.Millisecond)
}
