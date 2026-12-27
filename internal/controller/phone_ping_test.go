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

type lanHelloConn struct {
	*remote.Conn
	addrs []string
}

func (c lanHelloConn) LANAddrs() []string { return c.addrs }

func TestServePhoneAdvertisesPingReplyLANAddrsAndAnswersPing(t *testing.T) {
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
	c.Projects, c.SetProjects = uiruntime.CreateSignal([]projectmodel.Project{})
	c.Status, c.SetStatus = uiruntime.CreateSignal("")
	c.Threads, c.SetThreads = uiruntime.CreateSignal([]model.Thread{})
	c.Approvals, c.SetApprovals = uiruntime.CreateSignal([]codex.Approval{})
	c.Revision, c.SetRevision = uiruntime.CreateSignal(0)
	c.Ready, c.SetReady = uiruntime.CreateSignal(true)
	c.HistoryStatus, c.SetHistoryStatus = uiruntime.CreateSignal("")

	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()

	// Wrap via remote.Conn helpers by using a local pipe-based pair.
	serverConn := remote.NewPipeConn(a)
	clientConn := remote.NewPipeConn(b)
	defer serverConn.Close()
	defer clientConn.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.ServePhoneConnection(ctx, lanHelloConn{Conn: serverConn, addrs: []string{"192.168.1.20:54321"}})
	}()

	var hello remote.Frame
	if err := clientConn.Receive(&hello); err != nil {
		t.Fatalf("receive hello: %v", err)
	}
	if hello.Type != "hello" || !hello.PingReply {
		t.Fatalf("hello = %+v, want PingReply=true", hello)
	}
	if len(hello.LANAddrs) != 1 || hello.LANAddrs[0] != "192.168.1.20:54321" {
		t.Fatalf("hello.LANAddrs = %v, want [192.168.1.20:54321]", hello.LANAddrs)
	}
	clientConn.DecompressReceives()

	// Drain initial state frame and send a foreground liveness ping.
	_ = clientConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if err := clientConn.Send(remote.Request{Op: "ping"}); err != nil {
		t.Fatalf("send ping: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		var f remote.Frame
		if err := clientConn.Receive(&f); err != nil {
			t.Fatalf("receive frame waiting for ping reply: %v", err)
		}
		if f.Type == "ping" {
			cancel()
			clientConn.Close()
			<-done
			return
		}
	}
	t.Fatal("desktop did not reply to Op:ping promptly")
}
