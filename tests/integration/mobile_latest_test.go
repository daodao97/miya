//go:build miya_mobile_patch

package integration

import (
	"fmt"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
)

func flingMobileHistory(t *testing.T, tt *ui.Tester) {
	t.Helper()
	tt.FingerDown(ui.Point{X: 160, Y: 250})
	for i := 1; i <= 8; i++ {
		tt.Advance(15 * time.Millisecond)
		tt.FingerMove(ui.Point{X: 160, Y: float32(250 + 35*i)})
	}
	tt.FingerUp(ui.Point{X: 160, Y: 530})
	tt.Advance(250 * time.Millisecond)
	if !tt.FingersMoving() {
		t.Fatal("expected a list still moving after the swipe")
	}
}

func TestMobileLatestDuringFling(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprintf("dark=%v", dark), func(t *testing.T) {
			m := testMobileApp()
			th := m.State.Projects[0].Threads[0]
			th.HistoryLoaded = true
			for i := range 32 {
				th.Messages = append(th.Messages,
					model.Message{ID: 2*i + 1, Role: "user", Content: fmt.Sprintf("提问 %02d", i)},
					model.Message{ID: 2*i + 2, Role: "assistant", Kind: "agentMessage", Content: fmt.Sprintf("回复 %02d，测试消息滚动。", i), Status: "completed"},
				)
			}
			m.OpenThread(th)
			m.ShowThread(th)
			tt := ui.NewTester(m.ViewRoot, 390, 844)
			defer tt.Close()
			tt.SetDark(dark)
			setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
			list := m.View.ListFor(th.ID)
			const latest = "↓ Latest"
			checkEnd := func() {
				t.Helper()
				tt.Advance(time.Second)
				if _, shown := tt.AccessNamed(latest); shown || !list.AtEnd() {
					t.Fatalf("at end = %v, Latest visible = %v", list.AtEnd(), shown)
				}
				last := th.Messages[len(th.Messages)-1].Content
				if r, ok := tt.Find(last); !ok || r.Y < 0 || r.Y+r.H > 844-34-88 {
					t.Fatalf("last message %q is missing or under the composer: %v", last, r)
				}
			}
			checkEnd()
			flingMobileHistory(t, tt)
			button, ok := tt.AccessNamed(latest)
			if !ok || list.AtEnd() {
				t.Fatal("Latest should be available while reading history")
			}
			saveMobileNativeSnapshot(t, tt, fmt.Sprintf("latest-visible-dark-%v", dark))
			r := button.Bounds
			at := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
			tt.FingerDown(at)
			tt.Advance(60 * time.Millisecond)
			tt.FingerUp(at)
			checkEnd()
			saveMobileNativeSnapshot(t, tt, fmt.Sprintf("latest-hidden-dark-%v", dark))
			th.Messages = append(th.Messages, model.Message{ID: 65, Role: "user", Content: "继续跟随新消息"})
			m.ShowThread(th)
			checkEnd()
		})
	}
}

func TestMobileTapInsideFlingStillStopsWithoutClicking(t *testing.T) {
	clicked := false
	scroll := ui.NewScrollState()
	tt := ui.NewTester(func() {
		ui.ScrollView().TrackScroll(scroll).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.ButtonBase().Style(s.Width(s.Fill), s.Height(4000), s.NoShrink(true)).OnClick(func() { clicked = true })
		})
	}, 390, 844)
	defer tt.Close()
	tt.Scroll(ui.Point{X: 160, Y: 300}, 0, 2500)
	flingMobileHistory(t, tt)
	p := ui.Point{X: 160, Y: 300}
	tt.FingerDown(p)
	tt.FingerUp(p)
	stopped := scroll.Y()
	tt.Advance(200 * time.Millisecond)
	if clicked || stopped <= 0 || scroll.Y() != stopped {
		t.Fatalf("tap should only stop the fling: clicked=%v y=%v -> %v", clicked, stopped, scroll.Y())
	}
	tt.FingerDown(p)
	tt.FingerUp(p)
	if !clicked {
		t.Fatal("stationary button did not receive the next tap")
	}
}
