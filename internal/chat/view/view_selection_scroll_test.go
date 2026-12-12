//go:build miya_selection_patch || miya_mobile_patch

package view

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
)

// Exercise the same virtual list and Markdown selection as a conversation.
// Keep the pointer still at the edge so a single move must scroll many lines.
func TestReplySelectionScrollsAcrossScreens(t *testing.T) {
	for _, up := range []bool{false, true} {
		t.Run(fmt.Sprintf("up=%t", up), func(t *testing.T) {
			testReplySelectionScroll(t, up, false)
		})
	}
}

func testReplySelectionScroll(t *testing.T, up, touch bool) {
	t.Helper()
	var lines []string
	for i := range 64 {
		lines = append(lines, fmt.Sprintf("A paragraph %02d ends here", i))
	}
	host := newSnapshotHost(model.Thread{ID: 1, HistoryLoaded: true, Messages: []model.Message{
		{ID: 1, Role: "assistant", Content: strings.Join(lines, "\n\n"), Status: "completed"},
	}})
	v := NewConversationView(host)
	v.Mobile = touch
	if touch {
		v.BottomInset = 100
	}
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			v.MessageList(host.ViewThread)
		})
	}, 390, 500)
	tt.Frame()
	list := v.ListFor(1)
	if !up {
		list.ScrollTo(0, style.Start)
	}
	tt.Advance(time.Second)
	anchor, middle := 1, 24
	box := list.el.Bounds()
	edge := ui.Point{X: 260, Y: box.Y + box.H - v.BottomInset - 3}
	if up {
		anchor, middle = 62, 39
		edge = ui.Point{X: 24, Y: box.Y + 3}
	}
	r, ok := tt.Find(lines[anchor])
	if !ok || !box.Contains(ui.Point{X: r.X + 3, Y: r.Y + r.H/2}) {
		t.Fatalf("anchor missing: %v, list %v", r, box)
	}
	at := ui.Point{X: r.X + 3, Y: r.Y + r.H/2}
	if touch {
		tt.FingerDown(at)
		tt.Advance(600 * time.Millisecond)
		tt.FingerUp(at)
		if menu, _ := tt.EditMenu(); len(menu) == 0 {
			t.Fatal("long press did not select the first word")
		}
		knob := ui.Point{X: r.X + 11, Y: r.Y + r.H + 4}
		if up {
			knob = ui.Point{X: r.X, Y: r.Y - 4}
		}
		tt.FingerDown(knob)
		tt.FingerMove(edge)
		if _, shown := tt.Magnifier(); !shown {
			t.Fatal("missed the selection handle")
		}
	} else {
		tt.Press(at, 0)
		tt.MoveTo(edge)
	}
	for range 35 {
		tt.Advance(17 * time.Millisecond)
	}
	if touch {
		tt.FingerUp(edge)
	} else {
		tt.Release(edge)
	}
	after, _ := tt.Find(lines[anchor])
	if (!up && after.Y+r.H >= box.Y) || (up && after.Y <= box.Y+box.H) {
		t.Fatalf("drag did not move anchor off screen: %v -> %v", r, after)
	}
	tt.Advance(300 * time.Millisecond)
	if stop, _ := tt.Find(lines[anchor]); stop.Y != after.Y {
		t.Errorf("scroll continued after release: %v -> %v", after, stop)
	}
	if !tt.Command("copy") {
		t.Fatal("copy unavailable after releasing the selection")
	}
	got := tt.Clipboard()
	// Check the entire span between the offscreen anchor and the new page.
	for i := min(anchor, middle) + 1; i < max(anchor, middle); i++ {
		if !strings.Contains(got, lines[i]) {
			t.Fatalf("missing %q in copied selection: %q", lines[i], got)
		}
	}
}
