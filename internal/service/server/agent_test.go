package server

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"testing"
	"time"

	"miya/internal/async"
	"miya/internal/remote"
	svcproto "miya/internal/service/protocol"
)

type agentTestHost struct{ Host }

func (agentTestHost) SnapshotState() svcproto.State { return svcproto.State{Cwd: "private"} }
func (agentTestHost) ServiceBusy() bool             { return false }
func (agentTestHost) ServiceKeepAlive() bool        { return false }
func (agentTestHost) ServiceStop()                  {}
func (agentTestHost) ServiceRequest(r svcproto.Request) (any, error) {
	if r.Op == svcproto.AgentCatalogOp && r.Context != nil {
		return []svcproto.AgentOption{{Agent: "pi", ProfileID: "test"}}, nil
	}
	if r.Op == svcproto.AgentTurnOp && r.AgentStream != nil {
		return async.Reply(func() (any, error) { return nil, r.AgentStream.Text("done") }), nil
	}
	return nil, errors.New("unrecognized request")
}
func TestAgentConnectionIsolation(t *testing.T) {
	s := New(agentTestHost{}, async.NewExecutor())
	defer s.Stop()
	hello := svcproto.Request{ID: 1, Op: svcproto.AgentHelloOp}
	if _, err := s.Handle(&Peer{ctx: t.Context()}, hello); err == nil {
		t.Fatal("local window accepted as paired peer")
	}
	left, right := net.Pipe()
	wire, other := remote.NewPipeConn(left), remote.NewPipeConn(right)
	defer wire.Close()
	defer other.Close()
	p := &Peer{ctx: t.Context(), Wire: wire, out: make(chan []byte, 10)}
	s.peers[p] = true
	feed := func() {
		t.Helper()
		s.publish()
		s.DraftReturned(7, "private draft", nil)
		if len(p.out) != 0 {
			t.Fatal("agent received window data")
		}
	}
	feed()
	if _, err := s.Handle(p, svcproto.Request{ID: 1, Op: "hello"}); err != nil {
		t.Fatal(err)
	}
	feed()
	if _, err := s.Handle(p, hello); err != nil {
		t.Fatal(err)
	}
	feed()
	for _, op := range []string{"state", "subscribe", "hello", "host", "answer", "submit", svcproto.PairedSubmitOp} {
		if _, err := s.Handle(p, svcproto.Request{ID: 2, Op: op}); err == nil {
			t.Errorf("agent accepted %q", op)
		}
	}
	if _, err := s.Handle(p, svcproto.Request{ID: 3, Op: svcproto.AgentCatalogOp}); err != nil {
		t.Fatal(err)
	}
	turn := svcproto.Request{ID: 4, Op: svcproto.AgentTurnOp}
	r, err := s.Handle(p, turn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Handle(p, turn); err == nil {
		t.Fatal("connection reused for another turn")
	}
	if _, err := s.Handle(p, hello); err != nil {
		t.Fatal("heartbeat", err)
	}
	run := r.(async.Reply)
	done := make(chan error, 1)
	go func() { _, err := run(); done <- err }()
	_ = other.SetReadDeadline(time.Now().Add(time.Second))
	var e svcproto.Envelope
	if err := other.Receive(&e); err != nil || e.AgentEvent == nil || e.AgentEvent.Delta != "done" {
		t.Fatalf("wrong destination: %v, %#v", err, e)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	feed()
	window := &Peer{ctx: t.Context(), Wire: wire}
	if _, err := s.Handle(window, svcproto.Request{ID: 1, Op: "state"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Handle(window, hello); err == nil {
		t.Fatal("changed connection role")
	}
	if _, err := s.Handle(window, turn); err == nil {
		t.Fatal("turn accepted on window connection")
	}
}

func TestAgentToolAcknowledgement(t *testing.T) {
	sent := make(chan svcproto.WorkspaceCall, 2)
	aborted := make(chan struct{})
	a := &agentStream{ctx: t.Context(), send: func(e svcproto.AgentEvent) error { sent <- *e.Call; return nil }, abort: func() { close(aborted) }}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	results := make(chan string, 2)
	invoke := func() {
		v, err := a.Tool(ctx, "workspace_read", json.RawMessage("{}"))
		if err != nil {
			v = err.Error()
		}
		results <- v
	}
	go invoke()
	first := <-sent
	go invoke()
	if err := a.deliver(svcproto.AgentToolResult{ID: first.ID + 1}); err == nil {
		t.Fatal("accepted reply to another call")
	}
	if err := a.deliver(svcproto.AgentToolResult{ID: first.ID, Text: "first"}); err != nil {
		t.Fatal(err)
	}
	if got := <-results; got != "first" {
		t.Fatal(got)
	}
	next := <-sent
	if next.ID != first.ID+1 {
		t.Fatal("unexpected call sequence")
	}
	if err := a.deliver(svcproto.AgentToolResult{ID: first.ID}); err == nil {
		t.Fatal("accepted a repeated reply")
	}
	cancel()
	if got := <-results; got != context.Canceled.Error() {
		t.Fatalf("tool cancellation: %s", got)
	}
	select {
	case <-aborted:
	default:
		t.Fatal("canceled MCP call left the project approval active")
	}
	if err := a.deliver(svcproto.AgentToolResult{ID: next.ID}); err == nil {
		t.Fatal("accepted a late result")
	}
}
