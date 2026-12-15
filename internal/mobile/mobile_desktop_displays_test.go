package mobile

import (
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
