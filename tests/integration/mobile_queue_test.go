package integration

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
)

func TestMobileQueueStaysSteadyDuringStreaming(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			m := testMobileApp()
			th := m.State.Projects[0].Threads[0]
			th.Busy, th.HistoryLoaded = true, true
			th.StartedAtMs = time.Now().Add(-time.Minute).UnixMilli()
			th.Messages = []model.Message{{ID: 1, Role: "assistant", Content: "正在检查构建结果"}}
			m.OpenThread(th)
			m.ShowThread(th)
			tt := ui.NewTester(m.ViewRoot, 390, 844)
			tt.SetDark(theme == "dark")
			tt.SetLocale("zh-Hans")
			defer tt.SetLocale("en")
			setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
			tt.Frame()
			th.Queue = []model.QueuedMessage{{ID: 2, SendRequest: model.SendRequest{Text: "接下来加个测试"}}}
			m.ShowThread(th)
			tt.Frame()
			tt.Advance(time.Second)
			row, ok := tt.Find("接下来加个测试")
			if !ok {
				t.Fatal("queued message missing")
			}
			saveMobileNativeSnapshot(t, tt, "mobile-queue-"+theme)
			before := tt.Image()
			for i, chunk := range []string{"，", "已完成", "第一项", "检查。"} {
				th.Messages = []model.Message{{ID: 1, Role: "assistant", Content: th.Messages[0].Content + chunk}}
				m.ShowThread(th)
				tt.Frame()
				tt.Advance(60 * time.Millisecond)
				if got, ok := tt.Find("接下来加个测试"); !ok || got != row {
					t.Fatalf("queue moved on update %d: %v -> %v", i, row, got)
				}
				after := tt.Image()
				for y := int(row.Y); y < int(row.Y+row.H); y++ {
					for x := int(row.X); x < int(row.X+row.W); x++ {
						if before.RGBAAt(x, y) != after.RGBAAt(x, y) {
							t.Fatalf("queue flashed on update %d at (%d,%d)", i, x, y)
						}
					}
				}
			}
		})
	}
}

func TestMobileQueueFollowsQueueAndTurnChanges(t *testing.T) {
	m := testMobileApp()
	th := m.State.Projects[0].Threads[0]
	th.HistoryLoaded, th.Busy = true, true
	th.Queue = []model.QueuedMessage{{ID: 1, SendRequest: model.SendRequest{Text: "First request"}}}
	m.OpenThread(th)
	m.ShowThread(th)
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	tt.Frame()
	if _, ok := tt.Find("Steer queued message now"); !ok {
		t.Fatal("missing steer action during a turn")
	}
	update := func() {
		m.ShowThread(th)
		tt.Frame()
		tt.Advance(time.Second)
	}
	th.Queue = append(th.Queue, model.QueuedMessage{ID: 2, SendRequest: model.SendRequest{Text: "Second request"}})
	update()
	if !tt.HasText("2 messages queued") || !tt.HasText("Second request") {
		t.Fatal("new queued message or count missing")
	}
	th.Queue = th.Queue[1:]
	th.Busy, th.StopRequested = false, true
	update()
	if _, ok := tt.Find("Steer queued message now"); ok || tt.HasText("First request") || !tt.HasText("Second request") {
		t.Fatal("paused queue retained stale controls or messages")
	}
	if err := tt.Click("Continue sending"); err != nil || m.SendErr == "" {
		t.Fatalf("resume should attempt to send on a paused, disconnected queue: %v, %q", err, m.SendErr)
	}
	th.Queue = nil
	update()
	if tt.HasText("Continue sending") || tt.HasText("Second request") {
		t.Fatal("empty queue still visible")
	}
}
