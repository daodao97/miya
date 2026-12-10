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
