package integration

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	"miya/internal/controller"
	"miya/internal/widgets"
)

func TestTurnStatusKeepsPositionAfterCompletion(t *testing.T) {
	for _, surface := range []string{"desktop", "phone-320", "phone-390"} {
		t.Run(surface, func(t *testing.T) {
			start := time.Now().Add(-10 * time.Second).UnixMilli()
			thread := model.Thread{ID: 1, ServerID: "s1", Title: "Status", TurnID: "current", Busy: true, HistoryLoaded: true, Loaded: true, StartedAtMs: start, Messages: []model.Message{
				{ID: 1, Role: "user", Content: "Earlier question", TurnID: "earlier"},
				{ID: 2, Role: "assistant", Content: "Earlier reply", TurnID: "earlier", StartedAtMs: 1000, CompletedAtMs: 4000},
				{ID: 3, Role: "user", Content: "Latest question", TurnID: "current"},
				{ID: 4, Role: "assistant", Content: "Latest reply", TurnID: "current", StartedAtMs: start},
			}}
			var tt *ui.Tester
			var setThread func(model.Thread)
			var pane *widgets.CollaborationPanel
			if surface == "desktop" {
				app, tester := testApp(t)
				tt = tester
				app.C.(*controller.Controller).SetReady(true)
				app.C.(*controller.Controller).SetStatus("")
				app.C.(*controller.Controller).CollaborationRemote = &model.CollaborationStatus{Version: 1}
				setThread = func(th model.Thread) {
					app.C.(*controller.Controller).SetThreads([]model.Thread{th})
					app.C.(*controller.Controller).SetActive(th.ID)
					app.C.(*controller.Controller).SetRevision(app.C.(*controller.Controller).Revision() + 1)
				}
				setThread(thread)
				pane, _, _ = app.CollaborationPane(thread)
			} else {
				m := testMobileApp()
				m.State.Collaboration = &model.CollaborationStatus{Version: 1}
				m.OpenThread(thread)
				setThread = func(th model.Thread) { m.State.Projects[0].Threads[0] = th; m.ShowThread(th) }
				setThread(thread)
				pane, _, _ = m.CollaborationPane()
				width := 390
				if surface == "phone-320" {
					width = 320
				}
				tt = ui.NewTester(m.ViewRoot, float32(width), 750)
			}
			pane.Loaded, pane.LoadedAt = true, time.Now()
			pane.Rows = []widgets.CollaborationTaskView{{ID: "review", Title: "Review", Agent: appmodel.AgentCodex}}
			pane.SetOpen(false)
			tt.Frame()
			tt.Frame()
			working := ""
			for _, text := range tt.Texts() {
				if strings.HasPrefix(text, "Working for ") {
					working = text
					break
				}
			}
			before, ok := tt.Find(working)
			if !ok || working == "" {
				t.Fatal("missing active status", tt.Texts())
			}
			toggleBefore, ok := tt.Find("Agent tasks (1)")
			if !ok {
				t.Fatal("missing task toggle")
			}
			saveMobileNativeSnapshot(t, tt, "turn-status-working-"+surface)
			thread.Busy, thread.CompletedAtMs = false, start+10000
			thread.Messages = append([]model.Message(nil), thread.Messages...)
			thread.Messages[3].CompletedAtMs = thread.CompletedAtMs
			thread.Messages = append(thread.Messages, model.Message{ID: 5, Role: "tool", Kind: "diff", TurnID: "current", Content: "+one\n+two\n-old"})
			setThread(thread)
			tt.Frame()
			tt.Frame()
			// The status crosses to its new text; measure where it settles.
			tt.Advance(time.Second)
			after, ok := tt.Find("Worked for 10s")
			if !ok {
				t.Fatal("missing completed status", tt.Texts())
			}
			toggleAfter, ok := tt.Find("Agent tasks (1)")
			if !ok {
				t.Fatal("task toggle disappeared")
			}
			toggleMoved := toggleBefore != toggleAfter
			if runtime.GOOS != "darwin" && surface != "desktop" {
				// Linux default sans-serif (DejaVu Sans) is wider than iOS SF Pro,
				// which can nudge the trailing mobile toggle horizontally on 320/390px rows.
				toggleMoved = toggleBefore.Y != toggleAfter.Y || toggleBefore.H != toggleAfter.H
			}
			if before.X != after.X || before.Y != after.Y || before.H != after.H || toggleMoved {
				t.Fatalf("status or toggle moved: %v / %v; %v / %v", before, after, toggleBefore, toggleAfter)
			}
			count := 0
			for _, text := range tt.Texts() {
				if text == "Worked for 10s" {
					count++
				}
			}
			// The latest duration is shown once. Historical timing remains in the list.
			if count != 1 || !tt.HasText("Worked for 3s") {
				t.Fatal("duplicate latest duration or missing historical timing", tt.Texts())
			}
			if tt.HasText(working) {
				t.Fatal("active status survived completion")
			}
			for _, label := range []string{"+2", "−1"} {
				r, ok := tt.Find(label)
				if !ok || r.X < after.X+after.W || r.X+r.W > toggleAfter.X {
					t.Fatalf("diff is not after elapsed time: %s %v / %v", label, r, after)
				}
				if middle := after.Y + after.H/2; middle < r.Y || middle > r.Y+r.H {
					t.Fatalf("diff is not on the status row: %s %v / %v", label, r, after)
				}
			}
			if surface == "desktop" {
				for _, label := range []string{"Copy response", "Hand off to a new conversation"} {
					r, ok := tt.Find(label)
					if middle := after.Y + after.H/2; !ok || middle < r.Y || middle > r.Y+r.H {
						t.Fatalf("%s stayed below the response: %v / %v", label, r, after)
					}
				}
			}
			tt.Advance(time.Second)
			tt.Frame()
			if !tt.HasText("Worked for 10s") {
				t.Fatalf("completed duration kept counting: %v", tt.Texts())
			}
			saveMobileNativeSnapshot(t, tt, "turn-status-worked-"+surface)
			if err := tt.Click("Agent tasks (1)"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			popup, ok := tt.Find("Agent tasks")
			if !ok || !pane.Open || popup.Y+popup.H > toggleAfter.Y-7 || popup.X < 0 || popup.Y < 0 {
				t.Fatalf("task popover did not open above its button: popup=%v toggle=%v", popup, toggleAfter)
			}
			if root := tt.Image().Bounds(); popup.X+popup.W > float32(root.Dx()) {
				t.Fatalf("task popover exceeds viewport: %v / %v", popup, root)
			}
			if r, _ := tt.Find("Agent tasks (1)"); r != toggleAfter {
				t.Fatalf("popover displaced status/composer: %v / %v", r, toggleAfter)
			}
			saveMobileNativeSnapshot(t, tt, "agent-task-popover-"+surface)
			tt.ClickAt(ui.Point{X: 1, Y: 1})
			tt.Frame()
			if pane.Open || tt.HasText("Refresh") {
				t.Fatal("outside press did not dismiss tasks")
			}
			if err := tt.Click("Agent tasks (1)"); err != nil {
				t.Fatal(err)
			}
			tt.Key(0, ui.KeyEscape)
			tt.Frame()
			if pane.Open {
				t.Fatal("Escape did not dismiss tasks")
			}
		})
	}
}

func TestAgentTaskPopoverStaysSteadyDuringLiveTurn(t *testing.T) {
	for _, surface := range []string{"desktop", "phone-390"} {
		t.Run(surface, func(t *testing.T) {
			start := time.Now().Add(-10 * time.Second).UnixMilli()
			thread := model.Thread{ID: 1, ServerID: "s1", Title: "Status", TurnID: "current", Busy: true, HistoryLoaded: true, Loaded: true, StartedAtMs: start, Messages: []model.Message{
				{ID: 1, Role: "user", Content: "Build it", TurnID: "current"},
				{ID: 2, Role: "assistant", Content: "Working on it", TurnID: "current", StartedAtMs: start},
			}}
			var tt *ui.Tester
			var setThread func(model.Thread)
			var setDark func()
			var pane *widgets.CollaborationPanel
			if surface == "desktop" {
				app, tester := testApp(t)
				tt = tester
				app.C.(*controller.Controller).SetReady(true)
				app.C.(*controller.Controller).SetStatus("")
				app.C.(*controller.Controller).CollaborationRemote = &model.CollaborationStatus{Version: 1}
				setThread = func(th model.Thread) {
					app.C.(*controller.Controller).SetThreads([]model.Thread{th})
					app.C.(*controller.Controller).SetActive(th.ID)
					app.C.(*controller.Controller).SetRevision(app.C.(*controller.Controller).Revision() + 1)
				}
				setDark = func() {
					app.Appearance = "dark"
					app.Bump()
					tt.SetDark(true)
				}
				setThread(thread)
				pane, _, _ = app.CollaborationPane(thread)
			} else {
				m := testMobileApp()
				m.State.Collaboration = &model.CollaborationStatus{Version: 1}
				m.OpenThread(thread)
				setThread = func(th model.Thread) { m.State.Projects[0].Threads[0] = th; m.ShowThread(th) }
				setDark = func() { tt.SetDark(true) }
				setThread(thread)
				pane, _, _ = m.CollaborationPane()
				tt = ui.NewTester(m.ViewRoot, 390, 750)
			}
			task := widgets.CollaborationTaskView{
				ID:        "review",
				Title:     "Review changes",
				Agent:     appmodel.AgentCodex,
				Workspace: "/workspace/project",
				State:     "running",
				Revision:  1,
				Progress:  "Inspecting files",
			}
			pane.Loaded, pane.LoadedAt = true, time.Now()
			pane.Rows = []widgets.CollaborationTaskView{task}
			pane.Details[task.ID] = task
			pane.SetOpen(false)
			tt.Frame()
			tt.Frame()

			if err := tt.Click("Agent tasks (1)"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)

			popupRect := func() ui.Rect {
				t.Helper()
				r, ok := tt.Find("Agent tasks")
				if !ok {
					t.Fatalf("task popover disappeared: %v", tt.Texts())
				}
				return r
			}
			sample := func(r ui.Rect) [2]uint32 {
				img := tt.Image()
				c1 := img.RGBAAt(int(r.X)+6, int(r.Y)+6)
				c2 := img.RGBAAt(int(r.X+r.W)-6, int(r.Y+r.H)-6)
				pack := func(a, b, c, d uint8) uint32 {
					return uint32(a)<<24 | uint32(b)<<16 | uint32(c)<<8 | uint32(d)
				}
				return [2]uint32{pack(c1.R, c1.G, c1.B, c1.A), pack(c2.R, c2.G, c2.B, c2.A)}
			}
			baseRect := popupRect()
			basePixels := sample(baseRect)
			assertSteady := func(reason string) {
				t.Helper()
				for _, dt := range []time.Duration{0, 30 * time.Millisecond, 60 * time.Millisecond} {
					if dt == 0 {
						tt.Frame()
					} else {
						tt.Advance(dt)
					}
					if !pane.Open {
						t.Fatalf("popover closed during %s", reason)
					}
					r := popupRect()
					if r != baseRect {
						t.Fatalf("popover jumped during %s: got %v, want %v", reason, r, baseRect)
					}
					if got := sample(r); got != basePixels {
						t.Fatalf("popover flashed during %s (dt=%v): got %x, want %x", reason, dt, got, basePixels)
					}
				}
			}

			// 1. Live 1-second busy tick while the popover is open.
			tt.Advance(time.Second)
			assertSteady("busy tick")
			saveMobileNativeSnapshot(t, tt, "agent-task-live-"+surface+"-light")

			// 2. Streaming text updates on the conversation thread.
			thread.Messages = append([]model.Message(nil), thread.Messages...)
			thread.Messages[1].Content = "Working on it, streaming more tokens…"
			setThread(thread)
			assertSteady("streaming update")

			// 3. Another streaming update + another 1-second busy tick.
			thread.Messages = append([]model.Message(nil), thread.Messages...)
			thread.Messages[1].Content = "Working on it, streaming even more tokens…"
			setThread(thread)
			tt.Advance(time.Second)
			assertSteady("streaming + busy tick")

			// 4. Turn completion while popover remains open.
			thread.Busy = false
			thread.CompletedAtMs = start + 12000
			thread.Messages = append([]model.Message(nil), thread.Messages...)
			thread.Messages[1].CompletedAtMs = thread.CompletedAtMs
			setThread(thread)
			assertSteady("turn completion")

			// 5. Open task detail and verify streaming/busy updates keep detail steady too.
			if err := tt.Click("Review changes"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)
			baseRect = popupRect()
			basePixels = sample(baseRect)
			thread.Busy = true
			thread.CompletedAtMs = 0
			setThread(thread)
			assertSteady("detail view busy update")
			tt.Advance(time.Second)
			assertSteady("detail view busy tick")

			setDark()
			t.Cleanup(func() { widgets.ApplyDesktopPalette(false) })
			tt.Frame()
			tt.Advance(time.Second)
			saveMobileNativeSnapshot(t, tt, "agent-task-live-"+surface+"-dark")
		})
	}
}
