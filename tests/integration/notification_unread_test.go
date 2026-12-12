package integration

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	"miya/internal/controller"
	"miya/internal/notification"
)

func TestMobileUnreadStateIgnoresOldAcknowledgements(t *testing.T) {
	m := testMobileApp()
	m.ApplyNotifications(notification.PhoneState{Revision: 5, Unread: []notification.Unread{{Key: "a", ServerID: "s1", Agent: appmodel.AgentCodex, Version: 5}}})
	m.ApplyNotifications(notification.PhoneState{Revision: 4, Unread: []notification.Unread{}})
	if m.DesiredBadge() != 1 {
		t.Fatal("old acknowledgement erased newer unread state")
	}
	m.ApplyNotifications(notification.PhoneState{Revision: 6, Unread: []notification.Unread{}})
	if m.DesiredBadge() != 0 {
		t.Fatal("acknowledged read did not clear badge")
	}
	m.PushDisabled = true
	m.ApplyNotifications(notification.PhoneState{Revision: 7, Unread: []notification.Unread{{Key: "b", Version: 7}}})
	if m.DesiredBadge() != 0 {
		t.Fatal("disabled notifications kept the icon badge")
	}
}

func TestMobileSettingsUnreadTracksBadgeWhileOpen(t *testing.T) {
	m := testMobileApp()
	m.Router().Push("/settings")
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	tt.Frame()
	for i, count := range []int{0, 13, 0} {
		state := m.State
		state.Notifications = notification.PhoneState{Revision: uint64(i + 1), Unread: make([]notification.Unread, count)}
		m.ApplyPhoneState(state)
		tt.Frame()
		if button, ok := tt.AccessNamed("Mark all as read"); !ok || button.Disabled != (count == 0) {
			t.Fatalf("mark all as read for %d unread: found %v, disabled %v", count, ok, button.Disabled)
		}
		if _, ok := tt.Find(fmt.Sprintf("%d unread conversations", count)); !ok || m.DesiredBadge() != count {
			t.Fatalf("want %d unread, badge %d, settings %v", count, m.DesiredBadge(), tt.Texts())
		}
	}
}

func TestDesktopReadClearsPhoneBadgeForSameCompletion(t *testing.T) {
	t.Setenv("MIYA_DIR", t.TempDir())
	device := "phone"
	h := notification.NewQueueHub(t.TempDir(), notification.Registration{ID: device, Token: "token", Updated: time.Now()})
	thread := model.Thread{ID: 42, ServerID: "session", CompletedAtMs: 200}
	key := appmodel.DesktopUnreadKey(thread)
	c := &controller.Controller{Push: h}
	c.DesktopUnread = map[string]int64{key: 200}
	n, _ := notification.Completion(model.Thread{Busy: true}, thread)
	n.Project, n.Agent, n.ServerID = "/p", model.ThreadAgent(thread), thread.ServerID
	h.Publish(n)
	h.NextDelivery()
	c.MarkDesktopRead(appmodel.DesktopRead{Key: key, Version: 100})
	if len(h.State(device).Unread) != 1 {
		t.Fatal("a stale read cleared a newer badge")
	}
	c.MarkDesktopRead(appmodel.DesktopRead{Key: key, Version: 200})
	if len(h.State(device).Unread) != 0 {
		t.Fatal("reading on desktop left the phone badge unread")
	}
	if n, ok := h.NextDelivery(); !ok || !n.Payload.Silent || n.Payload.Badge == nil || *n.Payload.Badge != 0 {
		t.Fatal("expected a silent badge reset")
	}
}
