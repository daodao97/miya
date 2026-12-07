package widgets

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
)

// TestSidebarActivityRowsMove checks that a conversation coming into a
// section grows in, pushing the next section down over time rather than
// at once, and that the sections show at once as the sidebar first shows.
func TestSidebarActivityRowsMove(t *testing.T) {
	running := ui.NewSignalFunc([]model.Thread{{ID: 1, Title: "one"}}, nil)
	completed := ui.NewSignalFunc([]model.Thread{{ID: 2, Title: "two"}}, nil)
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGB(255, 255, 255))).Children(func() {
			SidebarActivity(func() ([]model.Thread, []model.Thread, []model.Thread) {
				return nil, running.Get(), completed.Get()
			}, 11, 8, Muted, func(th func() model.Thread) {
				ui.Box().Style(s.Width(s.Fill), s.Height(30), s.Background(s.RGB(255, 0, 0))).Label(func() string { return th().Title })
			})
		})
	}, 200, 400)
	// The top of the row of conversation two, the last one, by its paint.
	top := func() int {
		img := tt.Image()
		red := func(y int) bool { c := img.RGBAAt(100, y); return c.R > 200 && c.G < 50 }
		y := 399
		for y >= 0 && !red(y) {
			y--
		}
		for y >= 0 && red(y) {
			y--
		}
		return y + 1
	}
	start := top()
	if r, _ := tt.Find("two"); float32(start) < r.Y-1 || float32(start) > r.Y+1 {
		t.Fatalf("as it first shows, conversation two is painted at %d, laid out at %v", start, r.Y)
	}
	running.Set(append(running.Peek(), model.Thread{ID: 3, Title: "three"}))
	tt.Frame()
	tt.Advance(60 * time.Millisecond)
	moving := top()
	tt.Advance(time.Second)
	end := top()
	if end <= start {
		t.Fatalf("conversation two did not move down: from %d to %d", start, end)
	}
	if moving <= start || moving >= end {
		t.Errorf("60 ms after a conversation came, the next section is at %d, want on its way from %d to %d", moving, start, end)
	}
}
