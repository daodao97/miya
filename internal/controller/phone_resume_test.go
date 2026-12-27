package controller

import (
	"context"
	"net"
	"testing"
	"time"

	codex "miya/internal/agent/codex/native"
	"miya/internal/chat/model"
	projectmodel "miya/internal/project/model"
	"miya/internal/remote"
	"miya/internal/uiruntime"
)

func TestServePhoneWarmSessionResumeAndStateDelta(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	dispatch := make(chan func(), 64)
	stopDispatch := make(chan struct{})
	go func() {
		for {
			select {
			case f := <-dispatch:
				f()
			case <-stopDispatch:
				return
			}
		}
	}()
	defer close(stopDispatch)

	c := &Controller{Run: func(f func()) { dispatch <- f }}
	c.Cwd = t.TempDir()
	c.Projects, c.SetProjects = uiruntime.CreateSignal([]projectmodel.Project{{Name: "App", Path: c.Cwd}})
	c.Status, c.SetStatus = uiruntime.CreateSignal("Ready")
	c.Threads, c.SetThreads = uiruntime.CreateSignal([]model.Thread{{ID: 1, ServerID: "t1", Title: "Hello", Agent: "codex"}})
	c.Approvals, c.SetApprovals = uiruntime.CreateSignal([]codex.Approval{})
	c.Revision, c.SetRevision = uiruntime.CreateSignal(1)
	c.Ready, c.SetReady = uiruntime.CreateSignal(true)
	c.HistoryStatus, c.SetHistoryStatus = uiruntime.CreateSignal("")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// 1. First connection establishes a session, receives initial state, enables StateDelta, and gets a delta.
	a1, b1 := net.Pipe()
	s1, c1 := remote.NewPipeConn(a1), remote.NewPipeConn(b1)
	done1 := make(chan struct{})
	go func() {
		defer close(done1)
		c.ServePhoneConnection(ctx, s1)
	}()

	var hello1 remote.Frame
	if err := c1.Receive(&hello1); err != nil || hello1.SessionID == "" {
		t.Fatalf("hello1 = %+v, err = %v", hello1, err)
	}
	c1.DecompressReceives()

	var initialState remote.Frame
	_ = c1.SetReadDeadline(time.Now().Add(2 * time.Second))
	if err := c1.Receive(&initialState); err != nil || initialState.Type != "state" || initialState.Seq == 0 {
		t.Fatalf("initialState = %+v, err = %v", initialState, err)
	}
	if err := c1.Send(remote.Request{Op: "capabilities", StateDelta: true, AckSeq: initialState.Seq}); err != nil {
		t.Fatal(err)
	}

	// Mutate desktop status and verify desktop sends compact "state-delta" instead of full "state".
	c.Run(func() {
		c.SetStatus("Running check…")
		c.SetRevision(2)
	})
	var deltaFrame remote.Frame
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		_ = c1.SetReadDeadline(deadline)
		if err := c1.Receive(&deltaFrame); err != nil {
			t.Fatalf("waiting for state-delta: %v", err)
		}
		if deltaFrame.Type == "state-delta" {
			break
		}
	}
	if deltaFrame.Type != "state-delta" || deltaFrame.Seq <= initialState.Seq {
		t.Fatalf("expected state-delta, got %+v", deltaFrame)
	}
	lastSeq := deltaFrame.Seq

	// Simulate cellular drop on connection #1.
	c1.Close()
	s1.Close()
	<-done1

	// 2. Reconnect on connection #2 and send Op:"resume": must receive "resumed" with ZERO full "state" resent!
	a2, b2 := net.Pipe()
	s2, c2 := remote.NewPipeConn(a2), remote.NewPipeConn(b2)
	done2 := make(chan struct{})
	go func() {
		defer close(done2)
		c.ServePhoneConnection(ctx, s2)
	}()
	defer func() {
		cancel()
		c2.Close()
		s2.Close()
		<-done2
	}()

	var hello2 remote.Frame
	if err := c2.Receive(&hello2); err != nil || hello2.Type != "hello" {
		t.Fatalf("hello2 = %+v, err = %v", hello2, err)
	}
	c2.DecompressReceives()
	if err := c2.Send(remote.Request{
		Op:         "resume",
		SessionID:  hello1.SessionID,
		ResumeSeq:  lastSeq,
		StateDelta: true,
	}); err != nil {
		t.Fatal(err)
	}

	_ = c2.SetReadDeadline(time.Now().Add(2 * time.Second))
	var resumed remote.Frame
	if err := c2.Receive(&resumed); err != nil {
		t.Fatalf("receive resumed: %v", err)
	}
	if resumed.Type != "resumed" || resumed.Error != "" || resumed.SessionID != hello1.SessionID {
		t.Fatalf("unexpected resumed reply (should have skipped initial full state): %+v", resumed)
	}

	// Trigger one more mutation on the desktop and verify the resumed session immediately continues with state-delta!
	c.Run(func() {
		c.SetStatus("Completed")
		c.SetRevision(3)
	})
	_ = c2.SetReadDeadline(time.Now().Add(2 * time.Second))
	var afterResume remote.Frame
	if err := c2.Receive(&afterResume); err != nil {
		t.Fatalf("receive after resume: %v", err)
	}
	if afterResume.Type != "state-delta" || afterResume.Seq != lastSeq+1 {
		t.Fatalf("expected seamless state-delta seq %d after resume, got %+v", lastSeq+1, afterResume)
	}
}

func TestServePhoneLateResumeAfterInitialStateDoesNotCorruptSession(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	dispatch := make(chan func(), 64)
	stopDispatch := make(chan struct{})
	go func() {
		for {
			select {
			case f := <-dispatch:
				f()
			case <-stopDispatch:
				return
			}
		}
	}()
	defer close(stopDispatch)

	c := &Controller{Run: func(f func()) { dispatch <- f }}
	c.Cwd = t.TempDir()
	c.Projects, c.SetProjects = uiruntime.CreateSignal([]projectmodel.Project{{Name: "App", Path: c.Cwd}})
	c.Status, c.SetStatus = uiruntime.CreateSignal("Ready")
	c.Threads, c.SetThreads = uiruntime.CreateSignal([]model.Thread{{
		ID: 1, ServerID: "t1", Title: "Hello", Agent: "codex", HistoryLoaded: true,
		Messages: []model.Message{{ID: 1, Role: "assistant", Content: "Hi there"}},
	}})
	c.Approvals, c.SetApprovals = uiruntime.CreateSignal([]codex.Approval{})
	c.Revision, c.SetRevision = uiruntime.CreateSignal(1)
	c.Ready, c.SetReady = uiruntime.CreateSignal(true)
	c.HistoryStatus, c.SetHistoryStatus = uiruntime.CreateSignal("")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Session 1 connects, gets state, then drops.
	a1, b1 := net.Pipe()
	s1, c1 := remote.NewPipeConn(a1), remote.NewPipeConn(b1)
	done1 := make(chan struct{})
	go func() { defer close(done1); c.ServePhoneConnection(ctx, s1) }()
	var hello1, state1 remote.Frame
	_ = c1.Receive(&hello1)
	c1.DecompressReceives()
	_ = c1.SetReadDeadline(time.Now().Add(2 * time.Second))
	if err := c1.Receive(&state1); err != nil || state1.Type != "state" {
		t.Fatalf("state1 = %+v, err = %v", state1, err)
	}
	c1.Close()
	s1.Close()
	<-done1

	// Session 2 connects over a high-RTT link: server's phoneResumeGraceWait expires
	// and server already sends fresh full state BEFORE late Op:"resume" arrives.
	a2, b2 := net.Pipe()
	s2, c2 := remote.NewPipeConn(a2), remote.NewPipeConn(b2)
	done2 := make(chan struct{})
	go func() { defer close(done2); c.ServePhoneConnection(ctx, s2) }()
	defer func() { cancel(); c2.Close(); s2.Close(); <-done2 }()

	var hello2, state2 remote.Frame
	_ = c2.Receive(&hello2)
	c2.DecompressReceives()
	_ = c2.SetReadDeadline(time.Now().Add(2 * time.Second))
	if err := c2.Receive(&state2); err != nil || state2.Type != "state" {
		t.Fatalf("expected fresh state after grace wait, got %+v, err=%v", state2, err)
	}

	// Late Op:"resume" must be rejected as "superseded" (NOT replay stale parked deltas).
	if err := c2.Send(remote.Request{Op: "resume", SessionID: hello1.SessionID, ResumeSeq: state1.Seq, StateDelta: true}); err != nil {
		t.Fatal(err)
	}
	var res remote.Frame
	_ = c2.SetReadDeadline(time.Now().Add(2 * time.Second))
	if err := c2.Receive(&res); err != nil || res.Type != "resumed" || res.Error != "superseded" {
		t.Fatalf("expected superseded resumed frame, got %+v, err=%v", res, err)
	}

	// Subscribing immediately delivers the thread's live messages.
	if err := c2.Send(remote.Request{Op: "subscribe", Thread: 1, ServerID: "t1", Agent: "codex"}); err != nil {
		t.Fatal(err)
	}
	var tf remote.Frame
	for {
		_ = c2.SetReadDeadline(time.Now().Add(2 * time.Second))
		if err := c2.Receive(&tf); err != nil {
			t.Fatalf("waiting for thread frame: %v", err)
		}
		if tf.Type == "thread" {
			break
		}
	}
}
