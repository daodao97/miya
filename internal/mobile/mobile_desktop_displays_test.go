package mobile

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"

	"miya/internal/desktop/control"
)

func TestPhoneDisplaySize(t *testing.T) {
	for _, tc := range []struct {
		w, h         float32
		wantW, wantH int
	}{
		{0, 0, 0, 0},
		{350, 700, 800, 1600},
		{700, 350, 1600, 800},
		{1080, 1440, 900, 1200},
		{300, 900, 800, 1920},
		{1200, 150, 1920, 800},
	} {
		w, h := phoneDisplaySize(ui.Rect{W: tc.w, H: tc.h})
		if w != tc.wantW || h != tc.wantH {
			t.Fatalf("viewport %.0f × %.0f produced %d × %d", tc.w, tc.h, w, h)
		}
	}
}

func TestDesktopResumeRechecksVirtualDisplayCapability(t *testing.T) {
	m := NewMobileApp()
	p := &MobileDesktopPage{resumePicker: true, PickerTab: 2}
	for _, s := range []control.Session{
		{Pick: true, Displays: true, VirtualDisplay: true},
		{Pick: true, Displays: true},
		{VirtualDisplay: true, Displays: true},
		{Pick: true, VirtualDisplay: true},
	} {
		m.initializeResumedDesktop(p, s, nil, nil, nil)
		if p.canCreateVirtualDisplay() != (s.Pick && s.Displays && s.VirtualDisplay) {
			t.Fatalf("incorrect capability for %+v", s)
		}
	}
}

func TestPreferPhoneDisplayPersistenceAndFloatingStreamOptions(t *testing.T) {
	prefsPath := t.TempDir() + "/desktop-control.json"
	if err := control.WritePreferPhoneDisplay(prefsPath, true); err != nil {
		t.Fatal(err)
	}
	if !control.ReadPrefs(prefsPath).PreferPhoneDisplay {
		t.Fatal("preferPhoneDisplay was not persisted")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := NewMobileApp()
	p := &MobileDesktopPage{
		Ctx:           ctx,
		Cancel:        cancel,
		Active:        true,
		Phase:         "live",
		frameStream:   true,
		streamOptions: true,
		View:          ui.Rect{W: 390, H: 844},
		Zoom:          1,
		frameScale:    3,
	}
	m.DesktopPage = p
	fullOpts := p.streamFrameOptions()
	if fullOpts.MaxEdge < 1920 || fullOpts.DataSaver {
		t.Fatalf("unexpected full-screen stream options: %+v", fullOpts)
	}
	p.Floating = true
	pipOpts := p.streamFrameOptions()
	if pipOpts.MaxEdge != 640 || !pipOpts.DataSaver || pipOpts.HideCursor {
		t.Fatalf("unexpected floating PiP stream options: %+v", pipOpts)
	}

	// Verify automatic stream upgrade re-arm after 6 consecutive healthy HTTP polls.
	p.Floating = false
	p.streamState.failures = desktopStreamRetries + 1
	if p.canStartDesktopStream() {
		t.Fatal("exhausted stream state should not immediately start stream")
	}
	for range 6 {
		m.finishDesktopPoll(p, [32]byte{1}, nil, false, nil, 0)
	}
	if p.streamState.failures != desktopStreamRetries || p.streamRetryAt.IsZero() {
		t.Fatalf("6 consecutive healthy polls did not re-arm stream upgrade probe: %+v retryAt=%v", p.streamState, p.streamRetryAt)
	}
}
