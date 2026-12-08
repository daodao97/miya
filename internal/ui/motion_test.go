package desktopui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/controller"
	"miya/internal/widgets"
)

// motionApp is a desktop window over a controller of its own, for watching
// its transitions frame by frame.
func motionApp(t *testing.T) (*App, *ui.Tester) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	cc := controller.NewMirrorController()
	t.Cleanup(cc.Cancel)
	app := NewChatAppWithController(cc)
	view := ui.NewTester(app.renderWorkspace, 900, 700)
	view.Advance(time.Second)
	return app, view
}

// brightness is the sum of a pixel's channels.
func brightness(view *ui.Tester, x, y int) int {
	p := view.Image().RGBAAt(x, y)
	return int(p.R) + int(p.G) + int(p.B)
}

// TestDialogFadesIn checks that a dialog's backdrop darkens the window
// through a fade as it opens, and lightens it through one as it closes,
// rather than at once.
func TestDialogFadesIn(t *testing.T) {
	app, view := motionApp(t)
	// The sidebar, clear of its rows.
	x, y := 4, 400
	before := brightness(view, x, y)

	app.ShortcutsOpen = true
	app.Refresh()
	view.Frame()
	view.Advance(widgets.FadeIn / 3)
	mid := brightness(view, x, y)
	view.Advance(time.Second)
	open := brightness(view, x, y)
	if open >= before {
		t.Fatalf("open, the backdrop at %d is no darker than the window at %d", open, before)
	}
	if mid <= open || mid >= before {
		t.Errorf("a third of the way in, the backdrop is %d, want it between %d and %d", mid, open, before)
	}

	app.ShortcutsOpen = false
	app.Refresh()
	view.Frame()
	view.Advance(widgets.FadeOut / 2)
	if v := brightness(view, x, y); v <= open || v >= before {
		t.Errorf("halfway out, the backdrop is %d, want it between %d and %d", v, open, before)
	}
	view.Advance(time.Second)
	if v := brightness(view, x, y); v != before {
		t.Errorf("once closed, the window is %d, want %d", v, before)
	}
}

// ink sums how much darker than white the pixels of r are.
func ink(view *ui.Tester, r ui.Rect) int {
	img, sum := view.Image(), 0
	for y := int(r.Y); y < int(r.Y+r.H); y++ {
		for x := int(r.X); x < int(r.X+r.W); x++ {
			p := img.RGBAAt(x, y)
			sum += 765 - int(p.R) - int(p.G) - int(p.B)
		}
	}
	return sum
}

// TestSettingsPaneCrossFades checks that choosing another pane of Settings
// blends the panes while changing and reaches the same appearance as when
// Advanced is opened directly.
func TestSettingsPaneCrossFades(t *testing.T) {
	app, view := motionApp(t)
	app.openSettings(AdvancedSettingsTab)
	view.Frame()
	view.Advance(time.Second)
	r, ok := view.Find("Standalone mode has no separate background service.")
	if !ok {
		t.Fatalf("Advanced settings are not showing: %q", view.Texts())
	}
	want := ink(view, r)
	app.openSettings(GeneralSettingsTab)
	view.Frame()
	view.Advance(time.Second)
	old := ink(view, r)

	if err := view.Click("Advanced"); err != nil {
		t.Fatal(err)
	}
	first := ink(view, r)
	view.Advance(time.Second)
	settled := ink(view, r)
	if settled != want || old == settled {
		t.Fatalf("pane did not settle to its original appearance: old=%d got=%d want=%d", old, settled, want)
	}
	if first <= min(old, settled) || first >= max(old, settled) {
		t.Fatalf("first frame did not blend the panes: old=%d first=%d new=%d", old, first, settled)
	}
}
