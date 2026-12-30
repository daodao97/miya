package mobile

import (
	"testing"
	"time"

	"miya/internal/chat/model"
	"miya/internal/notification"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
)

func TestIOSBackgroundKeepRunningAcquiresAndReleasesOnCompletion(t *testing.T) {
	m := NewMobileApp()
	m.Loaded = true
	m.platformOS = "ios"
	m.Link = "miya://connect?v=1&address=test"
	m.Cancel = func() {}
	m.Open = 7

	acquires, releases := 0, 0
	m.keepRunningFn = func(reason string) func() {
		acquires++
		return func() { releases++ }
	}
	m.localNoticeFn = func(notification.LiveMessage) {}

	// Idle backgrounding must not request a background task.
	m.enterBackground(false)
	if acquires != 0 || releases != 0 {
		t.Fatalf("idle backgrounding changed keepRunning: acquires=%d releases=%d", acquires, releases)
	}
	m.enterForeground()

	// Active busy thread in the open viewer acquires KeepRunning on background.
	now := time.Now().UnixMilli()
	busy := model.Thread{ID: 7, ServerID: "s-7", Agent: model.AgentCodex, Busy: true, Title: "Fix bug"}
	m.ShowThread(busy)
	m.ApplyPhoneState(phoneproto.State{
		Projects: []model.ProjectSnapshot{{Path: "/work/miya", Name: "miya", Threads: []model.Thread{busy}}},
	})
	m.enterBackground(false)
	if acquires != 1 || releases != 0 {
		t.Fatalf("busy backgrounding: acquires=%d releases=%d, want 1/0", acquires, releases)
	}

	// Returning to foreground releases the background task so the next
	// background transition gets a fresh iOS beginBackgroundTask assertion.
	m.enterForeground()
	if acquires != 1 || releases != 1 {
		t.Fatalf("foreground return did not release keepRunning: acquires=%d releases=%d", acquires, releases)
	}

	// Re-entering background acquires a fresh hold, and finishing the turn
	// while backgrounded releases it immediately.
	m.enterBackground(false)
	if acquires != 2 || releases != 1 {
		t.Fatalf("second busy backgrounding: acquires=%d releases=%d, want 2/1", acquires, releases)
	}
	done := model.Thread{
		ID:            7,
		ServerID:      "s-7",
		Agent:         model.AgentCodex,
		Busy:          false,
		HistoryLoaded: true,
		CompletedAtMs: now,
		Title:         "Fix bug",
		Messages:      []model.Message{{ID: 1, Role: "assistant", Content: "All done."}},
	}
	m.ApplyPhoneState(phoneproto.State{
		Projects: []model.ProjectSnapshot{{Path: "/work/miya", Name: "miya", Threads: []model.Thread{done}}},
	})
	m.ReceiveThread(7, phoneproto.ThreadDelta{
		Thread:  done,
		Order:   []int{1},
		Changed: done.Messages,
	})
	if acquires != 2 || releases != 2 {
		t.Fatalf("background completion did not release keepRunning: acquires=%d releases=%d", acquires, releases)
	}
}

func TestIOSBackgroundKeepRunningHoldsForPendingSend(t *testing.T) {
	m := NewMobileApp()
	m.Loaded = true
	m.platformOS = "ios"
	m.Link = "miya://connect?v=1&address=test"
	m.Cancel = func() {}

	acquires, releases := 0, 0
	m.keepRunningFn = func(reason string) func() {
		acquires++
		return func() { releases++ }
	}
	m.localNoticeFn = func(notification.LiveMessage) {}

	m.BeginSend(remote.Request{Op: "send", Text: "hello"}, nil)
	m.enterBackground(false)
	if acquires != 1 || releases != 0 {
		t.Fatalf("pending send in background: acquires=%d releases=%d, want 1/0", acquires, releases)
	}
	m.failPendingSend("offline")
	if acquires != 1 || releases != 1 {
		t.Fatalf("failed send did not release keepRunning: acquires=%d releases=%d", acquires, releases)
	}
}

func TestForegroundCompletionPlaysHapticOnceAndSkipsStaleOrStopped(t *testing.T) {
	m := NewMobileApp()
	m.Loaded = true
	m.platformOS = "ios"
	m.Open = 11

	var haptics []bool
	m.completionHaptic = func(failed bool) { haptics = append(haptics, failed) }

	now := time.Now().UnixMilli()
	busy := model.Thread{ID: 11, ServerID: "s-11", Agent: model.AgentCodex, Busy: true}
	m.ShowThread(busy)
	m.ApplyPhoneState(phoneproto.State{
		Projects: []model.ProjectSnapshot{{Path: "/work/miya", Name: "miya", Threads: []model.Thread{busy}}},
	})

	// Both ApplyPhoneState and ReceiveThread reporting the same completion
	// must only vibrate once.
	done := model.Thread{
		ID:            11,
		ServerID:      "s-11",
		Agent:         model.AgentCodex,
		Busy:          false,
		HistoryLoaded: true,
		CompletedAtMs: now,
		Messages:      []model.Message{{ID: 1, Role: "assistant", Content: "Done"}},
	}
	m.ApplyPhoneState(phoneproto.State{
		Projects: []model.ProjectSnapshot{{Path: "/work/miya", Name: "miya", Threads: []model.Thread{done}}},
	})
	m.ReceiveThread(11, phoneproto.ThreadDelta{Thread: done, Order: []int{1}, Changed: done.Messages})
	if len(haptics) != 1 || haptics[0] != false {
		t.Fatalf("haptics after success completion = %v, want [false]", haptics)
	}

	// Failed completion plays error haptic.
	m.ApplyPhoneState(phoneproto.State{
		Projects: []model.ProjectSnapshot{{Path: "/work/miya", Name: "miya", Threads: []model.Thread{busy}}},
	})
	failed := done
	failed.CompletedAtMs = now + 100
	failed.Status = "rate limited"
	m.ReceiveThread(11, phoneproto.ThreadDelta{Thread: failed, Order: []int{1}, Changed: failed.Messages})
	if len(haptics) != 2 || haptics[1] != true {
		t.Fatalf("haptics after failed completion = %v, want [false true]", haptics)
	}

	// Manual stop does not vibrate.
	m.ApplyPhoneState(phoneproto.State{
		Projects: []model.ProjectSnapshot{{Path: "/work/miya", Name: "miya", Threads: []model.Thread{busy}}},
	})
	stopped := done
	stopped.CompletedAtMs = now + 200
	stopped.Status = model.StatusStopped
	m.ReceiveThread(11, phoneproto.ThreadDelta{Thread: stopped, Order: []int{1}, Changed: stopped.Messages})
	if len(haptics) != 2 {
		t.Fatalf("manual stop unexpectedly triggered haptic: %v", haptics)
	}

	// Stale completion caught up after long suspension does not vibrate.
	m.ApplyPhoneState(phoneproto.State{
		Projects: []model.ProjectSnapshot{{Path: "/work/miya", Name: "miya", Threads: []model.Thread{busy}}},
	})
	stale := done
	stale.CompletedAtMs = time.Now().Add(-2 * time.Minute).UnixMilli()
	m.ReceiveThread(11, phoneproto.ThreadDelta{Thread: stale, Order: []int{1}, Changed: stale.Messages})
	if len(haptics) != 2 {
		t.Fatalf("stale completion unexpectedly triggered haptic: %v", haptics)
	}
}

func TestBackgroundCompletionLocalNoticeFallbackAndDeduplication(t *testing.T) {
	m := NewMobileApp()
	m.Loaded = true
	m.platformOS = "ios"
	m.Link = "miya://connect?v=1&address=test"
	m.Cancel = func() {}
	m.Open = 21
	m.keepRunningFn = func(string) func() { return func() {} }

	var notices []notification.LiveMessage
	m.localNoticeFn = func(n notification.LiveMessage) { notices = append(notices, n) }

	now := time.Now().UnixMilli()
	busy := model.Thread{ID: 21, ServerID: "s-21", Agent: model.AgentCodex, Busy: true, Title: "Build app"}
	m.ShowThread(busy)
	m.ApplyPhoneState(phoneproto.State{
		Projects: []model.ProjectSnapshot{{Path: "/work/miya", Name: "miya", Threads: []model.Thread{busy}}},
	})
	m.enterBackground(false)

	// In background, even the open conversation is not on screen, so
	// ShouldPresentNotification must allow notifications for it.
	if !m.ShouldPresentNotification(map[string]string{"thread": "21", "serverId": "s-21", "agent": model.AgentCodex}) {
		t.Fatal("ShouldPresentNotification suppressed background notification for open thread")
	}

	// Without configured APNs (pushToken == ""), local completion notice fires once.
	done := model.Thread{
		ID:            21,
		ServerID:      "s-21",
		Agent:         model.AgentCodex,
		Busy:          false,
		HistoryLoaded: true,
		CompletedAtMs: now,
		Title:         "Build app",
		Messages:      []model.Message{{ID: 1, Role: "assistant", Content: "Build succeeded."}},
	}
	m.ReceiveThread(21, phoneproto.ThreadDelta{Thread: done, Order: []int{1}, Changed: done.Messages})
	m.ApplyPhoneState(phoneproto.State{
		Projects: []model.ProjectSnapshot{{Path: "/work/miya", Name: "miya", Threads: []model.Thread{done}}},
	})
	if len(notices) != 1 {
		t.Fatalf("local notices = %d, want 1 (%+v)", len(notices), notices)
	}
	if notices[0].Data["thread"] != "21" || notices[0].Data["serverId"] != "s-21" {
		t.Fatalf("unexpected local notice routing data: %+v", notices[0].Data)
	}

	// When APNs is active and error-free, do not post a duplicate local notice.
	m.pushToken = "deadbeef"
	m.pushError = ""
	m.ApplyPhoneState(phoneproto.State{
		Projects: []model.ProjectSnapshot{{Path: "/work/miya", Name: "miya", Threads: []model.Thread{busy}}},
	})
	done2 := done
	done2.CompletedAtMs = now + 100
	m.ReceiveThread(21, phoneproto.ThreadDelta{Thread: done2, Order: []int{1}, Changed: done2.Messages})
	if len(notices) != 1 {
		t.Fatalf("posted duplicate local notice despite active APNs: %d", len(notices))
	}

	// When APNs reports a desktop configuration error, local fallback fires again.
	m.pushError = "Phone registered. Check APNs on the desktop"
	m.ApplyPhoneState(phoneproto.State{
		Projects: []model.ProjectSnapshot{{Path: "/work/miya", Name: "miya", Threads: []model.Thread{busy}}},
	})
	done3 := done
	done3.CompletedAtMs = now + 200
	m.ReceiveThread(21, phoneproto.ThreadDelta{Thread: done3, Order: []int{1}, Changed: done3.Messages})
	if len(notices) != 2 {
		t.Fatalf("expected local notice fallback when APNs has desktop error, got %d", len(notices))
	}

	// When user disabled notifications, never post local notices.
	m.PushDisabled = true
	m.ApplyPhoneState(phoneproto.State{
		Projects: []model.ProjectSnapshot{{Path: "/work/miya", Name: "miya", Threads: []model.Thread{busy}}},
	})
	done4 := done
	done4.CompletedAtMs = now + 300
	m.ReceiveThread(21, phoneproto.ThreadDelta{Thread: done4, Order: []int{1}, Changed: done4.Messages})
	if len(notices) != 2 {
		t.Fatalf("posted local notice while PushDisabled=true: %d", len(notices))
	}
}
