package controller

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	agentpolicy "miya/internal/agent/policy"
	"miya/internal/appmodel"
	"miya/internal/chat/model"
	dg "miya/internal/delegation"
	"miya/internal/interaction"
	projectgit "miya/internal/project/git"
	"miya/internal/uiruntime"
)

func TestArtifactDigestDriftDetection(t *testing.T) {
	ws := t.TempDir()
	reportPath := filepath.Join(ws, "reports", "daily.md")
	if err := os.MkdirAll(filepath.Dir(reportPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(reportPath, []byte("v1 report body"), 0o600); err != nil {
		t.Fatal(err)
	}

	roots := map[string]bool{filepath.Clean(ws): true}

	// Without a recorded digest, never falsely claim unchanged.
	noRec := ResolveWorkArtifactsWithDigests(roots, ws, []string{"reports/daily.md"}, nil, true)
	if len(noRec) != 1 || noRec[0].Status != "ready" || noRec[0].Drift != "" {
		t.Fatalf("expected empty drift without recorded digest, got %+v", noRec)
	}

	// Capture digest at completion and verify unchanged.
	digests := CaptureArtifactDigests(roots, ws, []string{"reports/daily.md"})
	if digests["reports/daily.md"] == "" {
		t.Fatalf("CaptureArtifactDigests returned empty digest: %+v", digests)
	}
	same := ResolveWorkArtifactsWithDigests(roots, ws, []string{"reports/daily.md"}, digests, true)
	if same[0].Drift != "unchanged" || HasWorkspaceDrift("abc1234", "abc1234", same) {
		t.Fatalf("expected unchanged artifact and no drift, got %+v", same[0])
	}

	// Modify file content -> must detect modified drift.
	if err := os.WriteFile(reportPath, []byte("v2 modified body"), 0o600); err != nil {
		t.Fatal(err)
	}
	mod := ResolveWorkArtifactsWithDigests(roots, ws, []string{"reports/daily.md"}, digests, true)
	if mod[0].Drift != "modified" || !HasWorkspaceDrift("abc1234", "abc1234", mod) {
		t.Fatalf("expected modified artifact drift, got %+v", mod[0])
	}

	// Remove file -> must detect missing drift.
	if err := os.Remove(reportPath); err != nil {
		t.Fatal(err)
	}
	gone := ResolveWorkArtifactsWithDigests(roots, ws, []string{"reports/daily.md"}, digests, true)
	if gone[0].Status != "missing" || gone[0].Drift != "missing" || !HasWorkspaceDrift("abc1234", "abc1234", gone) {
		t.Fatalf("expected missing artifact drift, got %+v", gone[0])
	}

	// Commit change alone also reports drift even when deliverables unchanged.
	if !HasWorkspaceDrift("abc1234", "def5678", same) {
		t.Fatal("expected HasWorkspaceDrift true on HEAD commit change")
	}
}

func TestWorkInboxConflictsAndStalledCoordinators(t *testing.T) {
	ws := t.TempDir()
	cc := &Controller{WindowState: appmodel.WindowState{Cwd: ws, ReferenceSource: "0123456789abcdef0123456789abcdef"}}
	cc.Threads, cc.SetThreads = uiruntime.CreateSignal([]model.Thread{})
	cc.Active, cc.SetActive = uiruntime.CreateSignal(0)
	cc.Approvals, cc.SetApprovals = uiruntime.CreateSignal([]interaction.Request(nil))

	now := time.Now()
	tasks := []dg.Task{
		{ID: "t1", Title: "Refactor auth", Workspace: ws, State: dg.Running, Config: dg.Config{Policy: agentpolicy.Edit}, WritePaths: []string{"internal/auth/login.go", "internal/auth/token.go"}},
		{ID: "t2", Title: "Update token refresh", Workspace: ws, State: dg.Running, Config: dg.Config{Policy: agentpolicy.Edit}, WritePaths: []string{"internal/auth/token.go"}},
		{ID: "t3", Title: "Read-only audit", Workspace: ws, State: dg.Running, Config: dg.Config{Policy: agentpolicy.Read}, WritePaths: []string{"internal/auth/token.go"}},
	}
	conflicts := cc.detectWorkspaceConflicts(tasks, map[string]projectgit.RepoStatus{}, func(string) string { return "demo" })
	if len(conflicts) != 1 || conflicts[0].Count != 2 {
		t.Fatalf("expected 1 conflict with 2 writable tasks (excluding read-only), got %+v", conflicts)
	}
	if len(conflicts[0].OverlappingPaths) != 1 || conflicts[0].OverlappingPaths[0] != "internal/auth/token.go" {
		t.Fatalf("expected overlapping write path internal/auth/token.go, got %+v", conflicts[0].OverlappingPaths)
	}

	parentRef := "miya://thread/0123456789abcdef0123456789abcdef/codex/parent-1"
	cut := dg.InboxCut{
		Tasks: map[string]dg.Task{
			"c1": {
				ID:         "c1",
				From:       parentRef,
				Title:      "Run security audit",
				State:      dg.Completed,
				FinishedAt: now.Add(-5 * time.Minute),
				Result:     dg.Result{Availability: dg.ResultAvailable, Text: "No critical issues."},
			},
		},
		Paused: map[string]bool{},
	}
	alerts := cc.detectStalledCoordinators(cut, map[string]string{parentRef: "Lead Bot"}, now)
	if len(alerts) != 1 || alerts[0].CompletedCount != 1 || alerts[0].Owner != "Lead Bot" {
		t.Fatalf("expected 1 stalled coordinator alert, got %+v", alerts)
	}

	// Paused parent must not trigger stall alert.
	cut.Paused[parentRef] = true
	if got := cc.detectStalledCoordinators(cut, map[string]string{parentRef: "Lead Bot"}, now); len(got) != 0 {
		t.Fatalf("paused parent should not trigger stall alert, got %+v", got)
	}

	// Ancient completed tasks (>24h) or already-delivered tasks must not trigger stall alert.
	cut.Paused[parentRef] = false
	cut.Tasks["c1"] = dg.Task{
		ID:         "c1",
		From:       parentRef,
		Title:      "Old historical task",
		State:      dg.Completed,
		FinishedAt: now.Add(-48 * time.Hour),
		Result:     dg.Result{Availability: dg.ResultAvailable, Text: "Old"},
	}
	if got := cc.detectStalledCoordinators(cut, map[string]string{parentRef: "Lead Bot"}, now); len(got) != 0 {
		t.Fatalf("ancient >24h task should not trigger stall alert, got %+v", got)
	}
	cut.Tasks["c1"] = dg.Task{
		ID:         "c1",
		From:       parentRef,
		Title:      "Already delivered task",
		State:      dg.Completed,
		FinishedAt: now.Add(-10 * time.Minute),
		Result:     dg.Result{Availability: dg.ResultAvailable, Text: "Delivered"},
	}
	cut.Watches = map[string]dg.Watch{"c1\n" + parentRef: {TaskID: "c1", Notify: parentRef, State: dg.NotifyDelivered}}
	if got := cc.detectStalledCoordinators(cut, map[string]string{parentRef: "Lead Bot"}, now); len(got) != 0 {
		t.Fatalf("already-delivered task should not trigger stall alert, got %+v", got)
	}
}
