package integration

import (
	"fmt"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
)

func TestMobileLatestHidesOnSwipeToEnd(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprintf("dark=%v", dark), func(t *testing.T) {
			m := testMobileApp()
			th := m.State.Projects[0].Threads[0]
			th.HistoryLoaded = true
			const last = "本次优化已正式生效，所有任务已恢复正常运行。"
			th.Messages = []model.Message{
				{ID: 1, Role: "user", Content: "查看今天的任务"},
				{ID: 2, Role: "assistant", Kind: "agentMessage", Status: "completed",
					StartedAtMs: 1000, CompletedAtMs: 412000,
					Content: strings.Repeat("检查任务运行情况。\n\n", 18) + "**验证通过**\n\n- 服务正常\n- 队列已清空\n\n" + last},
			}
			m.OpenThread(th)
			m.ShowThread(th)
			tt := ui.NewTester(m.ViewRoot, 393, 852)
			defer tt.Close()
			tt.SetDark(dark)
			setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
			tt.Advance(time.Second)
			list := m.View.ListFor(th.ID)
			const latest = "↓ Latest"
			tt.Scroll(ui.Point{X: 160, Y: 300}, 0, -200)
			tt.Advance(time.Second)
			if _, shown := tt.AccessNamed(latest); !shown || list.AtEnd() {
				t.Fatal("expected Latest while reading history")
			}
			tt.FingerDown(ui.Point{X: 160, Y: 520})
			tt.FingerMove(ui.Point{X: 160, Y: 500})
			tt.FingerMove(ui.Point{X: 160, Y: 300})
			// Check the frame that reaches the end, before lifting the finger.
			if _, shown := tt.AccessNamed(latest); shown || !list.AtEnd() {
				t.Fatalf("at end = %v, Latest visible = %v", list.AtEnd(), shown)
			}
			saveMobileNativeSnapshot(t, tt, fmt.Sprintf("latest-swipe-end-dark-%v", dark))
			tt.FingerUp(ui.Point{X: 160, Y: 300})
			tt.Advance(time.Second)
			if _, shown := tt.AccessNamed(latest); shown || !list.AtEnd() || !tt.HasText(last) {
				t.Fatal("expected the last paragraph without Latest after release")
			}
		})
	}
}

func TestMobileLatestTapInLongReply(t *testing.T) {
	for _, mode := range []string{"light", "dark", "keyboard"} {
		t.Run(mode, func(t *testing.T) {
			m := testMobileApp()
			th := m.State.Projects[0].Threads[0]
			th.HistoryLoaded = true
			const latest = "↓ Latest"
			const last = "以上为本次任务的全部结果。"
			th.Messages = []model.Message{
				{ID: 1, Role: "user", Content: "查看最近的任务记录"},
				{ID: 2, Role: "assistant", Kind: "agentMessage", Status: "completed",
					StartedAtMs: 1000, CompletedAtMs: 102000,
					Content: strings.Repeat("**服务健康状态**\n\n- 检查任务运行情况。\n- 所有服务均已恢复正常。\n\n", 14) + last},
			}
			m.OpenThread(th)
			m.ShowThread(th)
			tt := ui.NewTester(m.ViewRoot, 393, 852)
			defer tt.Close()
			tt.SetDark(mode == "dark")
			setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
			tt.Advance(time.Second)
			list := m.View.ListFor(th.ID)
			if mode == "keyboard" {
				if err := pressMobileComposer(tt); err != nil {
					t.Fatal(err)
				}
				setSafeInsets(tt, safeInsets{Top: 59, Bottom: 296})
				tt.Advance(time.Second)
			}
			tt.Scroll(ui.Point{X: 160, Y: 300}, 0, -900)
			tt.Advance(time.Second)
			button, ok := tt.Find(latest)
			if !ok || list.AtEnd() {
				t.Fatal("expected Latest while reading the long reply")
			}
			saveMobileNativeSnapshot(t, tt, "latest-long-reply-"+mode)
			at := button.Center()
			outside := ui.Point{X: at.X, Y: at.Y - 60}
			tt.FingerDown(at)
			tt.FingerMove(outside)
			tt.FingerUp(outside)
			if list.AtEnd() {
				t.Fatal("releasing outside Latest should cancel the jump")
			}

			tt.FingerDown(at)
			tt.Advance(60 * time.Millisecond)
			if mode == "keyboard" {
				if !tt.Focused("Message") {
					t.Fatal("pressing Latest dismissed the keyboard before release")
				}
			} else {
				// Drift past the pan threshold but stay within the button.
				at.Y += 10
				tt.FingerMove(at)
			}
			tt.FingerUp(at)
			tt.Advance(time.Second)
			if _, shown := tt.AccessNamed(latest); shown || !list.AtEnd() {
				t.Fatalf("at end=%v, Latest visible=%v", list.AtEnd(), shown)
			}
			end, found := tt.Find(last)
			footer, hasFooter := tt.Find("Copy response")
			if !found || !hasFooter || end.Y < 0 || end.Y+end.H > footer.Y {
				t.Fatalf("last line should be visible above the footer: line=%v, footer=%v", end, footer)
			}
			saveMobileNativeSnapshot(t, tt, "latest-long-reply-end-"+mode)
		})
	}
}

func TestMobileUserMessageBlankSpaceKeepsVerticalScroll(t *testing.T) {
	for _, width := range []int{320, 390} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			m := testMobileApp()
			th := m.State.Projects[0].Threads[0]
			th.HistoryLoaded = true
			for i := 0; i < 40; i++ {
				th.Messages = append(th.Messages, model.Message{ID: i + 1, Role: "user", Content: fmt.Sprintf("消息 %02d", i)})
			}
			m.OpenThread(th)
			m.ShowThread(th)
			m.Draft = "保留草稿"
			tt := ui.NewTester(m.ViewRoot, float32(width), 750)
			setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
			tt.Frame()
			list := m.View.ListFor(th.ID)
			list.ScrollTo(20, s.Center)
			tt.Frame()
			bubble, ok := tt.Find("消息 20")
			if !ok || bubble.X < 80 {
				t.Fatalf("short message has no left blank space: %v", bubble)
			}
			x, y := float32(60), bubble.Y+bubble.H/2
			tt.Press(ui.Point{X: x, Y: y}, 0)
			tt.MoveTo(ui.Point{X: x, Y: y - 40})
			tt.Frame()
			if m.DrawerDragging || m.DrawerOffset.X != 0 || m.Menu {
				t.Fatal("vertical movement in message whitespace was captured by the drawer")
			}
			// Native touch scrolling delivers precise scroll events after
			// the press yields; exercise both directions at the same origin.
			tt.Scroll(ui.Point{X: x, Y: y}, 0, -100)
			moved, ok := tt.Find("消息 20")
			if !ok || moved.Y < bubble.Y+50 {
				t.Fatalf("blank space did not scroll toward earlier messages: before=%v after=%v", bubble, moved)
			}
			tt.Scroll(ui.Point{X: x, Y: y}, 0, 100)
			restored, ok := tt.Find("消息 20")
			if !ok || restored.Y != bubble.Y {
				t.Fatalf("blank space did not scroll back: before=%v after=%v", bubble, restored)
			}
			tt.Release(ui.Point{X: x, Y: y - 40})
			tt.Advance(time.Second)
			if m.Router().Path() != "/thread" || m.Open != th.ID || m.Menu || m.Draft != "保留草稿" {
				t.Fatal("scrolling changed the conversation, drawer or draft")
			}
			drag(tt, 8, float32(width)-40, y)
			if !m.Menu {
				t.Fatal("message scrolling disabled the drawer edge gesture")
			}
		})
	}
}

// Check the same row across both a timer tick and a fresh desktop response.
// The replacement label also verifies that the page still renders new data.
func checkMobileScrollOnRefresh(t *testing.T, tt *ui.Tester, label, updated string, refresh func()) {
	t.Helper()
	rowY := func(text string) float32 {
		t.Helper()
		row, ok := tt.Find(text)
		if !ok {
			t.Fatalf("missing row %q", text)
		}
		return row.Y
	}
	tt.Frame()
	top := rowY(label)
	tt.Scroll(ui.Point{X: 180, Y: 560}, 0, 320)
	scrolled := rowY(label)
	if scrolled >= top-250 {
		t.Fatalf("%q did not scroll: %v -> %v", label, top, scrolled)
	}
	tt.Advance(1100 * time.Millisecond)
	if y := rowY(label); y != scrolled {
		t.Errorf("timer moved %q: %v -> %v", label, scrolled, y)
	}
	refresh()
	tt.Frame()
	if y := rowY(updated); y != scrolled {
		t.Errorf("refresh moved %q: %v -> %v", updated, scrolled, y)
	}
	tt.Advance(800 * time.Millisecond) // Check again after row transitions settle.
	if y := rowY(updated); y != scrolled {
		t.Errorf("transition moved %q: %v -> %v", updated, scrolled, y)
	}
}
