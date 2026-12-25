package delegation

import (
	"strings"
	"testing"
	"time"
)

func TestFollowUpPresetsLinkageIdempotencyAndPersistence(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	current := time.Date(2026, 11, 15, 20, 15, 0, 0, loc)
	dir := t.TempDir()
	m, err := Open(NewStore(dir), Options{Now: func() time.Time { return current }})
	if err != nil {
		t.Fatal(err)
	}

	task := create(t, m, input("first"))
	observe(t, m, Event{TaskID: task.ID, State: Completed, Result: Result{Text: "Done"}})

	// Verify all three presets against controllable clock.
	at30m, err := FollowUpPresetTime(current, FollowUpPreset30Min)
	if err != nil || !at30m.Equal(current.Add(30*time.Minute)) {
		t.Fatalf("30m preset mismatch: %v %v", at30m, err)
	}
	at2h, err := FollowUpPresetTime(current, FollowUpPreset2Hours)
	if err != nil || !at2h.Equal(current.Add(2*time.Hour)) {
		t.Fatalf("2h preset mismatch: %v %v", at2h, err)
	}
	atMorning, err := FollowUpPresetTime(current, FollowUpPresetTomorrowMorning)
	wantMorning := time.Date(2026, 11, 16, 9, 0, 0, 0, loc)
	if err != nil || !atMorning.Equal(wantMorning) {
		t.Fatalf("tomorrow_morning preset mismatch: got %v want %v err=%v", atMorning, wantMorning, err)
	}

	// Schedule follow-up linked to task using preset.
	d, err := m.ScheduleFollowUpItem(FollowUpRequest{
		Notify: task.From,
		Call:   "ui-recheck:req-1",
		Preset: FollowUpPreset30Min,
		Note:   "Verify rollout metrics",
		TaskID: task.ID,
	})
	if err != nil {
		t.Fatalf("schedule failed: %v", err)
	}
	if d.FollowUpTaskID != task.ID || !d.FollowUpAt.Equal(current.Add(30*time.Minute).UTC()) {
		t.Fatalf("unexpected delivery: %+v", d)
	}

	// Retrying the same request key after clock moves slightly stays idempotent.
	current = current.Add(5 * time.Second)
	again, err := m.ScheduleFollowUpItem(FollowUpRequest{
		Notify: task.From,
		Call:   "ui-recheck:req-1",
		Preset: FollowUpPreset30Min,
		Note:   "Verify rollout metrics",
		TaskID: task.ID,
	})
	if err != nil || again.ID != d.ID || !again.FollowUpAt.Equal(d.FollowUpAt) || len(m.FollowUps()) != 1 {
		t.Fatalf("preset retry was not idempotent: %+v vs %+v (count=%d) err=%v", again, d, len(m.FollowUps()), err)
	}

	// NotificationText carries original task linkage back to original matter.
	text := m.NotificationText(d)
	if !strings.Contains(text, task.ID) || !strings.Contains(text, "Verify rollout metrics") {
		t.Fatalf("notification text missing task linkage: %q", text)
	}

	// Pause delegation receiving on receiver: follow-up must still respect schedule
	// and never mutate pause config.
	if err := m.Pause(task.From, true); err != nil {
		t.Fatal(err)
	}
	if claimed, err := m.ClaimDelivery(task.From); err != nil || claimed.ID != "" {
		t.Fatalf("follow-up fired before due time: %+v %v", claimed, err)
	}

	// Persistence across restart.
	reloaded, err := Open(NewStore(dir), Options{Now: func() time.Time { return current }})
	if err != nil {
		t.Fatal(err)
	}
	fus := reloaded.FollowUps()
	if len(fus) != 1 || fus[0].ID != d.ID || fus[0].FollowUpTaskID != task.ID || !reloaded.Paused(task.From) {
		t.Fatalf("follow-up or pause state lost on restart: %+v paused=%v", fus, reloaded.Paused(task.From))
	}

	// Cancel persists across restart and prevents claiming even after due time.
	if err := reloaded.CancelFollowUps(task.From, d.ID); err != nil {
		t.Fatal(err)
	}
	current = current.Add(time.Hour)
	if claimed, err := reloaded.ClaimDelivery(task.From); err != nil || claimed.ID != "" {
		t.Fatalf("cancelled follow-up fired: %+v %v", claimed, err)
	}
	reloaded2, err := Open(NewStore(dir), Options{Now: func() time.Time { return current }})
	if err != nil || len(reloaded2.FollowUps()) != 0 {
		t.Fatalf("cancelled follow-up reappeared: %+v err=%v", reloaded2.FollowUps(), err)
	}
}
