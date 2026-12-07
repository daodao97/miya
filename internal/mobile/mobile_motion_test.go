package mobile

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// A pressed phone button dims at once, as UIKit's highlight does, and fades
// back once let go rather than snapping.
func TestPhoneButtonDimsAtOnceAndFadesBack(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	m := NewMobileApp()
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGB(255, 255, 255)), s.Padding(40)).Children(func() {
			// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
			m.phoneButton().Style(s.Width(120), s.Height(60), s.Background(s.RGB(0, 0, 0))).Label("Pressable")
		})
	}, 300, 200)
	tt.Frame()
	x, y := float32(100), float32(70)
	red := func() uint8 { return tt.Image().RGBAAt(int(x), int(y)).R }
	if v := red(); v > 10 {
		t.Fatalf("the resting button is not opaque: %d", v)
	}
	tt.Press(ui.Point{X: x, Y: y}, 0)
	tt.Frame()
	pressed := red()
	if pressed < 60 {
		t.Fatalf("the pressed button did not dim at once: %d", pressed)
	}
	tt.Release(ui.Point{X: x, Y: y})
	tt.Frame()
	tt.Advance(60 * time.Millisecond)
	tt.Frame()
	if mid := red(); mid <= 10 || mid >= pressed {
		t.Fatalf("the button did not fade back: pressed %d, midway %d", pressed, mid)
	}
	tt.Advance(time.Second)
	tt.Frame()
	if v := red(); v > 10 {
		t.Fatalf("the button did not come back to rest: %d", v)
	}
}

// The conversation actions rise from below on the sheet's spring, and go
// back down before they leave, rather than appearing and vanishing at once.
func TestConversationActionsSheetSlidesInAndOut(t *testing.T) {
	m := composerApp(t)
	tt := ui.NewTester(m.ViewRoot, 390, 750)
	tt.Frame()
	m.ConversationMenu = true
	tt.Frame()
	tt.Advance(16 * time.Millisecond)
	tt.Frame()
	early, ok := tt.Find(tr("Cancel"))
	if !ok {
		t.Fatalf("the sheet does not show: %v", tt.Texts())
	}
	tt.Advance(time.Second)
	tt.Frame()
	rest, _ := tt.Find(tr("Cancel"))
	if early.Y <= rest.Y+20 {
		t.Fatalf("the sheet did not rise into place: early %v, rest %v", early, rest)
	}
	m.ConversationMenu = false
	tt.Frame()
	tt.Advance(60 * time.Millisecond)
	tt.Frame()
	leaving, ok := tt.Find(tr("Cancel"))
	if !ok || leaving.Y <= rest.Y {
		t.Fatalf("the sheet did not slide away: %v %v", leaving, ok)
	}
	tt.Advance(time.Second)
	tt.Frame()
	if _, ok := tt.Find(tr("Cancel")); ok {
		t.Fatal("the sheet stays after sliding away")
	}
}
