package controller

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	agentmeta "miya/internal/agent/catalog"
	codex "miya/internal/agent/codex/native"
	"miya/internal/agent/profile"
	"miya/internal/appmodel"
	"miya/internal/async"
	"miya/internal/chat/model"
	"miya/internal/interaction"
	projectmodel "miya/internal/project/model"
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

// Regression test for a startup race in ConnectProfile: when c.Run is
// asynchronous (as in service mode with async.Executor.Push or UI RunOnMain),
// a server notification arriving immediately after initialized can reach
// client.Events() before completeConnect has published rt.Client. The event
// reader loop must keep running instead of breaking on AcceptCallback, or else
// client.Events() fills up after 256 frames and stalls all RPC replies.
func TestCodexConnectKeepsEventLoopOnEarlyNotification(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake CLI test requires unix")
	}
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	cwd := realTempDir(t)
	codexHome := filepath.Join(realTempDir(t), "codex-home")

	fakeCodex := writeExecutableScript(t, t.TempDir(), "fake-codex-early-notify", `#!/bin/sh
while IFS= read -r line; do
  case "$line" in
    *'"method":"initialize"'*)
      id=$(printf '%s' "$line" | sed -nE 's/.*"id":("[^"]*"|[0-9]+).*/\1/p')
      printf '{"id":%s,"result":{"userAgent":"fake-codex"}}\n' "$id"
      ;;
    *'"method":"initialized"'*)
      printf '{"method":"thread/name/updated","params":{"threadId":"early-tid","name":"Early Ready"}}\n'
      ;;
    *'"method":"model/list"'*)
      id=$(printf '%s' "$line" | sed -nE 's/.*"id":("[^"]*"|[0-9]+).*/\1/p')
      printf '{"id":%s,"result":{"data":[{"id":"gpt-test","model":"gpt-test","displayName":"GPT Test","isDefault":true}]}}\n' "$id"
      ;;
    *'"method":"config/read"'*)
      id=$(printf '%s' "$line" | sed -nE 's/.*"id":("[^"]*"|[0-9]+).*/\1/p')
      printf '{"id":%s,"result":{"config":{"model":"gpt-test"}}}\n' "$id"
      ;;
    *'"method":"thread/list"'*)
      id=$(printf '%s' "$line" | sed -nE 's/.*"id":("[^"]*"|[0-9]+).*/\1/p')
      printf '{"id":%s,"result":{"data":[]}}\n' "$id"
      ;;
    *'"method":"account/rateLimits/read"'*)
      id=$(printf '%s' "$line" | sed -nE 's/.*"id":("[^"]*"|[0-9]+).*/\1/p')
      printf '{"id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"skills/extraRoots/set"'*)
      id=$(printf '%s' "$line" | sed -nE 's/.*"id":("[^"]*"|[0-9]+).*/\1/p')
      printf '{"id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"test/burst"'*)
      id=$(printf '%s' "$line" | sed -nE 's/.*"id":("[^"]*"|[0-9]+).*/\1/p')
      i=0
      while [ "$i" -lt 300 ]; do
        printf '{"method":"item/agentMessage/delta","params":{"threadId":"early-tid","turnId":"turn-1","itemId":"item-1","delta":"x"}}\n'
        i=$((i + 1))
      done
      printf '{"method":"turn/completed","params":{"threadId":"early-tid","turn":{"id":"turn-1","status":"completed"}}}\n'
      printf '{"id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"turn/interrupt"'*)
      id=$(printf '%s' "$line" | sed -nE 's/.*"id":("[^"]*"|[0-9]+).*/\1/p')
      printf '{"id":%s,"result":{}}\n' "$id"
      ;;
  esac
done
`)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Hold dispatched callbacks until both completeConnect (1st) and the early
	// notification callback (2nd) have been queued, reproducing the async race
	// deterministically.
	queued := make(chan func(), 2048)
	var pushed atomic.Int32
	twoQueued := make(chan struct{})
	var twoOnce sync.Once
	runAsync := func(fn func()) {
		queued <- fn
		if pushed.Add(1) >= 2 {
			twoOnce.Do(func() { close(twoQueued) })
		}
	}

	c := &Controller{
		Ctx:      ctx,
		Cancel:   cancel,
		Cwd:      cwd,
		Run:      runAsync,
		Projects: func() []projectmodel.Project { return []projectmodel.Project{{Name: filepath.Base(cwd), Path: cwd}} },
		Agent:    func() string { return agentmeta.Codex },
		Profiles: profile.Config{
			Version:  profile.CurrentVersion,
			Defaults: map[string]string{agentmeta.Codex: "codex-default"},
			Profiles: []profile.Profile{
				{
					ID:        "codex-default",
					Agent:     agentmeta.Codex,
					Name:      "Default",
					Enabled:   true,
					AuthMode:  profile.AuthNative,
					ConfigDir: codexHome,
					Command:   fakeCodex,
				},
			},
		},
	}
	c.Threads, c.SetThreads = uiruntime.CreateSignal([]model.Thread{
		{ID: 1, Agent: agentmeta.Codex, ProfileID: "codex-default", ServerID: "early-tid", TurnID: "turn-1", Busy: true, Title: "Initial"},
	})
	c.Active, c.SetActive = uiruntime.CreateSignal(1)
	c.Ready, c.SetReady = uiruntime.CreateSignal(false)
	c.Status, c.SetStatus = uiruntime.CreateSignal("")
	c.HistoryStatus, c.SetHistoryStatus = uiruntime.CreateSignal("")
	c.Models, c.SetModels = uiruntime.CreateSignal([]codex.Model{})
	c.Model, c.SetModel = uiruntime.CreateSignal("")
	c.Effort, c.SetEffort = uiruntime.CreateSignal("")
	c.Approvals, c.SetApprovals = uiruntime.CreateSignal([]interaction.Request{})
	c.Draft, c.SetDraft = uiruntime.CreateSignal("")
	c.Attachments, c.SetAttachments = uiruntime.CreateSignal([]string{})
	c.ProjectCache = map[string][]model.Thread{cwd: c.Threads()}
	c.Serial = 1

	startDrain := make(chan struct{})
	stopDrain := make(chan struct{})
	drainDone := make(chan struct{})
	go func() {
		defer close(drainDone)
		select {
		case <-startDrain:
		case <-stopDrain:
			return
		}
		for {
			select {
			case fn := <-queued:
				fn()
			case <-stopDrain:
				return
			}
		}
	}()
	defer func() {
		cancel()
		c.codexRuntimes().CloseAll()
		close(stopDrain)
		<-drainDone
	}()

	c.ConnectProfile("codex-default")

	// Before draining any callbacks, the early notification must already be
	// forwarded by the event loop rather than causing an early break.
	select {
	case <-twoQueued:
	case <-time.After(5 * time.Second):
		t.Fatalf("event loop did not forward early notification while completeConnect was still queued (pushed=%d)", pushed.Load())
	}

	// Start draining queued callbacks in FIFO order like async.Executor.Loop.
	close(startDrain)

	waitUntil := func(desc string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			done := make(chan bool, 1)
			runAsync(func() { done <- cond() })
			if <-done {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s", desc)
	}

	waitUntil("codex ready and early title applied", func() bool {
		rt, ok := c.codexRuntimes().Get("codex-default")
		if !ok || !rt.Ready || rt.Client == nil {
			return false
		}
		return c.ThreadWithID(1).Title == "Early Ready"
	})

	rt, _ := c.codexRuntimes().Get("codex-default")
	callCtx, callCancel := context.WithTimeout(ctx, 5*time.Second)
	defer callCancel()
	if err := rt.Client.Call(callCtx, "test/burst", map[string]any{}, nil); err != nil {
		t.Fatalf("test/burst (>256 notifications) failed: %v", err)
	}
	if err := rt.Client.Call(callCtx, "turn/interrupt", map[string]string{"threadId": "early-tid", "turnId": "turn-1"}, nil); err != nil {
		t.Fatalf("turn/interrupt after burst failed: %v", err)
	}

	waitUntil("turn/completed delivered after burst", func() bool {
		return !c.ThreadWithID(1).Busy
	})
}
