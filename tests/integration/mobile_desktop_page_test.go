package integration

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/desktop"
	"miya/internal/desktop/control"
	"miya/internal/desktop/control/controltest"
	"miya/internal/mobile"
	"miya/internal/widgets"
)

// liveTestDesktopPage is a live page whose queue is held, so tests can read
// exactly what would be sent to the Mac.
func liveTestDesktopPage(t *testing.T, m *mobile.App) *mobile.MobileDesktopPage {
	t.Helper()
	img, err := ui.DecodeImage(windowJPEG(t))
	if err != nil {
		t.Fatal(err)
	}
	closed := 0
	openTestDesktopPage(m, &closed)
	p := m.DesktopPage
	// Stop pending hold and refresh timers before other tests swap runOnMain.
	t.Cleanup(p.Cancel)
	p.Active, p.Image, p.View, p.Zoom, p.Cursor, p.Sending = true, img, ui.Rect{W: 400, H: 300}, 1, mobile.DesktopPoint{X: .5, Y: .5}, true
	return p
}

func tap(m *mobile.App, p *mobile.MobileDesktopPage, x, y float32) {
	m.DesktopPointerInput(p, widgets.ViewportInput{Kind: ui.InputPointerDown, X: x, Y: y})
	m.DesktopPointerInput(p, widgets.ViewportInput{Kind: ui.InputPointerUp, X: x, Y: y})
}

func TestDesktopPageQueueCoalescesMovesAndScrolls(t *testing.T) {
	m := testMobileApp()
	p := liveTestDesktopPage(t, m)
	m.DesktopAtCursor(p, "move")
	p.Cursor = mobile.DesktopPoint{X: .7, Y: .2}
	m.DesktopAtCursor(p, "move")
	m.DesktopSend(p, desktopScroll(.1, .1, 30, -40))
	m.DesktopSend(p, desktopScroll(.2, .3, 990, -5))
	m.DesktopAtCursor(p, "click")
	m.DesktopAtCursor(p, "move")
	if len(p.Queue) != 4 {
		t.Fatal("unexpected queue", p.Queue)
	}
	if q := p.Queue[0]; q.Kind != "move" || q.X != .7 || q.Y != .2 {
		t.Fatal("moves did not keep the latest position", q)
	}
	if q := p.Queue[1]; q.Kind != "scroll" || q.DeltaX != 1000 || q.DeltaY != -45 || q.X != .2 {
		t.Fatal("scrolls did not add up within limits", q)
	}
	if p.Queue[2].Kind != "click" || p.Queue[3].Kind != "move" {
		t.Fatal("a click merged with surrounding moves", p.Queue)
	}
	for len(p.Queue) < 64 {
		m.DesktopAtCursor(p, "click")
	}
	m.DesktopAtCursor(p, "click")
	if len(p.Queue) != 64 || p.Status == "" {
		t.Fatal("queue was not bounded", len(p.Queue))
	}
}

func TestDesktopPageTouchModes(t *testing.T) {
	m := testMobileApp()
	p := liveTestDesktopPage(t, m)
	p.Trackpad = false
	r, ok := p.ImageRect()
	if !ok {
		t.Fatal("no image rect")
	}
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	tap(m, p, cx, cy)
	if len(p.Queue) != 1 || p.Queue[0].Kind != "click" || p.Queue[0].X < .49 || p.Queue[0].X > .51 || p.Queue[0].Y < .49 || p.Queue[0].Y > .51 {
		t.Fatal("tap did not click the image point", p.Queue)
	}
	tap(m, p, r.X-1, cy)
	if len(p.Queue) != 1 {
		t.Fatal("tap outside the image was sent")
	}
	// Default TouchModeMove (0) at 1x (nothing to pan): single-finger swipe directly scrolls remote scrollable areas.
	p.Queue = nil
	p.SetZoom(1)
	m.DesktopPointerInput(p, widgets.ViewportInput{Kind: ui.InputPointerDown, X: cx, Y: cy})
	m.DesktopPointerInput(p, widgets.ViewportInput{Kind: widgets.ViewportMove, X: cx, Y: cy - 30})
	m.DesktopPointerInput(p, widgets.ViewportInput{Kind: ui.InputPointerUp, X: cx, Y: cy - 30})
	if len(p.Queue) != 1 || p.Queue[0].Kind != "scroll" || p.Queue[0].DeltaY != -60 {
		t.Fatal("default move-screen mode at 1x did not scroll remote window", p.Queue)
	}
	// Default TouchModeMove (0) when zoomed: single-finger swipe pans the zoomed viewport and never scrolls remote scrollbars.
	p.Queue = nil
	p.SetZoom(2)
	m.DesktopPointerInput(p, widgets.ViewportInput{Kind: ui.InputPointerDown, X: cx, Y: cy})
	m.DesktopPointerInput(p, widgets.ViewportInput{Kind: widgets.ViewportMove, X: cx + 30, Y: cy - 20})
	m.DesktopPointerInput(p, widgets.ViewportInput{Kind: ui.InputPointerUp, X: cx + 30, Y: cy - 20})
	if len(p.Queue) != 0 || p.PanX == 0 {
		t.Fatal("default move-screen mode sent remote input or did not move the view", p.Queue, p.PanX)
	}
	// Stationary tap in default Move-screen mode still clicks cleanly while zoomed.
	p.SetZoom(1)
	tap(m, p, cx, cy)
	if len(p.Queue) != 1 || p.Queue[0].Kind != "click" {
		t.Fatal("tap in move-screen mode did not click", p.Queue)
	}
	// TouchModeScroll (1): single-finger swipe streams remote scroll.
	p.Queue, p.TouchMode = nil, mobile.TouchModeScroll
	m.DesktopPointerInput(p, widgets.ViewportInput{Kind: ui.InputPointerDown, X: cx, Y: cy})
	m.DesktopPointerInput(p, widgets.ViewportInput{Kind: widgets.ViewportMove, X: cx + 30, Y: cy - 20})
	m.DesktopPointerInput(p, widgets.ViewportInput{Kind: ui.InputPointerUp, X: cx + 30, Y: cy - 20})
	if len(p.Queue) != 1 || p.Queue[0].Kind != "scroll" || p.Queue[0].DeltaX != 60 || p.Queue[0].DeltaY != -40 {
		t.Fatal("scroll mode swipe did not scroll", p.Queue)
	}
	// TouchModeDrag (2): single-finger swipe streams live drag.
	p.Queue, p.TouchMode = nil, mobile.TouchModeDrag
	m.DesktopPointerInput(p, widgets.ViewportInput{Kind: ui.InputPointerDown, X: cx, Y: cy})
	m.DesktopPointerInput(p, widgets.ViewportInput{Kind: widgets.ViewportMove, X: cx + 30, Y: cy})
	m.DesktopPointerInput(p, widgets.ViewportInput{Kind: ui.InputPointerUp, X: cx + 30, Y: cy})
	if len(p.Queue) != 3 || p.Queue[0].Kind != "dragStart" || p.Queue[1].Kind != "dragMove" || p.Queue[2].Kind != "dragEnd" || p.Queue[2].X <= p.Queue[0].X {
		t.Fatal("drag mode did not stream live drag", p.Queue)
	}
}

func TestDesktopPageTrackpadTapsAndCursor(t *testing.T) {
	m := testMobileApp()
	p := liveTestDesktopPage(t, m)
	p.Trackpad = true
	tap(m, p, 10, 10)
	tap(m, p, 300, 250)
	if len(p.Queue) != 2 || p.Queue[0].Kind != "click" || p.Queue[1].Kind != "doubleClick" || p.Queue[0].X != .5 || p.Queue[0].Y != .5 {
		t.Fatal("trackpad taps did not click at the cursor", p.Queue)
	}
	p.Queue = nil
	m.DesktopPointerInput(p, widgets.ViewportInput{Kind: ui.InputPointerDown, X: 100, Y: 100})
	// TODO(mygo 1.0): this ui.InputKind is gone: use OnPointer (ui.PointerEvent), OnPointerMove, OnKey (ui.KeyEvent), OnScroll, OnPinch and OnTouch
	m.DesktopPointerInput(p, widgets.ViewportInput{Kind: widgets.ViewportMove, X: 140, Y: 100})
	m.DesktopPointerInput(p, widgets.ViewportInput{Kind: ui.InputPointerUp, X: 140, Y: 100})
	if p.Cursor.X <= .5 || len(p.Queue) != 1 || p.Queue[0].Kind != "move" || p.Queue[0].X != p.Cursor.X {
		t.Fatal("cursor did not follow the finger", p.Cursor, p.Queue)
	}
}

func TestDesktopPageFrameStatuses(t *testing.T) {
	m := testMobileApp()
	p := liveTestDesktopPage(t, m)
	p.Phase, p.Polling = "live", true
	m.ReceiveDesktopFrame(p, nil, nil, false, &control.HTTPError{Status: 403, Message: "请允许屏幕录制"})
	if p.Active || p.Phase != "error" || p.Title != "Permission required on Mac" || p.Polling {
		t.Fatal("permission failure did not stop control", p.Phase, p.Title)
	}
	p.Active, p.Phase = true, "live"
	m.ReceiveDesktopFrame(p, nil, nil, false, &control.HTTPError{Status: 410, Message: "Remote control ended"})
	if p.Active || p.Phase != "ended" || p.Image != nil || p.Detail != "Remote control ended" {
		t.Fatal("ended lease kept the page live", p.Phase)
	}
	if m.DesktopPage != p {
		t.Fatal("ended page should stay until the person leaves it")
	}
}

func desktopScroll(x, y float64, dx, dy int) (in desktop.Input) {
	in.Kind, in.X, in.Y, in.DeltaX, in.DeltaY = "scroll", x, y, dx, dy
	return
}

func TestDesktopPageRendersLiveConnectingAndEnded(t *testing.T) {
	m := testMobileApp()
	p := liveTestDesktopPage(t, m)
	p.Phase, p.Trackpad, p.Status = "live", true, "Connected · Full desktop"
	tt := ui.NewTester(m.DesktopPageView, 390, 750)
	tt.Frame()
	tt.Frame()
	if tt.HasText("Send") {
		t.Fatal("keyboard should start hidden on the full desktop")
	}
	const trackpadControl = "Switch control mode, currently Trackpad"
	if _, ok := tt.Find(trackpadControl); !ok {
		t.Fatal("trackpad control should be visible before opening the keyboard")
	}
	if err := tt.Click("Keyboard"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, s := range []string{"Remote desktop", "Send", "Return", "Esc", "More", "Connected · Full desktop"} {
		if !tt.HasText(s) {
			t.Fatal("live page missing", s)
		}
	}
	if _, ok := tt.Find(trackpadControl); ok {
		t.Fatal("trackpad control should be hidden while the keyboard is open")
	}
	if err := tt.Click("More"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("⌘") || tt.HasText("Move screen") {
		t.Fatal("more keys did not open")
	}
	if err := tt.Click("Hide keyboard"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(trackpadControl); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if p.Trackpad {
		t.Fatal("still in trackpad mode")
	}
	if err := tt.Click("More options"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Move screen") {
		t.Fatal("touch mode choices missing")
	}
	// Switching touch modes inside the open More panel must immediately update
	// both p.TouchMode and the segmented control selection without closing it.
	for _, step := range []struct {
		label string
		want  int
	}{
		{"Click / Scroll", mobile.TouchModeScroll},
		{"Drag", mobile.TouchModeDrag},
		{"Move screen", mobile.TouchModeMove},
	} {
		if err := tt.Click(step.label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if p.TouchMode != step.want {
			t.Fatalf("clicking %q left TouchMode=%d, want %d", step.label, p.TouchMode, step.want)
		}
		if !tt.Checked(step.label) {
			t.Fatalf("clicking %q did not immediately mark segment checked", step.label)
		}
	}
	m.DesktopStage(p, "connecting", "Connecting to Mac", "If your Mac is asleep, its screen will wake first.", true)
	tt.Frame()
	if !tt.HasText("If your Mac is asleep, its screen will wake first.") || tt.HasText("Send") {
		t.Fatal("connecting state")
	}
	m.DesktopFinish(p, "Remote control ended")
	tt.Frame()
	if !tt.HasText("Control session ended") || !tt.HasText("Remote control ended") || !tt.HasText("Back to conversation") {
		t.Fatal("ended state")
	}
}

func TestDesktopPageTextInputAllowsInputMethodsUnlessPassword(t *testing.T) {
	m := testMobileApp()
	p := liveTestDesktopPage(t, m)
	p.Phase = "live"
	tt := ui.NewTester(m.DesktopPageView, 390, 750)
	tt.Frame()
	if err := tt.Click("Keyboard"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if p.Secret || !tt.HasText("switch to Password input") || tt.HasText("switch to Text input") {
		t.Fatal("full desktop should start with plain text input")
	}
	if err := tt.Click("Current: Text input, switch to Password input"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !p.Secret || !tt.HasText("switch to Text input") {
		t.Fatal("password entry was not selected")
	}
}

func TestDesktopPagePickerOffersFullDesktopAndWindows(t *testing.T) {
	m := testMobileApp()
	p := liveTestDesktopPage(t, m)
	p.Active, p.Image = false, nil
	p.Pickable, p.WindowOnly = true, true
	m.DesktopStage(p, "picker", "Select a window to control", "", false)
	p.Windows = []desktop.Window{{ID: 5, PID: 9, App: "Notes", Title: "Draft"}}
	tt := ui.NewTester(m.DesktopPageView, 390, 750)
	tt.Frame()
	for _, s := range []string{"Select window", "Full desktop", "Draft", "Notes", "Refresh list"} {
		if !tt.HasText(s) {
			t.Fatal("picker missing", s)
		}
	}
	p.Pickable = false
	m.Refresh()
	tt.Frame()
	if tt.HasText("Full desktop") {
		t.Fatal("authorization picker offered the full desktop")
	}
}

func TestDesktopPagePickerCardsShowPreviews(t *testing.T) {
	m := testMobileApp()
	p := liveTestDesktopPage(t, m)
	thumb := p.Image
	p.Active, p.Image = false, nil
	p.Pickable, p.WindowOnly = true, true
	m.DesktopStage(p, "picker", "Select a window to control", "", false)
	p.Windows = []desktop.Window{{ID: 5, PID: 9, App: "Notes", Title: "Draft"}, {ID: 6, PID: 9, App: "Notes", Title: "Ideas"}, {ID: 7, PID: 3, App: "Mail"}}
	p.ThumbBusy = true // keep tests off the network
	p.Thumbs = map[string]ui.ImageSource{"5-9": thumb, "6-9": nil}
	tt := ui.NewTester(m.DesktopPageView, 390, 750)
	tt.Frame()
	for _, s := range []string{"Draft", "Ideas", "Mail", "Notes"} {
		if !tt.HasText(s) {
			t.Fatal("window card missing", s)
		}
	}
	draft, _ := tt.Find("Draft")
	ideas, _ := tt.Find("Ideas")
	mail, _ := tt.Find("Mail")
	if ideas.Y != mail.Y || mail.X <= ideas.X || ideas.Y <= draft.Y {
		t.Fatal("windows are not two to a row", draft, ideas, mail)
	}
}

func TestDesktopPagePickerKeepsScrollWithinTab(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			m := testMobileApp()
			p := liveTestDesktopPage(t, m)
			p.Active, p.Image, p.Pickable, p.AppsAvailable = false, nil, true, true
			p.Phase = "picker"
			for i := 1; i <= 30; i++ {
				p.Windows = append(p.Windows, desktop.Window{ID: uint32(i), PID: 9, App: "Notes", Title: fmt.Sprintf("Draft %d", i)})
				p.Apps = append(p.Apps, desktop.Application{Name: fmt.Sprintf("Editor %d", i)})
			}
			m.Router().Push("/desktop")
			tt := ui.NewTester(m.ViewRoot, 390, 844)
			setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
			tt.SetDark(theme == "dark")
			tt.Advance(time.Second)
			y := func(label string) float32 {
				t.Helper()
				r, ok := tt.Find(label)
				if !ok {
					t.Fatalf("missing %q", label)
				}
				return r.Y
			}
			scroll := func(label string) float32 {
				t.Helper()
				start := y(label)
				tt.Scroll(ui.Point{X: 180, Y: 550}, 0, 260)
				moved := y(label)
				if moved > start-200 {
					t.Fatalf("%q did not scroll: %v -> %v", label, start, moved)
				}
				return moved
			}
			top := y("Windows")
			scrolled := scroll("Draft 5")
			p.Thumbs = map[string]ui.ImageSource{"5-9": nil}
			p.Windows[4].Title = "Revised draft"
			m.Refresh()
			tt.Frame()
			if got := y("Revised draft"); got != scrolled {
				t.Fatalf("window update reset scroll: %v -> %v", scrolled, got)
			}
			for _, busy := range []bool{true, false} {
				p.Busy = busy
				m.Refresh()
				tt.Frame()
				if got := y("Revised draft"); got != scrolled {
					t.Fatalf("refresh (busy=%v) reset scroll: %v -> %v", busy, scrolled, got)
				}
			}
			saveMobileNativeSnapshot(t, tt, "desktop-picker-scrolled-"+theme)
			p.PickerTab = 1
			m.Refresh()
			tt.Advance(time.Second)
			if got := y("Windows"); got != top {
				t.Fatalf("new tab inherited scroll: %v, want %v", got, top)
			}
			scrolled = scroll("Editor 10")
			p.Busy = true
			m.Refresh()
			tt.Frame()
			if app, ok := tt.AccessNamed("Open Editor 10"); !ok || !app.Disabled || y("Editor 10") != scrolled {
				t.Fatal("refresh must retain and disable existing apps")
			}
			saveMobileNativeSnapshot(t, tt, "desktop-picker-refreshing-"+theme)
			m.DesktopStage(p, "connecting", "Opening app", "", true)
			tt.Advance(time.Second)
			m.DesktopStage(p, "picker", "Apps", "", false)
			tt.Advance(time.Second)
			if got := y("Windows"); got != top {
				t.Fatalf("reopened picker inherited scroll: %v, want %v", got, top)
			}
		})
	}
}

func TestDesktopPageTapOnRenderedImageReachesViewport(t *testing.T) {
	m := testMobileApp()
	p := liveTestDesktopPage(t, m)
	p.Phase, p.Trackpad = "live", false
	tt := ui.NewTester(m.DesktopPageView, 390, 750)
	tt.Frame()
	tt.Frame()
	if p.View.W == 0 {
		t.Fatal("viewport was not measured")
	}
	r, ok := p.ImageRect()
	if !ok {
		t.Fatal("no image rect")
	}
	vp, found := tt.Find("Live Mac screen. Tap, swipe, or pinch to zoom.")
	if !found {
		t.Fatal("viewport not found")
	}
	tt.ClickAt(ui.Point{X: vp.X + r.X + r.W/2, Y: vp.Y + r.Y + r.H/2})
	tt.Frame()
	t.Logf("viewport=%v image=%v queue=%v", vp, r, p.Queue)
	if len(p.Queue) != 1 || p.Queue[0].Kind != "click" || p.Queue[0].X < .45 || p.Queue[0].X > .55 {
		t.Fatal("tap on the rendered image did not click", p.Queue)
	}
}

func TestDesktopPageTapRippleMarksQueuedClicks(t *testing.T) {
	m := testMobileApp()
	p := liveTestDesktopPage(t, m)
	p.Phase, p.Trackpad = "live", false
	r, _ := p.ImageRect()
	tap(m, p, r.X-1, r.Y+r.H/2)
	if len(p.Taps) != 0 {
		t.Fatal("a tap outside the image showed a ripple")
	}
	tap(m, p, r.X+r.W/2, r.Y+r.H/2)
	if len(p.Taps) != 1 || p.Taps[0].At.X < .49 || p.Taps[0].At.X > .51 {
		t.Fatal("ripple not at the click", p.Taps)
	}
	p.TouchMode = mobile.TouchModeDrag
	m.DesktopPointerInput(p, widgets.ViewportInput{Kind: ui.InputPointerDown, X: r.X + 20, Y: r.Y + 20})
	// TODO(mygo 1.0): this ui.InputKind is gone: use OnPointer (ui.PointerEvent), OnPointerMove, OnKey (ui.KeyEvent), OnScroll, OnPinch and OnTouch
	m.DesktopPointerInput(p, widgets.ViewportInput{Kind: widgets.ViewportMove, X: r.X + 80, Y: r.Y + 20})
	m.DesktopPointerInput(p, widgets.ViewportInput{Kind: ui.InputPointerUp, X: r.X + 80, Y: r.Y + 20})
	if len(p.Taps) != 3 {
		t.Fatal("drag did not mark both ends", p.Taps)
	}
	tt := ui.NewTester(m.DesktopPageView, 390, 750)
	tt.Frame()
	if len(p.ActiveTaps(time.Now().Add(mobile.DesktopTapDuration))) != 0 {
		t.Fatal("ripples did not expire")
	}
}

func TestDesktopPageSavedPasswordLivesInMoreOptions(t *testing.T) {
	m := testMobileApp()
	p := liveTestDesktopPage(t, m)
	p.Phase, p.Unlock.Saved, p.Unlock.Key, p.Trackpad = "live", true, "mac", true
	p.Status = "Connected · Full desktop"
	m.Router().Push("/desktop")
	tt := ui.NewTester(m.ViewRoot, 390, 750)
	tt.Frame()
	tt.Frame()
	if tt.HasText("Password saved for this Mac") || tt.HasText("Send") {
		t.Fatal("the screen should keep the page until a tool opens")
	}
	saveMobileNativeSnapshot(t, tt, "desktop-live")
	if err := tt.Click("More options"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Password saved for this Mac") || !tt.HasText("Forget password") {
		t.Fatal("saved password missing from more options")
	}
	saveMobileNativeSnapshot(t, tt, "desktop-live-more")
	if err := tt.Click("Keyboard"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if p.More || !tt.HasText("Send") {
		t.Fatal("keyboard did not open")
	}
	saveMobileNativeSnapshot(t, tt, "desktop-live-keyboard")
}

// Route real touchscreen events through MyGo's touch arbitration, rather than
// calling the pointer handler as a mouse. Scrolling must happen before release.
func TestDesktopPageTouchScrollsContinuouslyThroughViewport(t *testing.T) {
	m := testMobileApp()
	p := liveTestDesktopPage(t, m)
	p.Phase, p.Trackpad, p.TouchMode = "live", false, mobile.TouchModeScroll
	tt := ui.NewTester(m.DesktopPageView, 390, 750)
	tt.Frame()
	tt.Frame()
	vp, ok := tt.Find("Live Mac screen. Tap, swipe, or pinch to zoom.")
	if !ok {
		t.Fatal("viewport missing")
	}
	r, _ := p.ImageRect()
	x, y := vp.X+r.X+r.W/2, vp.Y+r.Y+r.H/2
	tt.UsePointer(ui.PointerTouch, 1)
	tt.Press(ui.Point{X: x, Y: y}, 0)
	tt.MoveTo(ui.Point{X: x, Y: y - 30})
	if len(p.Queue) != 1 || p.Queue[0].Kind != "scroll" || p.Queue[0].DeltaY != -60 {
		t.Fatalf("finger move did not scroll: %+v", p.Queue)
	}
	tt.Frame()
	tt.MoveTo(ui.Point{X: x, Y: y - 60})
	if len(p.Queue) != 1 || p.Queue[0].DeltaY != -120 {
		t.Fatalf("continuous scroll was lost: %+v", p.Queue)
	}
	tt.Release(ui.Point{X: x, Y: y - 60})
	if len(p.Queue) != 1 || p.Queue[0].Kind != "scroll" || p.Queue[0].DeltaY != -120 {
		t.Fatalf("release duplicated scroll or clicked: %+v", p.Queue)
	}
}

func TestDesktopPageNativeScrollAndFractionalDeltas(t *testing.T) {
	m := testMobileApp()
	p := liveTestDesktopPage(t, m)
	p.Trackpad, p.TouchMode = false, mobile.TouchModeScroll
	r, _ := p.ImageRect()
	x, y := r.X+r.W/2, r.Y+r.H/2
	for range 5 {
		m.DesktopPointerInput(p, widgets.ViewportInput{Kind: widgets.ViewportScroll, X: x, Y: y, DY: 0.2})
	}
	if len(p.Queue) != 1 || p.Queue[0].Kind != "scroll" || p.Queue[0].DeltaY != -2 {
		t.Fatal("native scroll lost fractional deltas", p.Queue)
	}
	p.Queue = nil
	p.TouchMode = mobile.TouchModeMove
	p.SetZoom(2)
	m.DesktopPointerInput(p, widgets.ViewportInput{Kind: widgets.ViewportScroll, X: x, Y: y, DY: 20})
	if len(p.Queue) != 0 {
		t.Fatal("move-screen mode scrolled the Mac")
	}
}

func TestDesktopPageTouchSingleFingerMovesWhenZoomedAndCollapsesControls(t *testing.T) {
	m := testMobileApp()
	p := liveTestDesktopPage(t, m)
	p.Phase, p.Trackpad, p.TouchMode = "live", false, mobile.TouchModeMove
	p.SetZoom(2)
	r, ok := p.ImageRect()
	if !ok {
		t.Fatal("no image rect")
	}
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	m.DesktopPointerInput(p, widgets.ViewportInput{Kind: ui.InputPointerDown, X: cx, Y: cy})
	m.DesktopPointerInput(p, widgets.ViewportInput{Kind: widgets.ViewportMove, X: cx + 24, Y: cy - 30})
	m.DesktopPointerInput(p, widgets.ViewportInput{Kind: ui.InputPointerUp, X: cx + 24, Y: cy - 30})
	if len(p.Queue) != 0 {
		t.Fatalf("single-finger pan in default touch mode unexpectedly scrolled remote app: %+v", p.Queue)
	}
	if p.PanX <= 0 {
		t.Fatalf("single-finger swipe while zoomed did not pan viewport: PanX=%v", p.PanX)
	}
	// Reset zoom via the floating badge and verify controls can collapse/expand.
	tt := ui.NewTester(m.DesktopPageView, 390, 750)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("Reset zoom"); err != nil {
		t.Fatalf("zoom reset badge missing: %v", err)
	}
	tt.Frame()
	if p.Zoom != 1 {
		t.Fatalf("zoom badge did not reset zoom: %v", p.Zoom)
	}
	if err := tt.Click("Hide controls"); err != nil {
		t.Fatalf("collapse controls button missing: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Keyboard"); ok {
		t.Fatal("controls remained expanded after collapsing")
	}
	if err := tt.Click("Show controls"); err != nil {
		t.Fatalf("expand controls button missing: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Keyboard"); !ok {
		t.Fatal("controls did not re-expand")
	}
}

func TestDesktopFullDesktopAppSwitcherKeepsLiveStream(t *testing.T) {
	_, wait := unlockUI(t)
	d, token, calls := controltest.Application(t)
	var focused desktop.Window
	d.Windows = func() ([]desktop.Window, error) {
		return []desktop.Window{
			{ID: 11, PID: 101, App: "Safari", BundleID: "com.apple.Safari", Title: "Docs"},
		}, nil
	}
	d.FocusWindow = func(w desktop.Window) error {
		focused = w
		return nil
	}
	m := testMobileApp()
	p := liveTestDesktopPage(t, m)
	p.Client = controltest.Client(t, d, token)
	p.Pickable, p.AppsAvailable, p.WindowOnly, p.Phase, p.Sending = true, true, false, "live", false
	// Simulate initialized session capabilities for full desktop.
	m.DesktopToggleAppSwitcher(p)
	wait(func() bool { return len(p.Apps) == 1 })
	if !p.Active || p.Image == nil || p.Phase != "live" {
		t.Fatal("opening full-desktop app switcher interrupted the live desktop")
	}
	tt := ui.NewTester(m.DesktopPageView, 390, 750)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Running") || !tt.HasText("Safari") || !tt.HasText("Notes") {
		t.Fatal("app switcher missing running windows or installed apps")
	}
	if err := tt.Click("Switch to Safari"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return focused.ID == 11 && focused.PID == 101 })
	if p.WindowOnly || !p.Active || p.Image == nil || p.Phase != "live" {
		t.Fatal("switching to running app left full desktop")
	}
	m.DesktopToggleAppSwitcher(p)
	tt.Frame()
	if err := tt.Click("Open Notes"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return calls.Load() == 1 })
	if p.WindowOnly || !p.Active || p.Image == nil || p.Phase != "live" {
		t.Fatal("launching an app from full desktop switched away from full desktop")
	}
}
