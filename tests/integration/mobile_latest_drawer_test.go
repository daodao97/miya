package integration

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
)

func TestMobileLatestWorksAfterDrawerRoundTrips(t *testing.T) {
	const latest = "↓ Latest"
	makeThread := func(id int, serverID, title string) model.Thread {
		return model.Thread{
			ID:            id,
			ServerID:      serverID,
			Title:         title,
			HistoryLoaded: true,
			Messages: []model.Message{
				{ID: id*100 + 1, Role: "user", Content: "提问 " + title},
				{ID: id*100 + 2, Role: "assistant", Kind: "agentMessage", Status: "completed",
					StartedAtMs: 1000, CompletedAtMs: 796000,
					Content: strings.Repeat("**关键观察**\n\n- 抽查近 24h 最新样本状态。\n- 所有指标均保持稳定。\n\n", 14) + "最后一行：" + title},
			},
		}
	}
	stepFrames := func(tt *ui.Tester, d time.Duration) {
		for elapsed := time.Duration(0); elapsed < d; elapsed += 20 * time.Millisecond {
			tt.Advance(20 * time.Millisecond)
		}
	}
	tapLatest := func(t *testing.T, tt *ui.Tester, listAtEnd func() bool, lastLine string) {
		t.Helper()
		btn, ok := tt.Find(latest)
		if !ok || listAtEnd() {
			t.Fatalf("expected Latest button after scrolling up: found=%v atEnd=%v", ok, listAtEnd())
		}
		at := btn.Center()
		tt.FingerDown(at)
		tt.Advance(60 * time.Millisecond)
		tt.FingerUp(at)
		stepFrames(tt, 600*time.Millisecond)
		if _, shown := tt.AccessNamed(latest); shown || !listAtEnd() {
			t.Fatalf("Latest did not scroll to end and hide: atEnd=%v shown=%v", listAtEnd(), shown)
		}
		if !tt.HasText(lastLine) {
			t.Fatalf("missing last line %q after tapping Latest", lastLine)
		}
	}

	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprintf("dark=%v", dark), func(t *testing.T) {
			m := testMobileApp()
			m.State.BotsSupported = true
			m.Router().Transition = ui.PageSlide
			t1 := makeThread(1, "s1", "巡查任务一")
			t2 := makeThread(2, "s2", "巡查任务二")
			t3 := makeThread(3, "s3", "巡查任务三")
			m.State.Projects[0].Threads = []model.Thread{t1, t2, t3}

			tt := ui.NewTester(m.ViewRoot, 390, 844)
			defer tt.Close()
			tt.SetDark(dark)
			setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
			stepFrames(tt, 300*time.Millisecond)

			// 1. Open Thread 1 and leave it scrolled up.
			m.OpenThread(t1)
			m.ShowThread(t1)
			stepFrames(tt, 600*time.Millisecond)
			tt.Scroll(ui.Point{X: 160, Y: 300}, 0, -600)
			stepFrames(tt, 300*time.Millisecond)
			if _, shown := tt.AccessNamed(latest); !shown || m.View.ListFor(t1.ID).AtEnd() {
				t.Fatal("expected Latest while reading earlier lines in Thread 1")
			}

			// 2. Visit /settings then open Thread 2. No duplicate /thread page
			// may linger and clobber Footer or ListFor.
			m.OpenDrawerPage("/settings")
			stepFrames(tt, 600*time.Millisecond)
			m.OpenThread(t2)
			m.ShowThread(t2)
			stepFrames(tt, 600*time.Millisecond)
			if hist := m.Router().History(); len(hist) != 2 || hist[1] != "/thread" {
				t.Fatalf("unexpected drawer history after /settings -> /thread: %v", hist)
			}
			if _, shown := tt.AccessNamed(latest); shown || !m.View.ListFor(t2.ID).AtEnd() {
				t.Fatalf("Thread 2 opened with stuck Latest: atEnd=%v shown=%v", m.View.ListFor(t2.ID).AtEnd(), shown)
			}
			tt.Scroll(ui.Point{X: 160, Y: 300}, 0, -600)
			stepFrames(tt, 300*time.Millisecond)
			tapLatest(t, tt, m.View.ListFor(t2.ID).AtEnd, "最后一行：巡查任务二")

			// 3. Visit /bots (which clears m.Open on idle), then open Thread 3.
			m.OpenDrawerPage("/bots")
			stepFrames(tt, 600*time.Millisecond)
			m.OpenThread(t3)
			m.ShowThread(t3)
			stepFrames(tt, 600*time.Millisecond)
			if m.Open != t3.ID || m.Router().Path() != "/thread" {
				t.Fatalf("opening Thread 3 from /bots failed: open=%d path=%q", m.Open, m.Router().Path())
			}
			if _, shown := tt.AccessNamed(latest); shown || !m.View.ListFor(t3.ID).AtEnd() {
				t.Fatalf("Thread 3 opened with stuck Latest after /bots: atEnd=%v shown=%v", m.View.ListFor(t3.ID).AtEnd(), shown)
			}
			tt.Scroll(ui.Point{X: 160, Y: 300}, 0, -600)
			stepFrames(tt, 300*time.Millisecond)
			saveMobileNativeSnapshot(t, tt, fmt.Sprintf("latest-drawer-roundtrip-visible-dark-%v", dark))
			tapLatest(t, tt, m.View.ListFor(t3.ID).AtEnd, "最后一行：巡查任务三")
			saveMobileNativeSnapshot(t, tt, fmt.Sprintf("latest-drawer-roundtrip-end-dark-%v", dark))

			// 4. Push a child page (/desktop) over /thread, then jump to Thread 1.
			// Leaving a child page for /thread must drop the old /thread page.
			m.Router().Push("/desktop")
			stepFrames(tt, 600*time.Millisecond)
			m.OpenThread(t1)
			m.ShowThread(t1)
			stepFrames(tt, 600*time.Millisecond)
			if hist := m.Router().History(); len(hist) != 2 || hist[1] != "/thread" {
				t.Fatalf("unexpected history after /desktop -> /thread: %v", hist)
			}
			if _, shown := tt.AccessNamed(latest); shown || !m.View.ListFor(t1.ID).AtEnd() {
				t.Fatalf("Thread 1 opened with stuck Latest after /desktop: atEnd=%v shown=%v", m.View.ListFor(t1.ID).AtEnd(), shown)
			}
			tt.Scroll(ui.Point{X: 160, Y: 300}, 0, -600)
			stepFrames(tt, 300*time.Millisecond)
			tapLatest(t, tt, m.View.ListFor(t1.ID).AtEnd, "最后一行：巡查任务一")
		})
	}
}
