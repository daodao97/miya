package integration

import (
	"context"
	"math"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/desktop"
	"miya/internal/desktop/control/controltest"
)

func TestDesktopCreatePhoneDisplay(t *testing.T) {
	_, wait := unlockUI(t)
	d, token, physical, _ := controltest.Display(t)
	d.SetLeaseWindow(nil)
	var virtual atomic.Pointer[desktop.Display]
	d.Displays = func() ([]desktop.Display, error) {
		if v := virtual.Load(); v != nil {
			return append(physical[:len(physical):len(physical)], *v), nil
		}
		return physical, nil
	}
	d.CreateVirtualDisplay = func(_ context.Context, w, h int) (desktop.Display, func(), error) {
		v := desktop.Display{ID: 17, UUID: "phone", Name: "Phone", Width: w, Height: h}
		if !virtual.CompareAndSwap(nil, &v) {
			t.Error("duplicate native creation")
		}
		return v, func() { virtual.Store(nil) }, nil
	}
	frame := windowJPEG(t)
	d.CaptureDisplay = func(display desktop.Display) ([]byte, error) {
		if display.UUID != "phone" {
			t.Error("captured a physical display")
		}
		return frame, nil
	}
	m := testMobileApp()
	p := liveTestDesktopPage(t, m)
	p.Client, p.Active = controltest.Client(t, d, token), false
	m.DesktopInitialize(p)
	wait(func() bool { return p.Phase == "picker" && !p.Busy })
	m.Router().Push("/desktop")
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	tt.SetExtendIntoSafeArea(true)
	tt.SetInsets(47, 0, 34, 0)
	tt.Frame()
	tt.Advance(time.Second)
	const create = "Create a display for this phone"
	if box, ok := tt.Find(create); !ok || box.H < 52 || box.X < 0 || box.X+box.W > 390 || !tt.HasText("Experimental · Removed at session end") {
		t.Fatalf("display creation is missing or clipped: %+v, %v", box, tt.Texts())
	}
	saveMobileNativeSnapshot(t, tt, "desktop-phone-display-light")
	tt.SetLocale("zh-Hans")
	tt.SetDark(true)
	tt.Advance(time.Second)
	saveMobileNativeSnapshot(t, tt, "desktop-phone-display-dark")
	tt.SetLocale("en")
	tt.SetDark(false)
	tt.Resize(320, 750)
	tt.SetPreferences(ui.Preferences{TextScale: 1.4})
	tt.Advance(time.Second)
	saveMobileNativeSnapshot(t, tt, "desktop-phone-display-narrow")
	view := p.View
	if err := tt.Click(create); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return p.Phase == "live" && p.Image != nil })
	if p.WindowOnly || p.Display.UUID != "phone" || !p.Display.Virtual || math.Abs(float64(p.Display.Width)/float64(p.Display.Height)-float64(view.W/view.H)) > .005 {
		t.Fatalf("wrong display or aspect for %+v: %+v", view, p.Display)
	}
	tt.Advance(time.Second)
	if err := tt.Click("Switch desktop"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return p.Phase == "picker" && !p.Busy })
	tt.Advance(time.Second)
	if tt.HasText(create) || !tt.HasText("Desktop 3 · Phone") {
		t.Fatalf("a created display should be selectable without another create button: %v", tt.Texts())
	}
	d.Revoke(token)
	p.Cancel()
}
