package mobile

import (
	"testing"

	"miya/internal/notification"
)

func TestDesiredBadgeAndApplyNotificationsSync(t *testing.T) {
	m := NewMobileApp()
	if got := m.DesiredBadge(); got != 0 {
		t.Fatalf("initial DesiredBadge() = %d, want 0", got)
	}

	m.ApplyNotifications(notification.PhoneState{
		Revision: 2,
		Unread: []notification.Unread{
			{Key: "t1", Version: 1},
			{Key: "t2", Version: 2},
		},
	})
	if got := m.DesiredBadge(); got != 2 {
		t.Fatalf("after 2 unread DesiredBadge() = %d, want 2", got)
	}

	m.ApplyNotifications(notification.PhoneState{
		Revision: 3,
		Unread:   []notification.Unread{},
	})
	if got := m.DesiredBadge(); got != 0 {
		t.Fatalf("after clearing unread DesiredBadge() = %d, want 0", got)
	}
	if m.BadgeRevision != 3 {
		t.Fatalf("BadgeRevision = %d, want 3", m.BadgeRevision)
	}

	m.PushDisabled = true
	if got := m.DesiredBadge(); got != 0 {
		t.Fatalf("when PushDisabled DesiredBadge() = %d, want 0", got)
	}
}

func TestActivationRepairsBadgeEvenAfterBackgroundSync(t *testing.T) {
	m := NewMobileApp()
	icon, writes := 0, 0
	m.setBadgeCount = func(n int) { icon = n; writes++ }
	m.ApplyNotifications(notification.PhoneState{Revision: 1, Unread: make([]notification.Unread, 13)})
	m.enterBackground(false)
	empty := notification.PhoneState{Revision: 2, Unread: []notification.Unread{}}
	m.ApplyNotifications(empty)
	icon = 13 // A delayed APNs delivery after the last desktop snapshot.
	m.enterForeground()
	m.activateNotifications()
	if icon != 0 {
		t.Fatalf("activation left badge at %d", icon)
	}
	before := writes
	m.ApplyNotifications(empty)
	if writes != before {
		t.Fatal("an unchanged foreground snapshot rewrote the badge")
	}

	m.ApplyNotifications(notification.PhoneState{Revision: 3, Unread: make([]notification.Unread, 2)})
	icon = 0
	m.activateNotifications() // Inactive -> active, without entering background.
	if icon != 2 {
		t.Fatalf("activation lost real unread notifications, badge = %d", icon)
	}
}
