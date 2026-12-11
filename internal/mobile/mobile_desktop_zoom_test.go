package mobile

import (
	"image"
	"miya/internal/widgets"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/desktop"
	"miya/internal/desktop/control"
)

func TestDesktopPinchKeepsZoomAfterRelease(t *testing.T) {
	for _, windowOnly := range []bool{false, true} {
		for _, trackpad := range []bool{false, true} {
			p := &MobileDesktopPage{Zoom: 1, WindowOnly: windowOnly, Trackpad: trackpad}
			m := &App{}
			// Simulate 120Hz cumulative pinch events from MyGo's mobile surface:
			// spreading fingers to 2x across many frames must reach 2x linearly,
			// never blow up exponentially to 4x.
			m.desktopGestures(p, []ui.GestureEvent{
				{Kind: "pinch", Phase: "begin", Scale: 1},
				{Kind: "pinch", Phase: "change", Scale: 1.05},
				{Kind: "pinch", Phase: "change", Scale: 1.15},
				{Kind: "pinch", Phase: "change", Scale: 1.35},
				{Kind: "pinch", Phase: "change", Scale: 1.65},
				{Kind: "pinch", Phase: "change", Scale: 2.0},
			})
			if p.Zoom < 1.99 || p.Zoom > 2.01 {
				t.Fatalf("cumulative pinch did not scale linearly to 2x: got %v", p.Zoom)
			}
			// The backend resets its cumulative scale to 1 on release.
			m.desktopGestures(p, []ui.GestureEvent{{Kind: "pinch", Phase: "end", Scale: 1}})
			if p.Zoom < 1.99 || p.Zoom > 2.01 {
				t.Fatalf("release reset zoom: window=%v trackpad=%v zoom=%v", windowOnly, trackpad, p.Zoom)
			}
			m.desktopGestures(p, []ui.GestureEvent{
				{Kind: "pinch", Phase: "begin", Scale: 1},
				{Kind: "pinch", Phase: "change", Scale: 0.85},
				{Kind: "pinch", Phase: "change", Scale: 0.75},
				{Kind: "pinch", Phase: "cancel", Scale: 1},
			})
			if p.Zoom < 1.49 || p.Zoom > 1.51 {
				t.Fatalf("second cumulative pinch or cancellation wrong: %v", p.Zoom)
			}
			m.desktopGestures(p, []ui.GestureEvent{{Kind: "pinch", Phase: "change", Scale: 0.1}})
			if p.Zoom != 1 {
				t.Fatalf("zoom did not stop at fit size: %v", p.Zoom)
			}
		}
	}
}

func TestDesktopPanKeepsPositionAfterRelease(t *testing.T) {
	p := &MobileDesktopPage{Zoom: 2}
	m := &App{}
	m.desktopGestures(p, []ui.GestureEvent{
		{Kind: "pan", Phase: "begin"},
		{Kind: "pan", Phase: "change", DX: 10, DY: 6},
		{Kind: "pan", Phase: "change", DX: 22, DY: 14},
		{Kind: "pan", Phase: "change", DX: 30, DY: 20},
		{Kind: "pan", Phase: "end", DX: 0, DY: 0},
	})
	if p.PanX != 30 || p.panY != 20 {
		t.Fatalf("cumulative pan or release wrong: %v, %v", p.PanX, p.panY)
	}
}

func TestDesktopFrameQualityFollowsViewAndConnection(t *testing.T) {
	p := &MobileDesktopPage{
		Image:      ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 160, 90))),
		View:       ui.Rect{W: 640, H: 225},
		Zoom:       1,
		frameScale: 3,
	}
	check := func(edge, quality int) {
		t.Helper()
		want := desktop.FrameOptions{MaxEdge: edge, Quality: quality}
		if got := p.frameOptions(); got != want {
			t.Fatalf("frame options = %+v, want %+v", got, want)
		}
	}
	check(1200, 90)
	p.SetZoom(3)
	check(3600, 90)
	p.SetZoom(4)
	check(control.MaxFrameEdge, 90)
	p.SetZoom(3)

	p.frameQuality.observe(time.Second, nil)
	check(3600, 90)
	p.frameQuality.observe(time.Second, nil)
	check(3060, 82)
	for range 7 {
		p.frameQuality.observe(100*time.Millisecond, nil)
	}
	check(3060, 82)
	p.frameQuality.observe(100*time.Millisecond, nil)
	check(3600, 90)

	p.Floating, p.float.view = true, ui.Rect{W: 160, H: 90}
	check(480, 90)
}

func TestDesktopZoomAtKeepsAnchorPointStable(t *testing.T) {
	p := &MobileDesktopPage{
		Image: ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 400, 300))),
		View:  ui.Rect{W: 400, H: 300},
		Zoom:  1,
	}
	anchorX, anchorY := float32(320), float32(60)
	before, ok := p.point(anchorX, anchorY)
	if !ok {
		t.Fatal("anchor point outside image")
	}
	p.ZoomAt(2, anchorX, anchorY)
	after, ok := p.point(anchorX, anchorY)
	if !ok {
		t.Fatal("anchor point outside zoomed image")
	}
	if dx := after.X - before.X; dx < -0.02 || dx > 0.02 {
		t.Fatalf("anchor X shifted from %v to %v (pan=%v)", before.X, after.X, p.PanX)
	}
	if dy := after.Y - before.Y; dy < -0.02 || dy > 0.02 {
		t.Fatalf("anchor Y shifted from %v to %v (pan=%v)", before.Y, after.Y, p.panY)
	}
	p.SetZoom(1)
	if p.Zoom != 1 || p.PanX != 0 || p.panY != 0 {
		t.Fatalf("resetting zoom did not recenter: zoom=%v pan=(%v,%v)", p.Zoom, p.PanX, p.panY)
	}
}

func TestDesktopTwoFingerViewportAndCooldown(t *testing.T) {
	img := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 400, 300)))
	m := &App{}
	p := &MobileDesktopPage{
		Ctx:    t.Context(),
		Active: true, Sending: true, Trackpad: true,
		Image: img, View: ui.Rect{W: 400, H: 300}, Zoom: 1,
		Cursor: DesktopPoint{X: .5, Y: .5},
	}
	// Two fingers control only the local viewport (immediate zero-deadzone zoom
	// + simultaneous canvas pan) and never leak Mac scroll events.
	m.desktopGestures(p, []ui.GestureEvent{
		{Kind: "pinch", Phase: "begin", X: 200, Y: 150, Scale: 1},
		{Kind: "pan", Phase: "begin", X: 200, Y: 150},
		{Kind: "pinch", Phase: "change", X: 200, Y: 150, Scale: 1.08},
		{Kind: "pan", Phase: "change", X: 200, Y: 150, DX: 12, DY: -16},
	})
	if p.Zoom < 1.07 {
		t.Fatalf("pinch had unexpected deadzone: %v", p.Zoom)
	}
	if p.PanX == 0 && p.panY == 0 {
		t.Fatalf("two-finger pan did not glide zoomed viewport")
	}
	m.desktopGestures(p, []ui.GestureEvent{
		{Kind: "pinch", Phase: "change", X: 210, Y: 170, Scale: 1.5},
		{Kind: "pan", Phase: "change", X: 210, Y: 170, DX: 22, DY: 4},
		{Kind: "pinch", Phase: "end", X: 210, Y: 170, Scale: 1},
		{Kind: "pan", Phase: "end", X: 210, Y: 170},
	})
	if p.Zoom < 1.49 || p.Zoom > 1.51 {
		t.Fatalf("cumulative pinch did not reach 1.5x cleanly: %v", p.Zoom)
	}
	if len(p.Queue) != 0 {
		t.Fatalf("two-finger viewport pinch leaked remote input: %+v", p.Queue)
	}

	// A stray single-finger tap immediately after lifting two fingers must be ignored.
	m.DesktopPointerInput(p, widgets.ViewportInput{Kind: ui.InputPointerDown, X: 200, Y: 150})
	m.DesktopPointerInput(p, widgets.ViewportInput{Kind: ui.InputPointerUp, X: 200, Y: 150})
	if len(p.Queue) != 0 {
		t.Fatalf("trailing finger lift after two-finger gesture sent stray input: %+v", p.Queue)
	}

	// Micro-jitter during a two-finger tap at 1x snaps cleanly back to 1x and right-clicks.
	p.SetZoom(1)
	p.gesture.cooldownUntil = time.Time{}
	m.desktopGestures(p, []ui.GestureEvent{
		{Kind: "pinch", Phase: "begin", X: 200, Y: 150, Scale: 1},
		{Kind: "pinch", Phase: "change", X: 200, Y: 150, Scale: 1.02},
		{Kind: "pinch", Phase: "end", X: 200, Y: 150, Scale: 1},
		{Kind: "tap", Phase: "end", X: 200, Y: 150},
	})
	if p.Zoom != 1 {
		t.Fatalf("micro-jitter during two-finger tap left zoom stuck at %v", p.Zoom)
	}
	if len(p.Queue) != 1 || p.Queue[0].Kind != "rightClick" {
		t.Fatalf("two-finger tap did not right-click: %+v", p.Queue)
	}

	// Parallel two-finger swipe without pinching scrolls the remote Mac in both Trackpad and Move-screen Touch mode,
	// even when adjacent fingers wobble in spacing (1.07 -> 1.12 -> 1.24) and swipe past the top of the image rect.
	for _, trackpad := range []bool{true, false} {
		p.Trackpad, p.TouchMode = trackpad, TouchModeMove
		p.SetZoom(2)
		p.Queue = nil
		p.gesture.cooldownUntil = time.Time{}
		m.desktopGestures(p, []ui.GestureEvent{
			{Kind: "pinch", Phase: "begin", X: 200, Y: 150, Scale: 1},
			{Kind: "pan", Phase: "begin", X: 200, Y: 150},
			{Kind: "pinch", Phase: "change", X: 200, Y: 146, Scale: 1.07},
			{Kind: "pan", Phase: "change", X: 200, Y: 146, DX: 0, DY: -4},
			{Kind: "pinch", Phase: "change", X: 200, Y: 138, Scale: 1.12},
			{Kind: "pan", Phase: "change", X: 200, Y: 138, DX: 0, DY: -12},
			{Kind: "pinch", Phase: "change", X: 200, Y: -40, Scale: 1.24},
			{Kind: "pan", Phase: "change", X: 200, Y: -40, DX: 0, DY: -35},
			{Kind: "pinch", Phase: "end", X: 200, Y: -40, Scale: 1},
			{Kind: "pan", Phase: "end", X: 200, Y: -40},
		})
		if len(p.Queue) != 1 || p.Queue[0].Kind != "scroll" || p.Queue[0].DeltaY != -70 {
			t.Fatalf("parallel two-finger swipe (trackpad=%v) did not scroll remote app: %+v", trackpad, p.Queue)
		}
		if p.Zoom < 1.99 || p.Zoom > 2.01 {
			t.Fatalf("two-finger scroll (trackpad=%v) drifted zoom to %v", trackpad, p.Zoom)
		}
	}

	// Clicking then immediately moving in trackpad mode must move cursor, never drag.
	p.Trackpad = true
	p.Queue = nil
	p.gesture.cooldownUntil = time.Time{}
	m.DesktopPointerInput(p, widgets.ViewportInput{Kind: ui.InputPointerDown, X: 100, Y: 100})
	m.DesktopPointerInput(p, widgets.ViewportInput{Kind: ui.InputPointerUp, X: 100, Y: 100})
	m.DesktopPointerInput(p, widgets.ViewportInput{Kind: ui.InputPointerDown, X: 100, Y: 100})
	// TODO(mygo 1.0): this ui.InputKind is gone: use OnPointer (ui.PointerEvent), OnPointerMove, OnKey (ui.KeyEvent), OnScroll, OnPinch and OnTouch
	m.DesktopPointerInput(p, widgets.ViewportInput{Kind: widgets.ViewportMove, X: 150, Y: 100})
	m.DesktopPointerInput(p, widgets.ViewportInput{Kind: ui.InputPointerUp, X: 150, Y: 100})
	for _, in := range p.Queue {
		if in.Kind == "dragStart" || in.Kind == "dragMove" || in.Kind == "dragEnd" || in.Kind == "drag" {
			t.Fatalf("moving cursor right after a tap accidentally dragged: %+v", p.Queue)
		}
	}
}
