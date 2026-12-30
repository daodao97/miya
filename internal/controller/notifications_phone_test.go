package controller

import (
	"strings"
	"testing"
	"time"

	"miya/internal/chat/model"
	"miya/internal/notification"
)

func TestPhoneOriginatedNoticeLifecycleWithDesktopPresence(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	device := "0123456789abcdef0123456789abcdef"
	h := notification.NewQueueHub(t.TempDir(), notification.Registration{
		ID:      device,
		Token:   strings.Repeat("a", 64),
		Updated: time.Now(),
	})
	h.NoteDesktopPresence(time.Now().Add(time.Minute))

	c := &Controller{Push: h}
	threads := []model.Thread{{ID: 5, ServerID: "s-5", Agent: model.AgentCodex, Busy: true, Title: "Ship fix"}}
	c.SetThreads = func(next []model.Thread) { threads = next }
	c.Threads = func() []model.Thread { return threads }
	c.InstallNotifications()

	// Waiting approval on a phone-originated thread bypasses desktop presence
	// and keeps the phone-originated mark active for the completion that follows.
	c.notePhoneOriginatedThread(5)
	c.deliverNotice(notification.Notice{ID: "wait-5", Thread: "5", Title: "Miya · Confirmation needed", Body: "Allow?"}, "waiting")
	if got, ok := h.NextDelivery(); !ok || got.Payload.Silent || got.Payload.ID != "wait-5" {
		t.Fatalf("waiting push on phone-originated thread = (%+v, %v), want alert", got, ok)
	}
	if !c.isPhoneOriginatedThread(5) {
		t.Fatal("waiting notice prematurely cleared phone-originated marker")
	}

	// Completion on the same thread delivers alert and consumes the marker.
	c.SetThreads([]model.Thread{{ID: 5, ServerID: "s-5", Agent: model.AgentCodex, Busy: false, CompletedAtMs: 1000, Title: "Ship fix"}})
	if got, ok := h.NextDelivery(); !ok || got.Payload.Silent || got.Payload.ID != "miya-5-1000" {
		t.Fatalf("completion push on phone-originated thread = (%+v, %v), want alert", got, ok)
	}
	if c.isPhoneOriginatedThread(5) {
		t.Fatal("completion did not clear phone-originated marker")
	}

	// A subsequent turn not initiated by phone stays suppressed while desktop is present.
	c.SetThreads([]model.Thread{{ID: 5, ServerID: "s-5", Agent: model.AgentCodex, Busy: true, Title: "Ship fix"}})
	c.SetThreads([]model.Thread{{ID: 5, ServerID: "s-5", Agent: model.AgentCodex, Busy: false, CompletedAtMs: 2000, Title: "Ship fix"}})
	if got := h.State(device); len(got.Unread) != 1 || got.Unread[0].NoticeID != "miya-5-1000" {
		t.Fatalf("desktop-originated completion unexpectedly updated phone unread: %+v", got.Unread)
	}

	// Manual stop clears the marker too.
	c.notePhoneOriginatedThread(5)
	c.SetThreads([]model.Thread{{ID: 5, ServerID: "s-5", Agent: model.AgentCodex, Busy: true, Title: "Ship fix"}})
	c.SetThreads([]model.Thread{{ID: 5, ServerID: "s-5", Agent: model.AgentCodex, Busy: false, CompletedAtMs: 3000, Status: model.StatusStopped}})
	if c.isPhoneOriginatedThread(5) {
		t.Fatal("manual stop did not clear phone-originated marker")
	}
}
