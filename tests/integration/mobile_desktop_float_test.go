package integration

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestDesktopPageFloatsKeepsLeaseAndRestores(t *testing.T) {
	m := testMobileApp()
	p := liveTestDesktopPage(t, m)
	p.Phase, p.Trackpad, p.Status = "live", true, "Connected · Full desktop"
	m.Router().Push("/desktop")
	tt := ui.NewTester(m.ViewRoot, 390, 750)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("Show as floating window"); err != nil {
		t.Fatal(err)
	}
	for range 30 {
		tt.Frame()
	}
	if m.Router().Path() == "/desktop" || m.DesktopPage != p || !p.Floating || p.Phase != "live" {
		t.Fatal("minimizing should leave the page and keep the session", m.Router().Path(), p.Phase)
	}
	if _, ok := tt.Find("Remote desktop floating window. Tap to return; drag to move."); !ok {
		t.Fatal("floating window missing")
	}
	saveMobileNativeSnapshot(t, tt, "desktop-floating")
	if err := tt.Click("Remote desktop floating window. Tap to return; drag to move."); err != nil {
		t.Fatal(err)
	}
	for range 30 {
		tt.Frame()
	}
	if m.Router().Path() != "/desktop" || p.Floating || m.DesktopPage != p {
		t.Fatal("tapping the floating window should restore the page", m.Router().Path())
	}
	if _, ok := tt.Find("Remote desktop floating window. Tap to return; drag to move."); ok {
		t.Fatal("floating window should hide on the desktop page")
	}
	m.DesktopMinimize(p)
	for range 30 {
		tt.Frame()
	}
	if err := tt.Click("End remote desktop"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if m.DesktopPage != nil {
		t.Fatal("closing the floating window should end control")
	}
}

func TestDesktopFloatDragFollowsPointerAcrossFrames(t *testing.T) {
	m := testMobileApp()
	p := liveTestDesktopPage(t, m)
	p.Floating = true
	tt := ui.NewTester(m.ViewRoot, 390, 750)
	tt.UsePointer(ui.PointerTouch, 1)
	tt.Frame()
	label := "Remote desktop floating window. Tap to return; drag to move."
	r, ok := tt.Find(label)
	if !ok {
		t.Fatal("floating window missing")
	}
	x, y := r.X+30, r.Y+30
	tt.Press(ui.Point{X: x, Y: y}, 0)
	for _, distance := range []float32{25, 60, 150, 170, 50, 150} {
		tt.Advance(16 * time.Millisecond)
		tt.MoveTo(ui.Point{X: x - distance, Y: y - 20})
		tt.Frame()
		next, found := tt.Find(label)
		if !found || math.Abs(float64(next.X-(r.X-distance))) > 1 || math.Abs(float64(next.Y-(r.Y-20))) > 1 {
			t.Fatalf("drag at %v did not follow the pointer: initial=%v next=%v", distance, r, next)
		}
	}
	tt.Release(ui.Point{X: x - 150, Y: y - 20})
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame() // Refresh accessibility bounds after the paint-only spring.
	next, _ := tt.Find(label)
	if math.Abs(float64(next.X-12)) > 1 || !p.Floating || len(p.Queue) != 0 {
		t.Fatalf("drag did not snap left safely: %v, floating=%v queue=%v", next, p.Floating, p.Queue)
	}
}

func TestDesktopFloatEndedSessionCloses(t *testing.T) {
	m := testMobileApp()
	p := liveTestDesktopPage(t, m)
	p.Phase = "live"
	m.Router().Push("/desktop")
	m.DesktopMinimize(p)
	m.DesktopFinish(p, "Remote control ended")
	tt := ui.NewTester(m.ViewRoot, 390, 750)
	for range 30 {
		tt.Frame()
	}
	if m.DesktopPage != p {
		t.Fatal("an ended floating session should stay visible until dismissed")
	}
	if err := tt.Click("Control session ended. Tap to close."); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if m.DesktopPage != nil {
		t.Fatal("tapping the ended floating window should dismiss it")
	}
}

func TestDesktopFloatDocksToEdgeAndExpands(t *testing.T) {
	m := testMobileApp()
	p := liveTestDesktopPage(t, m)
	p.Phase, p.Trackpad, p.Status = "live", true, "Connected · Full desktop"
	m.Router().Push("/desktop")
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	setSafeInsets(tt, safeInsets{Top: 47, Bottom: 34})
	tt.UsePointer(ui.PointerTouch, 1)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("Show as floating window"); err != nil {
		t.Fatal(err)
	}
	for range 30 {
		tt.Frame()
	}

	floatLabel := "Remote desktop floating window. Tap to return; drag to move."
	dockLabel := "Remote desktop docked to edge. Tap to expand."

	// Swipe from the right edge further right to dock to the right edge.
	r, ok := tt.Find(floatLabel)
	if !ok {
		t.Fatal("floating window missing")
	}
	tt.FingerDown(ui.Point{X: r.X + 30, Y: r.Y + 30})
	tt.Frame()
	for _, dx := range []float32{24, 52, 76} {
		tt.Advance(16 * time.Millisecond)
		tt.FingerMove(ui.Point{X: r.X + 30 + dx, Y: r.Y + 30})
		tt.Frame()
	}
	tt.FingerUp(ui.Point{X: r.X + 106, Y: r.Y + 30})
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()

	rightDock, ok := tt.Find(dockLabel)
	if !ok || math.Abs(float64(rightDock.X+rightDock.W-390)) > 1 {
		t.Fatalf("right docked handle missing or misaligned: %v", rightDock)
	}
	saveMobileNativeSnapshot(t, tt, "desktop-float-docked-right-light")
	tt.SetDark(true)
	tt.Advance(time.Second)
	tt.Frame()
	saveMobileNativeSnapshot(t, tt, "desktop-float-docked-right-dark")
	tt.SetDark(false)
	tt.Advance(time.Second)
	tt.Frame()

	// Tap the right handle to expand back to the floating window (staying off /desktop).
	if err := tt.Click(dockLabel); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	tt.Frame()
	if m.Router().Path() == "/desktop" || !p.Floating {
		t.Fatalf("expanding from docked edge should keep floating window instead of jumping to /desktop: path=%q floating=%v", m.Router().Path(), p.Floating)
	}
	expanded, ok := tt.Find(floatLabel)
	if !ok {
		t.Fatal("expanded floating window missing after tapping right handle")
	}

	// Move to the left edge, then swipe further left to dock to the left edge.
	tt.FingerDown(ui.Point{X: expanded.X + 40, Y: expanded.Y + 30})
	tt.Frame()
	for _, dx := range []float32{70, 150, 205} {
		tt.Advance(16 * time.Millisecond)
		tt.FingerMove(ui.Point{X: expanded.X + 40 - dx, Y: expanded.Y + 30})
		tt.Frame()
	}
	tt.FingerUp(ui.Point{X: expanded.X + 40 - 205, Y: expanded.Y + 30})
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()

	leftFloat, ok := tt.Find(floatLabel)
	if !ok || math.Abs(float64(leftFloat.X-12)) > 1 {
		t.Fatalf("floating window did not snap to left edge: %v", leftFloat)
	}
	tt.FingerDown(ui.Point{X: leftFloat.X + 80, Y: leftFloat.Y + 30})
	tt.Frame()
	for _, dx := range []float32{25, 55, 80} {
		tt.Advance(16 * time.Millisecond)
		tt.FingerMove(ui.Point{X: leftFloat.X + 80 - dx, Y: leftFloat.Y + 30})
		tt.Frame()
	}
	tt.FingerUp(ui.Point{X: leftFloat.X, Y: leftFloat.Y + 30})
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()

	leftDock, ok := tt.Find(dockLabel)
	if !ok || math.Abs(float64(leftDock.X)) > 1 {
		t.Fatalf("left docked handle missing or misaligned: %v", leftDock)
	}
	saveMobileNativeSnapshot(t, tt, "desktop-float-docked-left-light")
	tt.SetDark(true)
	tt.Advance(time.Second)
	tt.Frame()
	saveMobileNativeSnapshot(t, tt, "desktop-float-docked-left-dark")
	tt.SetDark(false)
	tt.Advance(time.Second)
	tt.Frame()

	// Tap the left handle to expand, then tap the expanded floating window to return to /desktop.
	if err := tt.Click(dockLabel); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	tt.Frame()
	if _, ok := tt.Find(floatLabel); !ok {
		t.Fatal("expanded floating window missing after tapping left handle")
	}
	if err := tt.Click(floatLabel); err != nil {
		t.Fatal(err)
	}
	for range 30 {
		tt.Frame()
	}
	if m.Router().Path() != "/desktop" || p.Floating {
		t.Fatalf("tapping expanded floating window should restore /desktop: path=%q floating=%v", m.Router().Path(), p.Floating)
	}
}
