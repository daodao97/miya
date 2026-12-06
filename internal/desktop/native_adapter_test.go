//go:build darwin && !ios

package desktop

import (
	"context"
	"errors"
	"testing"

	dc "miya/internal/desktopcontrol"
)

func TestNativeInputCoordinates(t *testing.T) {
	b := dc.Rect{X: -1920, Y: 100, Width: 1920, Height: 1080}
	in := inputAtBounds(Input{Kind: "drag", X: 0, Y: 1, ToX: 1, ToY: 0}, b)
	if in.Kind != dc.Drag || in.X != -1920 || in.Y != 1179 || in.ToX != -1 || in.ToY != 100 {
		t.Fatalf("wrong desktop points: %+v", in)
	}
	key := inputAtBounds(Input{Kind: "key", Key: "a", Modifier: "command"}, b)
	if key.Kind != dc.Key || key.KeyCode != 0 || key.Modifiers != dc.Command {
		t.Fatalf("wrong key: %+v", key)
	}
}

func TestNativeAdapterErrors(t *testing.T) {
	for _, tc := range []struct{ native, want error }{
		{dc.ErrWindowUnavailable, ErrWindowUnavailable}, {dc.ErrDisplayUnavailable, ErrDisplayUnavailable},
	} {
		if !errors.Is(desktopError(tc.native), tc.want) {
			t.Fatal(tc.native)
		}
	}
	if desktopError(context.DeadlineExceeded).Error() != permissionError(8).Error() {
		t.Fatal("lost capture timeout")
	}
	if desktopError(dc.ErrScreenRecording).Error() != permissionError(1).Error() {
		t.Fatal("lost recording permission")
	}
	if err := SendWindowInput(Window{}, Input{Kind: "text", Text: "never sent"}); !errors.Is(err, ErrWindowUnavailable) {
		t.Fatal(err)
	}
	if _, err := CaptureDisplay(Display{}); !errors.Is(err, ErrDisplayUnavailable) {
		t.Fatal(err)
	}
}

func TestFilterWindows(t *testing.T) {
	ws := []dc.Window{
		// Background HUD daemon at high layer (e.g. agent-desktop): must drop.
		{ID: 1, PID: 100, App: "agent-desktop", Layer: 102, RegularApp: false, Bounds: dc.Rect{Width: 458, Height: 59}},
		// Accessory utility helper without Dock icon (e.g. SystemProfiler): must drop.
		{ID: 2, PID: 101, App: "System Information", BundleID: "com.apple.SystemProfiler", Layer: 0, RegularApp: false, Bounds: dc.Rect{Width: 280, Height: 503}},
		// Regular app's untitled duplicate/backing window when a titled window exists: must drop.
		{ID: 3, PID: 200, App: "Lark", BundleID: "com.larksuite.macos.lark", Layer: 0, RegularApp: true, Bounds: dc.Rect{Width: 1512, Height: 949}},
		// Regular app's real titled window: must keep.
		{ID: 4, PID: 200, App: "Lark", Title: "Lark", BundleID: "com.larksuite.macos.lark", Layer: 0, RegularApp: true, Bounds: dc.Rect{Width: 1512, Height: 949}},
		// Regular app's high-layer overlay (above modal panel): must drop.
		{ID: 5, PID: 200, App: "Lark", Title: "Overlay", BundleID: "com.larksuite.macos.lark", Layer: 101, RegularApp: true, Bounds: dc.Rect{Width: 300, Height: 200}},
		// System authorization dialog (non-regular, high layer): must keep.
		{ID: 6, PID: 300, App: "SecurityAgent", Title: "Authenticate", BundleID: "com.apple.SecurityAgent", Layer: 1000, RegularApp: false, Bounds: dc.Rect{Width: 420, Height: 240}},
		// Regular app with a normal window: must keep.
		{ID: 7, PID: 400, App: "Notes", Title: "Note 1", BundleID: "com.apple.Notes", Layer: 0, RegularApp: true, Bounds: dc.Rect{Width: 500, Height: 500}},
		// Miya window: shareable so launching/selecting Miya from phone opens it directly.
		{ID: 8, PID: 500, App: "Miya", Title: "Miya", BundleID: "com.daodao.miya", Layer: 0, RegularApp: true, Bounds: dc.Rect{Width: 1512, Height: 949}},
		// System shell (Dock): must drop.
		{ID: 9, PID: 501, App: "Dock", Title: "Dock", BundleID: "com.apple.dock", Layer: 0, RegularApp: true, Bounds: dc.Rect{Width: 1512, Height: 80}},
	}
	got := filterWindows(ws)
	if len(got) != 4 {
		t.Fatalf("got %d windows (%+v), want 4", len(got), got)
	}
	if got[0].ID != 4 || got[1].ID != 6 || got[2].ID != 7 || got[3].ID != 8 {
		t.Fatalf("unexpected filtered windows: %+v", got)
	}
}
