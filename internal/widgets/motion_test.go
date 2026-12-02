package widgets

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// TestDialogMotionFadesAndSettles checks that a dialog given DialogMotion
// comes in through a fade, smaller than its place, and fades out once
// closed, where a Transition on the panel alone would show it at once.
func TestDialogMotionFadesAndSettles(t *testing.T) {
	open := false
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Fill().Background(ui.RGB(255, 255, 255)).Children(func() {
			ui.DialogBase(c, &open, func(backdrop, panel ui.Element) {
				DialogMotion(c, backdrop, panel)
				panel.Size(100, 100).Background(ui.RGB(255, 0, 0))
			})
		})
	}, 200, 200)
	g := func(x, y int) uint8 { return tt.Image().RGBAAt(x, y).G }
	open = true
	tt.Frame()
	tt.Advance(FadeIn / 3)
	if v := g(100, 100); v == 0 || v == 255 {
		t.Errorf("a third of the way in, the panel's centre G=%d, want it fading in", v)
	}
	if c, e := g(100, 100), g(51, 100); e <= c {
		t.Errorf("a third of the way in, the panel's edge G=%d is no lighter than its centre G=%d, want it still smaller than its place", e, c)
	}
	tt.Advance(time.Second)
	if v, e := g(100, 100), g(51, 100); v != 0 || e != 0 {
		t.Errorf("once in, centre G=%d and edge G=%d, want the panel opaque at its size", v, e)
	}
	open = false
	tt.Frame()
	tt.Advance(FadeOut / 2)
	if v := g(100, 100); v == 0 || v == 255 {
		t.Errorf("halfway out, G=%d, want it fading", v)
	}
	tt.Advance(time.Second)
	if v := g(100, 100); v != 255 {
		t.Errorf("once out, G=%d, want it gone", v)
	}
}

// TestPopoverMotionGrowsIn checks that a popover's panel is not at full
// opacity in the frames right after it opens, and is once settled.
func TestPopoverMotionGrowsIn(t *testing.T) {
	open := false
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Fill().Background(ui.RGB(255, 255, 255)).Children(func() {
			a := ui.Box(c).Size(40, 20)
			ui.PopoverBase(c, a, &open, func(p ui.Element) {
				p.Size(60, 60).Background(ui.RGB(255, 0, 0)).AttachedOrigin().Transition(PopoverMotion)
			})
		})
	}, 200, 200)
	open = true
	tt.Frame()
	tt.Advance(30 * time.Millisecond)
	if v := tt.Image().RGBAAt(30, 50).G; v == 0 {
		t.Errorf("30 ms in, the panel is already opaque")
	}
	tt.Advance(time.Second)
	if v := tt.Image().RGBAAt(30, 50).G; v != 0 {
		t.Errorf("once in, G=%d", v)
	}
}

// TestDisclosureGrowsOpen checks that a section given Disclosure pushes
// what follows it, given Follow, down over time rather than at once, and
// draws it back up as it closes.
func TestDisclosureGrowsOpen(t *testing.T) {
	open := false
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Background(ui.RGB(255, 255, 255)).Children(func() {
			ui.Box(c).Height(20)
			if open {
				ui.Box(c.Key("section")).Height(100).Transition(Disclosure)
			}
			ui.Box(c.Key("below")).Height(20).Background(ui.RGB(255, 0, 0)).Transition(Follow)
		})
	}, 200, 300)
	// The top of what follows: the first row from the top painted red.
	top := func() int {
		img := tt.Image()
		for y := 0; y < 300; y++ {
			if c := img.RGBAAt(100, y); c.R > 200 && c.G < 50 {
				return y
			}
		}
		return -1
	}
	if y := top(); y != 20 {
		t.Fatalf("closed, what follows is at %d, want 20", y)
	}
	open = true
	tt.Frame()
	tt.Advance(60 * time.Millisecond)
	if y := top(); y <= 20 || y >= 110 {
		t.Errorf("60 ms after opening, what follows is at %d, want on its way down", y)
	}
	tt.Advance(time.Second)
	if y := top(); y != 120 {
		t.Errorf("once open, what follows is at %d, want 120", y)
	}
	open = false
	tt.Frame()
	tt.Advance(60 * time.Millisecond)
	if y := top(); y <= 20 || y >= 120 {
		t.Errorf("60 ms after closing, what follows is at %d, want on its way up", y)
	}
	tt.Advance(time.Second)
	if y := top(); y != 20 {
		t.Errorf("once closed, what follows is at %d, want 20", y)
	}
}
