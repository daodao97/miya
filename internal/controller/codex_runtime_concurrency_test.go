package controller

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	agentmeta "miya/internal/agent/catalog"
	"miya/internal/appmodel"
	"miya/internal/async"
	"miya/internal/chat/model"
	svcproto "miya/internal/service/protocol"
	"miya/internal/uiruntime"
)

func TestCodexBusyChecksProjectCacheAcrossWorkspaces(t *testing.T) {
	c := newBareTestController(t, "/workspace/active")
	c.SetThreads([]model.Thread{
		{ID: 1, Agent: agentmeta.Codex, ProfileID: "codex-work", Busy: false},
		{ID: 2, Agent: agentmeta.Claude, ProfileID: "claude-default", Busy: true},
	})
	c.ProjectCache["/workspace/active"] = c.Threads()
	c.ProjectCache["/workspace/bg"] = []model.Thread{
		{ID: 3, Agent: agentmeta.Codex, ProfileID: "codex-work", Busy: true},
	}

	if !c.codexBusy() {
		t.Fatal("codexBusy() = false, want true for busy Codex thread in background workspace")
	}
	if !c.codexBusyForProfile("codex-work") {
		t.Fatal("codexBusyForProfile(codex-work) = false, want true for busy background workspace thread")
	}
	if c.codexBusyForProfile("codex-other") {
		t.Fatal("codexBusyForProfile(codex-other) = true, want false when only codex-work is busy")
	}

	// Clearing the background busy flag makes both report idle.
	c.ProjectCache["/workspace/bg"][0].Busy = false
	if c.codexBusy() {
		t.Fatal("codexBusy() = true after background thread finished")
	}
	if c.codexBusyForProfile("codex-work") {
		t.Fatal("codexBusyForProfile(codex-work) = true after background thread finished")
	}
}

func TestCodexRuntimeManagerLockingAndResetAllUnblocksWaiters(t *testing.T) {
	mgr := NewCodexRuntimeManager()
	canceled := false
	gen := mgr.beginConnect("codex-a", func() { canceled = true }, "k1", "Connecting")
	waitCh := mgr.ConnectWaitChannel("codex-a")
	if waitCh == nil {
		t.Fatal("expected non-nil ConnectWaitChannel while connecting")
	}

	// resetAll must close connectDone under m.mu, bump generation, and return cancels.
	cancels, _ := mgr.resetAll()
	for _, fn := range cancels {
		fn()
	}
	if !canceled {
		t.Fatal("resetAll did not return previous cancel func")
	}
	select {
	case <-waitCh:
	case <-time.After(time.Second):
		t.Fatal("ConnectWaitChannel remained blocked after resetAll")
	}
	if mgr.AcceptGeneration("codex-a", gen) {
		t.Fatal("AcceptGeneration accepted invalidated generation after resetAll")
	}

	// Concurrent operations under -race.
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 25 {
				g := mgr.beginConnect("codex-race", func() {}, "applied", "connecting")
				_ = mgr.isConnectingOrReady("codex-race")
				_ = mgr.ConnectWaitChannel("codex-race")
				mgr.MarkStale("codex-race", true)
				_ = mgr.isStale("codex-race")
				_ = mgr.failGeneration("codex-race", g, "err")
				mgr.resetProfile("codex-race")
			}
		}()
	}
	wg.Wait()
	mgr.CloseAll()
}

func TestRuntimesDoesNotMutateControllerCancel(t *testing.T) {
	ctx, baseCancel := context.WithCancel(context.Background())
	c := &Controller{
		WindowState: appmodel.WindowState{Cwd: t.TempDir()},
		runtimePath: filepath.Join(t.TempDir(), "runtime.json"),
	}
	c.Ctx = ctx
	var cancelOnce sync.Once
	c.Cancel = func() {
		cancelOnce.Do(func() {
			baseCancel()
			c.closeRuntimes()
		})
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = c.Runtimes()
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = c.Cancel != nil
	}()
	wg.Wait()
	c.Cancel()
}

func TestCheckpointPreviewServiceRequestIsAsyncReply(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	repo := initControllerTestRepo(t)
	c := newBareTestController(t, repo)
	c.Ctx = context.Background()
	c.Threads, c.SetThreads = uiruntime.CreateSignal([]model.Thread{
		{ID: 1, Agent: agentmeta.Claude, ServerID: "conv-async", Title: "Async preview"},
	})
	c.ProjectCache[repo] = c.Threads()

	req := model.SendRequest{ThreadID: 1, Text: "edit main.go"}
	c.checkpointBeforeSend(c.Threads()[0], &req, repo)
	c.checkpoints.mgr.SetActiveMessageID("conv-async", 42)
	if err := os.WriteFile(filepath.Join(repo, "main.go"), []byte("package main\n// edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	args, _ := json.Marshal(svcproto.RestorePreviewRequest{Thread: 1, Message: 42})
	res, err := c.ServiceRequest(svcproto.Request{Op: "checkpointPreview", Args: args})
	if err != nil {
		t.Fatalf("ServiceRequest(checkpointPreview): %v", err)
	}
	reply, ok := res.(async.Reply)
	if !ok {
		t.Fatalf("ServiceRequest(checkpointPreview) returned %T, want async.Reply", res)
	}
	out, err := reply()
	if err != nil {
		t.Fatalf("async preview reply: %v", err)
	}
	preview, ok := out.(svcproto.RestorePreview)
	if !ok || !preview.Available || len(preview.Files) != 1 || preview.Files[0] != "main.go" {
		t.Fatalf("unexpected async preview result: %#v", out)
	}
}
