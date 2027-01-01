package integration

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	"miya/internal/controller"
	desktopui "miya/internal/ui"
	"miya/internal/widgets"
)

func TestTiledPanesSplitActivateDragSwapAndClose(t *testing.T) {
	app, tt := testApp(t)
	c := app.C.(*controller.Controller)
	c.SetThreads([]model.Thread{
		{
			ID: 1, Agent: appmodel.AgentClaude, ServerID: "s1", Title: "Alpha task", HistoryLoaded: true,
			Messages: []model.Message{
				{ID: 1, Role: "user", Content: "Clone the test repos"},
				{ID: 2, Role: "assistant", Content: "Cloned both repositories cleanly.", Status: "completed"},
			},
		},
		{
			ID: 2, Agent: appmodel.AgentCodex, ServerID: "s2", Title: "Beta review", HistoryLoaded: true,
			Messages: []model.Message{
				{ID: 10, Role: "user", Content: "Check the split pane layout"},
				{ID: 11, Role: "assistant", Content: "Looks sharp and responsive.", Status: "completed"},
			},
		},
	})
	c.SetActive(1)
	app.Refresh()
	tt.Frame()

	// Split right with thread 2 -> enters multi-pane tiled workspace.
	app.SplitActivePane(desktopui.SplitHorizontal, 2)
	tt.Frame()
	tt.Advance(450 * time.Millisecond)

	if !tt.HasText("Alpha task") || !tt.HasText("Beta review") {
		t.Fatalf("both tiled pane headers should be visible: %q", tt.Texts())
	}
	if !tt.HasText("Cloned both repositories cleanly.") || !tt.HasText("Looks sharp and responsive.") {
		t.Fatalf("both tiled conversations should render simultaneously: %q", tt.Texts())
	}

	// Active and inactive tiled composers must share the same vertical height
	// so switching focus between panes never causes layout jumping.
	idleComposer, okIdle := tt.Find("Focus pane composer")
	activeSend, okSend := tt.Find("Send message")
	activeInput, okInput := tt.Find("Message Codex")
	if !okIdle || !okSend || !okInput {
		t.Fatalf("missing tiled composer bounds: idle=%v send=%v input=%v", okIdle, okSend, okInput)
	}
	// Active composer card spans from 9px above input to 7px below the 24px toolbar (+2px border).
	activeCardTop := activeInput.Y - 10
	activeCardBottom := activeSend.Y + activeSend.H + 8
	activeH := activeCardBottom - activeCardTop
	diff := activeH - idleComposer.H
	if diff < 0 {
		diff = -diff
	}
	if diff > 2.5 {
		t.Fatalf("active vs inactive tiled composer height mismatch (causes bounce on switch): active=%.2f inactive=%.2f diff=%.2f", activeH, idleComposer.H, diff)
	}

	// The right card must stay flush with its slot throughout both a drag
	// and a slide, without a second size animation clipping its composer.
	checkRightEdge := func() {
		t.Helper()
		if send, ok := tt.Find("Send message"); !ok || send.X != activeSend.X {
			t.Fatalf("tiled composer lagged behind sidebar: %v -> %v", activeSend, send)
		}
	}
	divider, ok := tt.Find("Resize sidebar")
	if !ok {
		t.Fatal("missing sidebar divider")
	}
	end := divider.Center()
	tt.PressButton(end, 0, 1)
	end.X += 64
	tt.MoveTo(end)
	checkRightEdge()
	tt.ReleaseButton(end, 0)

	// Hide sidebar so tt.Find locates the tiled pane headers directly.
	app.Sidebar = false
	app.Refresh()
	tt.Advance(64 * time.Millisecond)
	checkRightEdge()
	tt.Advance(time.Second)

	rAlpha, ok := tt.Find("Alpha task")
	if !ok {
		t.Fatalf("missing Alpha task header")
	}
	rBeta, ok := tt.Find("Beta review")
	if !ok {
		t.Fatalf("missing Beta review header")
	}
	if rAlpha.X >= rBeta.X {
		t.Fatalf("expected Alpha on left of Beta before drag: alpha=%+v beta=%+v", rAlpha, rBeta)
	}

	// Drag Alpha pane header across Beta pane -> live-swap their positions!
	start := ui.Point{X: rAlpha.X + 16, Y: rAlpha.Y + 8}
	overBeta := ui.Point{X: rBeta.X + 40, Y: rBeta.Y + 20}
	tt.Press(start, 0)
	tt.MoveTo(ui.Point{X: start.X + 12, Y: start.Y})
	tt.MoveTo(overBeta)
	tt.Frame()
	tt.Release(overBeta)
	tt.Advance(500 * time.Millisecond)

	rAlpha2, okA := tt.Find("Alpha task")
	rBeta2, okB := tt.Find("Beta review")
	if !okA || !okB {
		t.Fatalf("panes missing after drag-swap: alpha=%v beta=%v", okA, okB)
	}
	if rAlpha2.X <= rBeta2.X {
		t.Fatalf("expected Alpha swapped to right of Beta: alpha=%+v beta=%+v", rAlpha2, rBeta2)
	}

	// Clicking the left pane (Beta) activates thread 2.
	tt.ClickAt(ui.Point{X: rBeta2.X + 12, Y: rBeta2.Y + 8})
	tt.Frame()
	if app.C.Current().ID != 2 {
		t.Fatalf("clicking Beta pane should activate thread 2, got %d", app.C.Current().ID)
	}

	// Closing active pane collapses back to single-pane mode cleanly.
	app.CloseActivePane()
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if app.C.Current().ID != 1 {
		t.Fatalf("closing Beta pane should fall back to thread 1, got %d", app.C.Current().ID)
	}
}

// MIYA_SNAPSHOT=/tmp/miya-snap go test ./tests/integration -run TestTiledPanesSnapshot
// renders Light and Dark snapshots of both a 2x4 orchestrator grid and an
// asymmetric split tree for visual self-inspection.
func TestTiledPanesSnapshot(t *testing.T) {
	dir := os.Getenv("MIYA_SNAPSHOT")
	if dir == "" {
		t.Skip("set MIYA_SNAPSHOT")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name       string
		appearance string
		dark       bool
	}{
		{name: "light", appearance: "light", dark: false},
		{name: "dark", appearance: "dark", dark: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, tt := testApp(t)
			tt.Resize(1440, 860)
			t.Cleanup(func() { widgets.ApplyDesktopPalette(false) })
			app.Appearance = tc.appearance
			c := app.C.(*controller.Controller)
			c.SetThreads([]model.Thread{
				{
					ID: 1, Agent: appmodel.AgentClaude, ServerID: "s1", Title: "hi", HistoryLoaded: true,
					Messages: []model.Message{
						{ID: 1, Role: "user", Content: "帮我 clone 一下 euery 和 quiet-md 两个项目吧，都放在 test-project 目录下。"},
						{ID: 2, Role: "tool", Kind: "claudeTool", Content: "Bash\n{\"command\":\"mkdir -p ~/Projects/test-project && git clone ...\"}", Status: "completed"},
						{ID: 3, Role: "assistant", Content: "两个项目都已经克隆完成了，都放在 `/Users/sida/Projects/test-project/` 目录下：\n\n- `euery-clone` (282 MB)\n- `quiet-md-clone` (3.9 GB)\n\n两个都是干净的 Git 克隆副本，不会影响原来的项目。", Status: "completed"},
					},
				},
				{
					ID: 2, Agent: appmodel.AgentCodex, ServerID: "s2", Title: "测试一下这个模型哈哈", HistoryLoaded: true,
					Messages: []model.Message{
						{ID: 10, Role: "user", Content: "测试一下这个模型哈哈"},
						{ID: 11, Role: "assistant", Content: "你好！测试收到，一切正常。\n\n我可以帮你：\n- 读代码、查文件、改代码\n- 跑命令、调试、写测试\n\n有什么想试的，直接说就行。", Status: "completed"},
						{ID: 12, Role: "user", Content: "推理速度就是快"},
						{ID: 13, Role: "assistant", Content: "谢谢夸奖，速度快还得好用才行——有代码要看、要改，随时说。", Status: "completed"},
					},
				},
				{
					ID: 3, Agent: appmodel.AgentClaude, ServerID: "s3", Title: "Review uncommitted changes", Busy: true, HistoryLoaded: true,
					StartedAtMs: time.Now().Add(-8 * time.Second).UnixMilli(), LastOutputAtMs: time.Now().UnixMilli(),
					Messages: []model.Message{
						{ID: 20, Role: "user", Content: "Review my uncommitted changes for edge cases."},
						{ID: 21, Role: "assistant", Content: "Checking the binary split tree and drag-to-reorder transitions…", Status: "streaming"},
					},
				},
			})
			c.SetActive(1)
			app.ApplyPaneGrid(2, 4)
			app.Refresh()
			tt.Frame()
			tt.Advance(450 * time.Millisecond)

			writePNG(t, filepath.Join(dir, "tiled-2x4-"+tc.name+".png"), tt.Image())

			// Also capture an asymmetric split tree (left stacked 2 panes + right 2 full-height panes).
			app.ResetSinglePane()
			app.SplitActivePane(desktopui.SplitHorizontal, 2)
			app.SplitActivePane(desktopui.SplitHorizontal, 3)
			app.CyclePane(1) // back to first pane (thread 1)
			app.SplitActivePane(desktopui.SplitVertical, 0)
			app.CyclePane(-1) // focus top-left pane
			app.Refresh()
			tt.Frame()
			tt.Advance(450 * time.Millisecond)

			writePNG(t, filepath.Join(dir, "tiled-asym-"+tc.name+".png"), tt.Image())
		})
	}
}

func writePNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func TestDelegationAutoSplitsMasterDetailAndRespectsDismissal(t *testing.T) {
	app, tt := testApp(t)
	tt.Resize(1440, 860)
	c := app.C.(*controller.Controller)
	c.CollaborationRemote = &model.CollaborationStatus{Version: 1, Revision: 1, Operations: []string{"list_tasks"}}

	sub1 := model.Thread{
		ID: 101, Agent: appmodel.AgentCodex, ServerID: "sub-1", ExecutionID: "task-1",
		Title: "Audit split-pane layout", Busy: true, HistoryLoaded: true,
		StartedAtMs: time.Now().Add(-6 * time.Second).UnixMilli(),
		Messages: []model.Message{
			{ID: 1, Role: "user", Content: "Audit split-pane edge cases"},
			{ID: 2, Role: "assistant", Content: "Inspecting binary split tree and resize bounds…", Status: "streaming"},
		},
	}
	sub2 := model.Thread{
		ID: 102, Agent: appmodel.AgentClaude, ServerID: "sub-2", ExecutionID: "task-2",
		Title: "Verify dark theme contrast", Busy: true, HistoryLoaded: true,
		StartedAtMs: time.Now().Add(-3 * time.Second).UnixMilli(),
		Messages: []model.Message{
			{ID: 10, Role: "user", Content: "Check light and dark contrast tokens"},
			{ID: 11, Role: "assistant", Content: "Checking TileTray and TileFocusBorder ratios…", Status: "streaming"},
		},
	}
	ref1 := c.ThreadRef(sub1).URL()
	ref2 := c.ThreadRef(sub2).URL()
	mainThread := model.Thread{
		ID: 1, Agent: appmodel.AgentClaude, ServerID: "main-1", Title: "Ship tiled orchestrator", Busy: true, HistoryLoaded: true,
		Messages: []model.Message{
			{ID: 1, Role: "user", Content: "Delegate audit and contrast checks in parallel."},
			{ID: 2, Role: "assistant", Content: "Launching two parallel subtasks now.", Delegations: []model.DelegationCard{
				{TaskID: "task-1", Title: sub1.Title, Agent: "Codex", Thread: ref1, State: "running"},
				{TaskID: "task-2", Title: sub2.Title, Agent: "Claude Code", Thread: ref2, State: "running"},
			}},
		},
	}
	otherThread := model.Thread{
		ID: 2, Agent: appmodel.AgentCodex, ServerID: "other-1", Title: "Unrelated chat", HistoryLoaded: true,
		Messages: []model.Message{{ID: 30, Role: "user", Content: "Quick question"}},
	}

	c.SetThreads([]model.Thread{mainThread, sub1, sub2, otherThread})
	app.SelectThread(mainThread)
	tt.Frame()
	tt.Advance(450 * time.Millisecond)

	// Main conversation stays focused on the left (wider primary column),
	// while both delegated subtasks appear stacked on the right.
	if app.C.Current().ID != mainThread.ID {
		t.Fatalf("delegation auto-split must keep focus on main conversation 1, got %d", app.C.Current().ID)
	}
	if !tt.HasText("Inspecting binary split tree and resize bounds…") || !tt.HasText("Checking TileTray and TileFocusBorder ratios…") {
		t.Fatalf("expected both delegated subtask panes visible simultaneously: %q", tt.Texts())
	}
	if !tt.HasText("Subtask") {
		t.Fatalf("expected subtle Subtask badge on delegated panes: %q", tt.Texts())
	}

	// Verify master (left) is wider than secondary (right) and subtasks stack vertically.
	app.Sidebar = false
	app.Refresh()
	tt.Advance(time.Second)
	rMain, okM := tt.Find("Ship tiled orchestrator")
	rSub1, okS1 := tt.Find("Audit split-pane layout")
	rSub2, okS2 := tt.Find("Verify dark theme contrast")
	if !okM || !okS1 || !okS2 {
		t.Fatalf("missing panes: main=%v sub1=%v sub2=%v", okM, okS1, okS2)
	}
	if rMain.X >= rSub1.X || rSub1.Y >= rSub2.Y {
		t.Fatalf("expected master on left and subtasks stacked vertically on right: main=%+v sub1=%+v sub2=%+v", rMain, rSub1, rSub2)
	}

	// Optional dual-theme snapshots when MIYA_SNAPSHOT is set.
	if dir := os.Getenv("MIYA_SNAPSHOT"); dir != "" {
		app.Sidebar = true
		for _, theme := range []string{"light", "dark"} {
			app.Appearance = theme
			app.Refresh()
			tt.Frame()
			tt.Advance(350 * time.Millisecond)
			writePNG(t, filepath.Join(dir, "delegation-split-"+theme+".png"), tt.Image())
		}
		widgets.ApplyDesktopPalette(false)
		app.Appearance = "light"
		app.Refresh()
		tt.Frame()
	}

	// Navigating to an unrelated conversation exits the old delegation split cleanly.
	app.SelectThread(otherThread)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if tt.HasText("Inspecting binary split tree and resize bounds…") {
		t.Fatalf("old delegated subtask should not linger after switching to an unrelated conversation")
	}

	// Switching back to mainThread re-applies its active delegation split;
	// manually collapsing to single pane must be respected and not auto-reopen.
	app.SelectThread(mainThread)
	tt.Frame()
	tt.Advance(350 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("Inspecting binary split tree and resize bounds…") {
		t.Fatalf("expected delegation split restored when returning to main thread: %q", tt.Texts())
	}
	app.ResetSinglePane()
	c.SetRevision(c.Revision() + 1)
	app.Refresh()
	tt.Frame()
	tt.Advance(350 * time.Millisecond)
	tt.Frame()
	if tt.HasText("Inspecting binary split tree and resize bounds…") {
		t.Fatalf("manually dismissed delegation split should not auto-reopen")
	}
}
