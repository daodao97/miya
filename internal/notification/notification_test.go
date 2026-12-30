package notification

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"miya/internal/appdir"
	"miya/internal/chat/model"
)

func TestCompletionNoticeTransitions(t *testing.T) {
	old := model.Thread{ID: 7, Busy: true}
	next := model.Thread{ID: 7, CompletedAtMs: 42, Title: "完成工作"}
	n, ok := Completion(old, next)
	if !ok || n.Thread != "7" || n.Body != "Task: "+next.Title {
		t.Fatalf("missing completion: %+v", n)
	}
	next.Busy = true
	if _, ok := Completion(old, next); ok {
		t.Fatal("notified while running")
	}
	next.Busy = false
	next.Status = "Stopped"
	if _, ok := Completion(old, next); ok {
		t.Fatal("notified manual stop")
	}
	next.Status = ""
	old.Busy = false
	if _, ok := Completion(old, next); ok {
		t.Fatal("notified restored history")
	}
}
func TestPushRegistrationRejectsInvalidInput(t *testing.T) {
	h := &Hub{devices: map[string]Registration{}}
	for _, r := range []Registration{{}, {ID: "not-a-device"}, {ID: "01234567890123456789012345678901", Token: "invalid"}} {
		if h.Register(r) == nil {
			t.Fatal("accepted malformed registration")
		}
	}
	if len(h.devices) != 0 {
		t.Fatal("invalid registration changed devices")
	}
}
func TestDesktopPresenceSuppressesPhone(t *testing.T) {
	h := &Hub{devices: map[string]Registration{"phone": {}}, queue: make(chan pushDelivery, 1)}
	h.desktopUntil = time.Now().Add(time.Minute)
	h.Publish(Notice{ID: "notice"})
	if len(h.queue) != 0 {
		t.Fatal("phone notified while desktop present")
	}
	h.desktopUntil = time.Time{}
	h.devices["phone"] = Registration{Updated: time.Now()}
	h.Publish(Notice{ID: "notice"})
	if len(h.queue) != 1 {
		t.Fatal("away desktop suppressed phone")
	}
}

func TestPhoneOriginatedNoticeBypassesDesktopPresenceAndLearnedSilence(t *testing.T) {
	now := time.Date(2026, 6, 1, 14, 0, 0, 0, time.Local)
	h := &Hub{
		devices: map[string]Registration{"phone": {ID: "phone", Token: strings.Repeat("a", 64), Updated: time.Now()}},
		queue:   make(chan pushDelivery, 4),
		clock:   func() time.Time { return now },
		policy: policy{
			Categories: map[string]*categoryState{
				"completion:/work/app": {Silent: true},
			},
		},
	}
	h.desktopUntil = time.Now().Add(time.Minute)

	// Desktop-originated notice is suppressed while desktop is present.
	h.Publish(Notice{ID: "desktop-1", Thread: "1", Title: "Done", Body: "ok", Category: "completion:/work/app"})
	if len(h.queue) != 0 {
		t.Fatal("desktop-originated notice was not suppressed by desktop presence")
	}

	// Phone-originated notice bypasses desktop presence and learned category
	// silence so the phone receives an alert banner/vibration.
	h.Publish(Notice{ID: "phone-1", Thread: "1", Title: "Done", Body: "ok", Category: "completion:/work/app", PhoneOriginated: true})
	if len(h.queue) != 1 {
		t.Fatalf("phone-originated notice was suppressed: queue=%d", len(h.queue))
	}
	d := <-h.queue
	if d.BadgeOnly {
		t.Fatal("phone-originated notice was downgraded to badge-only by learned silence")
	}

	// Explicit quiet hours still take precedence over phone-originated notices.
	h.policy.Quiet = QuietHours{Enabled: true, Start: "13:00", End: "15:00"}
	h.Publish(Notice{ID: "phone-2", Thread: "2", Title: "Done", Body: "ok", Category: "completion:/work/app", PhoneOriginated: true})
	if len(h.queue) != 1 {
		t.Fatalf("quiet-hours phone-originated notice did not enqueue badge update: queue=%d", len(h.queue))
	}
	d = <-h.queue
	if !d.BadgeOnly {
		t.Fatal("phone-originated notice violated quiet hours")
	}
}

// Adapters store Status untranslated. A stopped turn must stay silent in
// every interface language, and must not get a completion body.
func TestStoppedTurnIsSilentRegardlessOfLocale(t *testing.T) {
	old := model.Thread{ID: 7, Busy: true}
	next := model.Thread{ID: 7, CompletedAtMs: 42, Status: model.StatusStopped}
	if _, ok := Completion(old, next); ok {
		t.Fatal("notified manual stop")
	}
	UpdateCompletionBody(old, &next)
	if next.CompletionNoticeBody != "" {
		t.Fatalf("stopped turn got a completion body: %q", next.CompletionNoticeBody)
	}
}

func TestPushStorageUsesPrivatePermissionsAndExpiresAfter90Days(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	h := &Hub{
		storageDir: appdir.Dir(),
		devices:    map[string]Registration{},
		unread:     map[string]*deviceUnread{},
		queue:      make(chan pushDelivery, 8),
	}
	devID := "0123456789abcdef0123456789abcdef"
	token := strings.Repeat("a", 64)
	if err := h.Register(Registration{ID: devID, Token: token}); err != nil {
		t.Fatal(err)
	}
	h.Publish(Notice{ID: "n1", Thread: "1", Category: "completion:/tmp/p", Topic: "p"})

	for _, name := range []string{"push-devices.json", "push-unread.json", "push-policy.json"} {
		info, err := os.Stat(filepath.Join(appdir.Dir(), name))
		if err != nil {
			t.Fatalf("missing %s: %v", name, err)
		}
		if info.Mode().Perm() != 0600 {
			t.Errorf("%s permissions = %o, want 0600", name, info.Mode().Perm())
		}
	}
	if len(h.queue) != 1 {
		t.Fatalf("active registration did not enqueue delivery: %d", len(h.queue))
	}
	<-h.queue

	// Registrations inactive for >90 days are skipped.
	r := h.devices[devID]
	r.Updated = time.Now().Add(-91 * 24 * time.Hour)
	h.devices[devID] = r
	h.Publish(Notice{ID: "n2", Thread: "2", Category: "completion:/tmp/p", Topic: "p"})
	if len(h.queue) != 0 {
		t.Fatalf("expired (>90d) registration still received delivery: %d", len(h.queue))
	}
}
