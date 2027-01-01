package integration

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/controller"
	"miya/internal/widgets"
)

func TestDesktopPanelMotion(t *testing.T) {
	defer widgets.ApplyDesktopPalette(false)
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			app, tt := testApp(t)
			defer tt.Close()
			c := app.C.(*controller.Controller)
			c.SetReady(true)
			c.SetStatus("")
			app.Appearance = theme
			app.Refresh()
			tt.SetTitleBar(ui.TitleBar{Left: 82, Height: 38, Bottom: 29})
			tt.Advance(time.Second)
			box := func(label string) ui.Rect {
				t.Helper()
				r, ok := tt.Find(label)
				if !ok {
					t.Fatalf("missing %q", label)
				}
				return r
			}
			click := func(label string) {
				t.Helper()
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
			}
			snapshot := func(name string) {
				saveReconnectSnapshot(t, tt, "panel-motion-"+name+"-"+theme)
			}
			// The sidebar slides as a unit. Its rows keep their width, and
			// the conversation stays centered in the space beside the divider.
			left, row := box("Resize sidebar"), box("Automations")
			original := box("Let’s build").Center().X
			click("Hide sidebar")
			tt.Advance(48 * time.Millisecond)
			mid, moving := box("Resize sidebar"), box("Automations")
			if _, ok := tt.AccessNamed("Automations"); ok {
				t.Fatal("closing sidebar still exposes navigation to assistive technology")
			}
			if mid.X <= 0 || mid.X >= left.X || moving.W != row.W || math.Abs(float64(moving.X-row.X-(mid.X-left.X))) > 1 {
				t.Fatalf("sidebar moved independently of its contents: divider %v -> %v, row %v -> %v", left, mid, row, moving)
			}
			if x := box("Let’s build").Center().X; math.Abs(float64(x-original-(mid.X-left.X)/2)) > 1 {
				t.Fatalf("chat jumped away from the moving sidebar: center %.1f -> %.1f, divider %v", original, x, mid)
			}
			snapshot("left-closing")
			click("Show sidebar")
			if x := box("Resize sidebar").X; math.Abs(float64(x-mid.X)) > float64(left.X)/4 {
				t.Fatalf("reversal restarted sidebar at %.1f from %.1f", x, mid.X)
			}
			tt.Advance(time.Second)
			if got := box("Resize sidebar"); got != left {
				t.Fatalf("sidebar did not return to %v: %v", left, got)
			}
			if _, ok := tt.AccessNamed("Automations"); !ok {
				t.Fatal("reversing the slide did not restore accessible navigation")
			}
			click("Show right panel")
			tt.Advance(64 * time.Millisecond)
			opening, files := box("Resize right panel"), box("Files")
			snapshot("right-opening")
			tt.Advance(time.Second)
			right, settled := box("Resize right panel"), box("Files")
			if opening.X <= right.X || opening.X >= 1180 || files.W != settled.W || math.Abs(float64(files.X-settled.X-(opening.X-right.X))) > 1 {
				t.Fatalf("right panel did not slide in at its full width: divider %v -> %v, files %v -> %v", opening, right, files, settled)
			}
			click("Hide right panel")
			tt.Advance(48 * time.Millisecond)
			if x := box("Resize right panel").X; x <= right.X || x >= 1180 {
				t.Fatalf("right panel did not slide out: %.1f", x)
			}
			snapshot("right-closing")
			tt.Advance(time.Second)
			if _, ok := tt.Find("Resize right panel"); ok || box("Let’s build").Center().X != original {
				t.Fatal("closed panel still occupies space")
			}
		})
	}
}

func TestDesktopPanelCompactReversal(t *testing.T) {
	app, tt := testApp(t)
	defer tt.Close()
	tt.Resize(1038, 650) // just enough for all three columns
	clickPanelToggle(t, tt, "Show right panel")
	tt.Resize(1037, 650)
	checkChat := func() ui.Rect {
		t.Helper()
		left, l := tt.Find("Resize sidebar")
		right, r := tt.Find("Resize right panel")
		// The 5 pt targets overlap the chat by 4 pt on each side.
		if !l || !r || right.X+4-(left.X+1) < 455 {
			t.Fatalf("chat squeezed during the swap: left %v, right %v", left, right)
		}
		return right
	}
	checkChat()
	tt.Advance(time.Second)
	tt.Resize(780, 580)
	button, _ := tt.Find("Hide right panel")
	tt.ClickAt(button.Center())
	tt.Advance(48 * time.Millisecond)
	mid := checkChat()
	if show, ok := tt.Find("Show right panel"); !ok || show != button {
		t.Fatalf("right toggle moved during the swap: %v -> %v", button, show)
	}
	tt.ClickAt(button.Center())
	if next := checkChat(); !app.Panel().Visible || math.Abs(float64(next.X-mid.X)) > 80 {
		t.Fatalf("reversal jumped: %v -> %v", mid, next)
	}
	tt.Advance(time.Second)
	if _, ok := tt.Find("Resize sidebar"); ok || !app.Sidebar {
		t.Fatal("reversal lost the sidebar preference or left the sidebar on screen")
	}
}

func TestDesktopPanelResizeAndReducedMotion(t *testing.T) {
	app, tt := testApp(t)
	defer tt.Close()
	const width = 1320 // room to drag either divider without clamping the other
	tt.Resize(width, 820)
	tt.SetReduceMotion(true)
	tt.Key(ui.Cmd, ui.KeyB)
	if _, found := tt.Find("Resize sidebar"); found {
		t.Fatal("sidebar still moving with Reduce Motion")
	}
	tt.Key(ui.Cmd|ui.Alt, ui.KeyB)
	right, ok := tt.Find("Resize right panel")
	if !ok || right.X+right.W != width-460 {
		t.Fatalf("right panel did not open immediately: %v", right)
	}
	tt.Key(ui.Cmd, ui.KeyB)
	tt.SetReduceMotion(false)
	for _, label := range []string{"Resize sidebar", "Resize right panel"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("missing %q", label)
		}
		start := r.Center()
		end := ui.Point{X: start.X + 36, Y: start.Y}
		tt.PressButton(start, 0, 1)
		tt.MoveTo(end)
		if moved, _ := tt.Find(label); moved.X != r.X+36 {
			t.Fatalf("%s lagged the pointer: %v -> %v", label, r, moved)
		}
		tt.ReleaseButton(end, 0)
	}
	tt.Key(ui.Cmd|ui.Alt, ui.KeyB)
	tt.Frame()
	tt.SetReduceMotion(true)
	tt.Frame()
	if _, found := tt.Find("Resize right panel"); found || app.Panel().Visible {
		t.Fatal("turning on Reduce Motion did not finish the active slide")
	}
	tt.Key(ui.Cmd|ui.Alt, ui.KeyB)
	if got, _ := tt.Find("Resize right panel"); got.X != right.X+36 {
		t.Fatalf("reopening lost the resized panel: %v", got)
	}
}
