package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/desktop/control"
	phoneproxy "miya/internal/phone/proxy"
	"miya/internal/uiruntime"
)

func TestDesktopFloatTouchDoesNotScrollUnderneath(t *testing.T) {
	m := NewMobileApp()
	m.ApplyPalette(false)
	p := &MobileDesktopPage{Phase: "live", Floating: true}
	m.DesktopPage = p
	// TODO(mygo 1.0): a ui.ScrollState is made with ui.NewScrollState() and bound with .TrackScroll(state); read its X(), Y(), MaxX() and MaxY(), and scroll with state.ScrollTo(x, y) (math.MaxFloat32 is the end)
	scroll := ui.NewScrollState()
	clicks := 0
	tt := ui.NewTester(func() {
		ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).TrackScroll(scroll).Children(func() {
			for i := range 80 {
				// TODO(mygo 1.0): this handler changes clicks, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button(fmt.Sprintf("Message %d", i)).Style(s.Height(60)).OnClick(func() {
					clicks++
				})
			}
		})
		m.desktopFloatView()
	}, 390, 750)
	tt.UsePointer(ui.PointerTouch, 1)
	tt.Frame()
	scroll.ScrollTo(0, 500)
	tt.Frame()
	before := scroll.Y()
	label := "Remote desktop floating window. Tap to return; drag to move."
	r, ok := tt.Find(label)
	if !ok || scroll.MaxY() <= before {
		t.Fatal("missing float or scrollable background", r, scroll)
	}
	closeRect, _ := tt.Find("End remote desktop")
	x, y := r.X+30, r.Y+30
	tt.FingerDown(ui.Point{X: x, Y: y})
	tt.Frame()
	// Move the float completely away from the original contact point,
	// then reverse direction while the same contact still owns it.
	for _, d := range []float32{30, 100, 220, 280, 200} {
		tt.Advance(16 * time.Millisecond)
		tt.FingerMove(ui.Point{X: x - 60, Y: y - d})
		tt.Frame()
		got, found := tt.Find(label)
		if !found || math.Abs(float64(got.Y-(r.Y-d))) > 1 {
			t.Fatalf("float lost touch capture at %v: initial=%v got=%v", d, r, got)
		}
		closeNow, _ := tt.Find("End remote desktop")
		if math.Abs(float64((closeNow.X-got.X)-(closeRect.X-r.X))) > 1 ||
			math.Abs(float64((closeNow.Y-got.Y)-(closeRect.Y-r.Y))) > 1 {
			t.Fatal("close button did not move with the float", got, closeNow)
		}
		if scroll.Y() != before || clicks != 0 {
			t.Fatalf("float drag reached messages: scroll %v -> %v, clicks=%v", before, scroll.Y(), clicks)
		}
	}
	tt.FingerUp(ui.Point{X: x - 60, Y: y - 200})
	tt.Frame()
	tt.Advance(time.Second)
	if scroll.Y() != before || clicks != 0 || !p.Floating || len(p.Queue) != 0 {
		t.Fatal("release leaked a scroll, click or remote input", scroll.Y(), clicks, p.Floating, p.Queue)
	}
	// The list outside the float must still accept normal touch scrolling.
	tt.FingerDown(ui.Point{X: 5, Y: 200})
	tt.Frame()
	tt.FingerMove(ui.Point{X: 5, Y: 190}) // past the slop, where a pan starts
	tt.Frame()
	tt.FingerMove(ui.Point{X: 5, Y: 100})
	tt.Frame()
	tt.FingerUp(ui.Point{X: 5, Y: 100})
	tt.Frame()
	if scroll.Y() <= before {
		t.Fatal("float blocked scrolling outside its bounds", before, scroll.Y(), scroll.MaxY(), r)
	}
	tt.Advance(3 * time.Second)
	cancelBefore := scroll.Y()
	r, _ = tt.Find(label)
	tt.FingerDown(ui.Point{X: r.X + 30, Y: r.Y + 30})
	tt.FingerMove(ui.Point{X: r.X + 60, Y: r.Y - 100})
	tt.Frame()
	tt.FingerCancel()
	tt.Advance(time.Second)
	if scroll.Y() != cancelBefore || clicks != 0 || !p.Floating || len(p.Queue) != 0 {
		t.Fatalf("canceled drag: scroll %v → %v, clicks=%d, floating=%v, queue=%v", cancelBefore, scroll.Y(), clicks, p.Floating, p.Queue)
	}
}

func TestBackgroundPausesFloatingControlWhileKeepingBrowser(t *testing.T) {
	m := NewMobileApp()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := &MobileDesktopPage{Phase: "live", Active: true, Floating: true, Ctx: ctx, Cancel: cancel,
		Client: control.NewClient(func(context.Context) (net.Conn, error) { return nil, errors.New("offline") }, "test")}
	m.DesktopPage = p
	browserClosed := false
	m.FilesCancel = func() { browserClosed = true }
	m.enterBackground(true)
	if p.Phase != "paused" || !p.suspended || p.Active || ctx.Err() == nil || browserClosed || m.FilesCancel == nil {
		t.Fatal("background must pause control without dropping the Android browser proxy")
	}
}

func TestFilePreviewCleanupPreservesFloatingApproval(t *testing.T) {
	m := NewMobileApp()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.DesktopPage = &MobileDesktopPage{Phase: "live", Floating: true, Ctx: ctx, Cancel: cancel,
		Client: control.NewClient(func(context.Context) (net.Conn, error) { return nil, errors.New("offline") }, "test")}
	m.DesktopApproval = MobileDesktopApproval{ID: json.RawMessage(`"approval"`), Version: "v1"}
	posts := make(chan func(), 1)
	old := uiruntime.RunOnMain
	uiruntime.RunOnMain = func(f func()) { posts <- f }
	defer func() { uiruntime.RunOnMain = old }()
	// Invalid URLs make the browser return before invoking a native host.
	proxy := new(phoneproxy.PhoneFileProxy)
	if err := proxy.Start("/project", func(context.Context) (net.Conn, error) { return nil, errors.New("offline") }); err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()
	proxy.URL = ":invalid"
	m.openFileBrowser(proxy, "")
	select {
	case f := <-posts:
		f()
	case <-time.After(time.Second):
		t.Fatal("browser cleanup did not run")
	}
	if m.FilesCancel != nil {
		t.Fatal("browser resources remained open")
	}
	m.CloseResolvedDesktopControl(nil)
	if m.DesktopPage != nil || ctx.Err() == nil {
		t.Fatal("file preview cleanup lost the approval that owns floating control")
	}
}

func TestDesktopRestoreKeepsOneFramePollingChain(t *testing.T) {
	m := NewMobileApp()
	ctx, cancel := context.WithCancel(context.Background())
	posts := make(chan func(), 8)
	old := uiruntime.RunOnMain
	uiruntime.RunOnMain = func(f func()) { posts <- f }
	defer func() { cancel(); uiruntime.RunOnMain = old }()
	requests := make(chan struct{}, 8)
	p := &MobileDesktopPage{Phase: "live", Active: true, Floating: true, Ctx: ctx, Cancel: cancel,
		Client: control.NewClient(func(context.Context) (net.Conn, error) {
			requests <- struct{}{}
			return nil, errors.New("offline")
		}, "test")}
	m.DesktopPage = p
	m.ReceiveDesktopFrame(p, nil, nil, false, nil)
	m.DesktopRestore(p)
	select {
	case <-requests:
		t.Fatal("restore started another request before the pending frame tick")
	case <-time.After(50 * time.Millisecond):
	}
	select {
	case f := <-posts:
		f()
	case <-time.After(2 * time.Second):
		t.Fatal("existing frame poll did not continue after restore")
	}
	select {
	case <-requests:
	case <-time.After(time.Second):
		t.Fatal("pending frame tick did not request a frame")
	}
	// Drain the response before restoring the main-thread dispatcher.
	select {
	case f := <-posts:
		f()
	case <-time.After(time.Second):
		t.Fatal("frame response was not delivered")
	}
}

func TestDesktopFloatSnapTargetDecisions(t *testing.T) {
	const (
		minX          float32 = 12
		maxX          float32 = 214
		dockLeftX     float32 = -132
		dockRightX    float32 = 358
		dockThreshold float32 = 36
	)
	tests := []struct {
		name      string
		start     ui.Point
		release   ui.Point
		projected ui.Point
		wantX     float32
		wantDock  desktopFloatDock
	}{
		{
			name:      "cross-screen fling from right stays undocked at left margin",
			start:     ui.Point{X: maxX, Y: 200},
			release:   ui.Point{X: 64, Y: 180},
			projected: ui.Point{X: dockLeftX, Y: 180},
			wantX:     minX,
			wantDock:  floatUndocked,
		},
		{
			name:      "drag from left edge past threshold docks left",
			start:     ui.Point{X: minX, Y: 200},
			release:   ui.Point{X: minX - 40, Y: 200},
			projected: ui.Point{X: minX - 40, Y: 200},
			wantX:     dockLeftX,
			wantDock:  floatDockedLeft,
		},
		{
			name:      "quick flick left from left edge docks left",
			start:     ui.Point{X: minX, Y: 200},
			release:   ui.Point{X: minX - 14, Y: 200},
			projected: ui.Point{X: dockLeftX, Y: 200},
			wantX:     dockLeftX,
			wantDock:  floatDockedLeft,
		},
		{
			name:      "drag from right edge past threshold docks right",
			start:     ui.Point{X: maxX, Y: 200},
			release:   ui.Point{X: maxX + 44, Y: 220},
			projected: ui.Point{X: maxX + 44, Y: 220},
			wantX:     dockRightX,
			wantDock:  floatDockedRight,
		},
		{
			name:      "quick flick right from right edge docks right",
			start:     ui.Point{X: maxX, Y: 200},
			release:   ui.Point{X: maxX + 12, Y: 200},
			projected: ui.Point{X: dockRightX, Y: 200},
			wantX:     dockRightX,
			wantDock:  floatDockedRight,
		},
		{
			name:      "small slow nudge past right edge snaps back undocked",
			start:     ui.Point{X: maxX, Y: 200},
			release:   ui.Point{X: maxX + 14, Y: 200},
			projected: ui.Point{X: maxX + 14, Y: 200},
			wantX:     maxX,
			wantDock:  floatUndocked,
		},
		{
			name:      "continuous drag from left past right threshold docks right",
			start:     ui.Point{X: minX, Y: 200},
			release:   ui.Point{X: maxX + 40, Y: 200},
			projected: ui.Point{X: maxX + 40, Y: 200},
			wantX:     dockRightX,
			wantDock:  floatDockedRight,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, dock := desktopFloatSnapTarget(tc.start, tc.release, tc.projected, minX, maxX, dockLeftX, dockRightX, dockThreshold)
			if dock != tc.wantDock || math.Abs(float64(got.X-tc.wantX)) > 0.5 || math.Abs(float64(got.Y-tc.projected.Y)) > 0.5 {
				t.Fatalf("got (%v, %v), want ({%v %v}, %v)", got, dock, tc.wantX, tc.projected.Y, tc.wantDock)
			}
		})
	}
}

func TestDesktopFloatDockVerticallyRepositionAndExpand(t *testing.T) {
	m := NewMobileApp()
	m.ApplyPalette(false)
	p := &MobileDesktopPage{Phase: "live", Floating: true}
	m.DesktopPage = p
	scroll := ui.NewScrollState()
	tt := ui.NewTester(func() {
		ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).TrackScroll(scroll).Children(func() {
			for i := range 60 {
				ui.Button(fmt.Sprintf("Message %d", i)).Style(s.Height(60))
			}
		})
		m.desktopFloatView()
	}, 390, 750)
	tt.UsePointer(ui.PointerTouch, 1)
	tt.Frame()
	scroll.ScrollTo(0, 400)
	tt.Frame()
	beforeScroll := scroll.Y()

	floatLabel := "Remote desktop floating window. Tap to return; drag to move."
	dockLabel := "Remote desktop docked to edge. Tap to expand."

	// 1. Push from the right edge further right to dock on the right edge.
	r, ok := tt.Find(floatLabel)
	if !ok {
		t.Fatal("floating window missing")
	}
	tt.FingerDown(ui.Point{X: r.X + 30, Y: r.Y + 30})
	tt.Frame()
	for _, dx := range []float32{20, 45, 70} {
		tt.Advance(16 * time.Millisecond)
		tt.FingerMove(ui.Point{X: r.X + 30 + dx, Y: r.Y + 30})
		tt.Frame()
	}
	tt.FingerUp(ui.Point{X: r.X + 100, Y: r.Y + 30})
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()

	if p.float.dock != floatDockedRight {
		t.Fatalf("expected floatDockedRight, got %v", p.float.dock)
	}
	if _, ok := tt.Find(floatLabel); ok {
		t.Fatal("expanded floating window should hide while docked")
	}
	dockRect, ok := tt.Find(dockLabel)
	if !ok {
		t.Fatal("docked edge handle missing")
	}
	if dockRect.W < 44 || dockRect.H < 44 || math.Abs(float64(dockRect.X+dockRect.W-390)) > 1 {
		t.Fatalf("right docked handle has unexpected bounds: %v", dockRect)
	}
	if scroll.Y() != beforeScroll {
		t.Fatalf("docking scrolled background: %v -> %v", beforeScroll, scroll.Y())
	}

	// 2. Drag the right-docked handle vertically upward and verify it stays docked at the new Y.
	startY := dockRect.Y
	tt.FingerDown(ui.Point{X: dockRect.X + dockRect.W/2, Y: dockRect.Y + dockRect.H/2})
	tt.Frame()
	for _, dy := range []float32{40, 100, 160} {
		tt.Advance(16 * time.Millisecond)
		tt.FingerMove(ui.Point{X: dockRect.X + dockRect.W/2, Y: dockRect.Y + dockRect.H/2 - dy})
		tt.Frame()
	}
	// Hold briefly before lifting so the handle rests at the dragged Y instead of flinging to the top margin.
	tt.Advance(100 * time.Millisecond)
	tt.FingerUp(ui.Point{X: dockRect.X + dockRect.W/2, Y: dockRect.Y + dockRect.H/2 - 160})
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()

	if p.float.dock != floatDockedRight {
		t.Fatalf("vertical drag should keep handle docked right, got %v", p.float.dock)
	}
	movedDock, ok := tt.Find(dockLabel)
	if !ok || movedDock.Y >= startY-100 || math.Abs(float64(movedDock.X+movedDock.W-390)) > 1 {
		t.Fatalf("docked handle did not reposition vertically on right edge: before=%v after=%v", dockRect, movedDock)
	}
	if scroll.Y() != beforeScroll {
		t.Fatalf("vertical dock drag scrolled background: %v -> %v", beforeScroll, scroll.Y())
	}

	// 3. Tap the docked handle to expand back to the floating window on the right side.
	if err := tt.Click(dockLabel); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	tt.Frame()
	if p.float.dock != floatUndocked || !p.Floating {
		t.Fatalf("tapping docked handle should expand floating window: dock=%v floating=%v", p.float.dock, p.Floating)
	}
	expanded, ok := tt.Find(floatLabel)
	if !ok || math.Abs(float64(expanded.X+expanded.W-(390-desktopFloatMargin))) > 1 {
		t.Fatalf("expanded floating window did not return to right margin: %v", expanded)
	}
	if math.Abs(float64((expanded.Y+expanded.H/2)-(movedDock.Y+movedDock.H/2))) > 2 {
		t.Fatalf("expanded floating window did not preserve vertical center: dock=%v expanded=%v", movedDock, expanded)
	}

	// 4. Move to the left edge, settle undocked, then swipe further left to dock left.
	tt.FingerDown(ui.Point{X: expanded.X + 40, Y: expanded.Y + 30})
	tt.Frame()
	for _, dx := range []float32{60, 140, 200} {
		tt.Advance(16 * time.Millisecond)
		tt.FingerMove(ui.Point{X: expanded.X + 40 - dx, Y: expanded.Y + 30})
		tt.Frame()
	}
	tt.FingerUp(ui.Point{X: expanded.X + 40 - 200, Y: expanded.Y + 30})
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	leftFloat, ok := tt.Find(floatLabel)
	if !ok || p.float.dock != floatUndocked || math.Abs(float64(leftFloat.X-desktopFloatMargin)) > 1 {
		t.Fatalf("moving across screen should settle at left margin undocked: dock=%v rect=%v", p.float.dock, leftFloat)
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

	if p.float.dock != floatDockedLeft {
		t.Fatalf("expected floatDockedLeft, got %v", p.float.dock)
	}
	leftDock, ok := tt.Find(dockLabel)
	if !ok || math.Abs(float64(leftDock.X)) > 1 || leftDock.W < 44 || leftDock.H < 44 {
		t.Fatalf("left docked handle has unexpected bounds: %v", leftDock)
	}

	// 5. Pull the left-docked handle inward to expand back out.
	tt.FingerDown(ui.Point{X: leftDock.X + leftDock.W/2, Y: leftDock.Y + leftDock.H/2})
	tt.Frame()
	for _, dx := range []float32{16, 36, 52} {
		tt.Advance(16 * time.Millisecond)
		tt.FingerMove(ui.Point{X: leftDock.X + leftDock.W/2 + dx, Y: leftDock.Y + leftDock.H/2})
		tt.Frame()
	}
	tt.FingerUp(ui.Point{X: leftDock.X + leftDock.W/2 + 52, Y: leftDock.Y + leftDock.H/2})
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()

	if p.float.dock != floatUndocked {
		t.Fatalf("pulling left docked handle inward should expand, got %v", p.float.dock)
	}
	reexpanded, ok := tt.Find(floatLabel)
	if !ok || math.Abs(float64(reexpanded.X-desktopFloatMargin)) > 1 {
		t.Fatalf("pulled-out floating window did not settle at left margin: %v", reexpanded)
	}

	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("unexpected untracked reads: %v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("unexpected owned writes: %v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("unexpected static effects: %v", got)
	}
}
