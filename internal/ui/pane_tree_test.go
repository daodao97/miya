package desktopui

import (
	"testing"
	"time"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	svcproto "miya/internal/service/protocol"
)

func TestPaneLayoutSplitCloseSwapResize(t *testing.T) {
	layout := NewPaneLayout(10, "/repo-a")
	if layout.Count() != 1 || layout.IsMulti() {
		t.Fatalf("expected single pane, got count=%d", layout.Count())
	}
	firstID := layout.ActiveID

	// Split right -> 2 panes.
	second := layout.Split(firstID, SplitHorizontal, 20, "/repo-a")
	if second == nil || layout.Count() != 2 || !layout.IsMulti() {
		t.Fatalf("split right failed: count=%d", layout.Count())
	}
	if layout.ActiveID != second.ID {
		t.Fatalf("expected newly split pane %d active, got %d", second.ID, layout.ActiveID)
	}

	// Split second pane vertically -> 3 panes (asymmetric tree).
	third := layout.Split(second.ID, SplitVertical, 0, "/repo-b")
	if third == nil || layout.Count() != 3 {
		t.Fatalf("split vertical failed: count=%d", layout.Count())
	}

	// Swap first and third leaf positions while preserving IDs and threads.
	if !layout.Swap(firstID, third.ID) {
		t.Fatalf("swap failed")
	}
	leaves := layout.Leaves()
	if len(leaves) != 3 {
		t.Fatalf("expected 3 leaves, got %d", len(leaves))
	}
	if leaves[0].ID != third.ID || leaves[0].ThreadID != 0 {
		t.Fatalf("expected leaf 0 to be swapped pane %d (tid=0), got %+v", third.ID, leaves[0])
	}
	if leaves[2].ID != firstID || leaves[2].ThreadID != 10 {
		t.Fatalf("expected leaf 2 to be swapped pane %d (tid=10), got %+v", firstID, leaves[2])
	}

	// Resize root branch clamps to [0.15, 0.85].
	if !layout.Resize(layout.Root.ID, 0.05) || layout.Root.Ratio != paneMinRatio {
		t.Fatalf("expected clamped min ratio %v, got %v", paneMinRatio, layout.Root.Ratio)
	}
	if !layout.Resize(layout.Root.ID, 0.99) || layout.Root.Ratio != paneMaxRatio {
		t.Fatalf("expected clamped max ratio %v, got %v", paneMaxRatio, layout.Root.Ratio)
	}

	// Close pane collapses branch cleanly.
	if !layout.Close(firstID) || layout.Count() != 2 {
		t.Fatalf("close failed: count=%d", layout.Count())
	}
	if !layout.Close(second.ID) || layout.Count() != 1 || layout.IsMulti() {
		t.Fatalf("expected return to single pane, count=%d", layout.Count())
	}
	// Cannot close the last pane.
	if layout.Close(layout.ActiveID) {
		t.Fatalf("should not close last remaining pane")
	}
}

func TestPaneLayoutApplyGridAndCycle(t *testing.T) {
	layout := NewPaneLayout(1, "/repo")
	threads := []model.Thread{
		{ID: 1, Project: "/repo", Title: "hi"},
		{ID: 2, Project: "/repo", Title: "test model"},
		{ID: 3, Project: "/repo", Title: "review"},
	}
	layout.ApplyGrid(2, 4, 1, false, threads, "/repo")
	if layout.Count() != 8 {
		t.Fatalf("expected 8 panes in 2x4 grid, got %d", layout.Count())
	}
	leaves := layout.Leaves()
	if leaves[0].ThreadID != 1 || leaves[1].ThreadID != 2 || leaves[2].ThreadID != 3 || leaves[3].ThreadID != 0 {
		t.Fatalf("unexpected thread assignment: %d, %d, %d, %d",
			leaves[0].ThreadID, leaves[1].ThreadID, leaves[2].ThreadID, leaves[3].ThreadID)
	}

	// Cycle active wraps around cleanly.
	start := layout.ActiveID
	next := layout.CycleActive(1)
	if next == nil || next.ID == start {
		t.Fatalf("cycle forward failed")
	}
	back := layout.CycleActive(-1)
	if back == nil || back.ID != start {
		t.Fatalf("cycle backward did not return to start")
	}

	// Zoom toggles on and off.
	layout.ToggleZoom(leaves[2].ID)
	if layout.ZoomedID != leaves[2].ID || layout.ActiveID != leaves[2].ID {
		t.Fatalf("expected zoomed pane %d, got zoomed=%d active=%d", leaves[2].ID, layout.ZoomedID, layout.ActiveID)
	}
	layout.ToggleZoom(leaves[2].ID)
	if layout.ZoomedID != 0 {
		t.Fatalf("expected zoom cleared, got %d", layout.ZoomedID)
	}
}

func TestPaneLayoutApplyDelegationMasterDetail(t *testing.T) {
	layout := NewPaneLayout(1, "/repo")
	mainID := layout.ActiveID

	// First delegation arrives: left primary (58%) + right subtask.
	changed := layout.ApplyDelegationLayout(1, "/repo", []DelegationPaneSpec{
		{ThreadID: 101, Workspace: "/repo"},
	})
	if !changed || layout.Count() != 2 || layout.DelegationOwner != 1 {
		t.Fatalf("expected 2-pane delegation layout, changed=%v count=%d owner=%d", changed, layout.Count(), layout.DelegationOwner)
	}
	if layout.Root.Axis != SplitHorizontal || layout.Root.Ratio != delegationMasterRatio {
		t.Fatalf("expected horizontal master-detail root at %.2f, got axis=%v ratio=%.2f", delegationMasterRatio, layout.Root.Axis, layout.Root.Ratio)
	}
	if layout.ActiveID != mainID {
		t.Fatalf("delegation auto-split must keep focus on main pane %d, got %d", mainID, layout.ActiveID)
	}

	// User adjusts master/detail split ratio to 0.65, then a 2nd & 3rd subtask arrive.
	layout.Resize(layout.Root.ID, 0.65)
	sub1ID := layout.FindByThread(101).ID
	changed = layout.ApplyDelegationLayout(1, "/repo", []DelegationPaneSpec{
		{ThreadID: 101, Workspace: "/repo"},
		{ThreadID: 102, Workspace: "/repo"},
		{ThreadID: 103, Workspace: "/repo"},
	})
	if !changed || layout.Count() != 4 {
		t.Fatalf("expected 4 panes (1 main + 3 subtasks), changed=%v count=%d", changed, layout.Count())
	}
	if layout.Root.Ratio != 0.65 {
		t.Fatalf("expected user ratio 0.65 preserved, got %.2f", layout.Root.Ratio)
	}
	if layout.FindByThread(101).ID != sub1ID {
		t.Fatalf("expected existing subtask leaf ID %d reused, got %d", sub1ID, layout.FindByThread(101).ID)
	}
	if layout.Root.First.ThreadID != 1 || layout.Root.First.Delegated {
		t.Fatalf("left primary pane should be non-delegated main thread 1: %+v", layout.Root.First)
	}
	if layout.Root.Second.Axis != SplitVertical {
		t.Fatalf("right secondary stack should split vertically, got axis=%v", layout.Root.Second.Axis)
	}
	// Identical re-apply is a no-op.
	if layout.ApplyDelegationLayout(1, "/repo", []DelegationPaneSpec{
		{ThreadID: 101, Workspace: "/repo"},
		{ThreadID: 102, Workspace: "/repo"},
		{ThreadID: 103, Workspace: "/repo"},
	}) {
		t.Fatalf("identical delegation layout should return changed=false")
	}
}

type layoutTestHost struct {
	Host
	state       appmodel.WindowState
	threads     []model.Thread
	activeID    int
	visibleSubs []int
}

func (h *layoutTestHost) State() *appmodel.WindowState { return &h.state }
func (h *layoutTestHost) AllThreads() []model.Thread   { return h.threads }
func (h *layoutTestHost) Current() model.Thread        { return h.ThreadWithID(h.activeID) }
func (h *layoutTestHost) ThreadWithID(id int) model.Thread {
	for _, t := range h.threads {
		if t.ID == id {
			return t
		}
	}
	return model.Thread{}
}
func (h *layoutTestHost) ThreadWorkspace(int) string            { return h.state.Cwd }
func (h *layoutTestHost) DesktopThreadUnread(model.Thread) bool { return false }
func (h *layoutTestHost) SelectThread(t model.Thread)           { h.activeID = t.ID }
func (h *layoutTestHost) NewThread()                            { h.activeID = 0 }
func (h *layoutTestHost) SetVisibleThreads(ids []int)           { h.visibleSubs = append([]int(nil), ids...) }
func (h *layoutTestHost) ThreadRef(t model.Thread) model.ThreadRef {
	return model.ThreadRef{Source: h.state.ReferenceSource, Backend: model.ThreadAgent(t), ProfileID: t.ProfileID, SessionID: t.ServerID}
}

func TestHandleLayoutRequestEndToEnd(t *testing.T) {
	h := &layoutTestHost{
		state: appmodel.WindowState{
			Cwd:             "/repo",
			ReferenceSource: "0123456789abcdef0123456789abcdef",
		},
		activeID: 1,
		threads: []model.Thread{
			{ID: 1, Agent: appmodel.AgentClaude, ProfileID: "claude-default", ServerID: "main-1", Title: "Main chat"},
			{ID: 2, Agent: appmodel.AgentCodex, ProfileID: "codex-default", ServerID: "sub-1", ExecutionID: "task-1", Title: "Subtask 1", Busy: true},
			{ID: 3, Agent: appmodel.AgentClaude, ProfileID: "claude-default", ServerID: "sub-2", ExecutionID: "task-2", Title: "Subtask 2", Busy: true},
		},
	}
	h.state.Active = func() int { return h.activeID }
	app := &App{C: h}
	app.ensurePanes()
	app.panes.SyncActiveThread(1, "/repo")

	call := func(thread int, act svcproto.LayoutAction) svcproto.PanelResult {
		t.Helper()
		return app.handlePanelRequest(svcproto.PanelRequest{
			Thread:   thread,
			Deadline: time.Now().Add(time.Minute),
			Layout:   &act,
		})
	}

	// 1. Read single-pane state.
	res := call(1, svcproto.LayoutAction{Action: "read"})
	if res.Error != "" || res.Layout == nil || res.Layout.Mode != "single" || len(res.Layout.Panes) != 1 {
		t.Fatalf("unexpected initial layout_read: %+v", res)
	}

	// 2. Arrange master-detail delegation layout with 2 subtasks on right.
	refSub1 := h.ThreadRef(h.threads[1]).URL()
	refSub2 := h.ThreadRef(h.threads[2]).URL()
	res = call(1, svcproto.LayoutAction{
		Action:  "delegation_layout",
		Threads: []string{refSub1, refSub2},
		Ratio:   0.62,
	})
	if res.Error != "" || res.Layout == nil || res.Layout.Mode != "delegation" || len(res.Layout.Panes) != 3 {
		t.Fatalf("delegation_layout failed: %+v", res)
	}
	if !res.Layout.Panes[0].Active || res.Layout.Panes[0].Delegated || !res.Layout.Panes[1].Delegated || !res.Layout.Panes[2].Delegated {
		t.Fatalf("unexpected master/detail pane roles: %+v", res.Layout.Panes)
	}

	// 3. Even a secondary delegated thread (ID=2) can read and zoom the layout.
	zoomTrue := true
	res = call(2, svcproto.LayoutAction{Action: "zoom", Pane: res.Layout.Panes[1].ID, Zoom: &zoomTrue})
	if res.Error != "" || res.Layout == nil || res.Layout.ZoomedPane == 0 {
		t.Fatalf("secondary pane zoom failed: %+v", res)
	}
	zoomFalse := false
	res = call(2, svcproto.LayoutAction{Action: "zoom", Zoom: &zoomFalse})
	if res.Error != "" || res.Layout.ZoomedPane != 0 {
		t.Fatalf("unzoom failed: %+v", res)
	}

	// 4. Swap the two subtask panes.
	p1, p2 := res.Layout.Panes[1].ID, res.Layout.Panes[2].ID
	res = call(1, svcproto.LayoutAction{Action: "swap", Pane: p1, TargetPane: p2})
	if res.Error != "" || res.Layout.Panes[1].ID != p2 || res.Layout.Panes[2].ID != p1 {
		t.Fatalf("swap failed: %+v", res)
	}

	// 5. Apply 2x2 grid, then close a pane, then return to single pane.
	res = call(1, svcproto.LayoutAction{Action: "grid", Rows: 2, Cols: 2})
	if res.Error != "" || res.Layout.Mode != "tiled" || len(res.Layout.Panes) != 4 {
		t.Fatalf("grid failed: %+v", res)
	}
	res = call(1, svcproto.LayoutAction{Action: "close", Pane: res.Layout.Panes[3].ID})
	if res.Error != "" || len(res.Layout.Panes) != 3 {
		t.Fatalf("close failed: %+v", res)
	}
	res = call(1, svcproto.LayoutAction{Action: "single"})
	if res.Error != "" || res.Layout.Mode != "single" || len(res.Layout.Panes) != 1 {
		t.Fatalf("single failed: %+v", res)
	}
}
