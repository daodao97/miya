package server

import (
	"errors"
	"net"
	"strings"
	"testing"

	"miya/internal/async"
	mcpproto "miya/internal/mcp/protocol"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
)

type panelTestHost struct{ Host }

func (panelTestHost) ServiceRequest(req svcproto.Request) (any, error) {
	if req.Op != mcpproto.PanelOp {
		return nil, errors.New("unexpected operation")
	}
	return svcproto.PanelDispatch{Request: svcproto.PanelRequest{Thread: 17, PanelAction: svcproto.PanelAction{Action: "list"}}}, nil
}

func (panelTestHost) ServiceStop() {}

func TestPanelDispatchUsesOnlySubscribedDesktopWindow(t *testing.T) {
	ex := async.NewExecutor()
	s := New(panelTestHost{}, ex)
	loop := make(chan struct{})
	go func() { ex.Loop(s.Quit); close(loop) }()
	t.Cleanup(func() { s.Stop(); <-loop })

	connect := func() *svcclient.Client {
		local, remote := net.Pipe()
		cl := svcclient.NewClient(local)
		done := make(chan struct{})
		go func() { s.HandleConn(&Peer{conn: remote}); close(done) }()
		t.Cleanup(func() { cl.Close(); <-done })
		return cl
	}
	caller, other, window := connect(), connect(), connect()
	register := func(cl *svcclient.Client, thread int) {
		if err := cl.Call("subscribe", thread, nil); err != nil {
			t.Fatal(err)
		}
		if err := cl.Call(svcproto.PanelRegisterOp, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	register(other, 18)
	if err := caller.Call(mcpproto.PanelOp, nil, nil); err == nil || !strings.Contains(err.Error(), "Open this conversation") {
		t.Fatalf("request should fail without a matching window, got %v", err)
	}
	register(window, 17)
	window.SetEvents(func(m svcproto.Envelope) {
		if m.PanelRequest == nil {
			return
		}
		good := m.PanelRequest.Thread == 17 && m.PanelRequest.Action == "list"
		go func() {
			bad := svcproto.PanelResult{ID: m.PanelRequest.ID, Error: "wrong peer"}
			_ = other.Call(svcproto.PanelResultOp, bad, nil)
			text := "correct window"
			if !good {
				text = "incorrect target"
			}
			window.Notify(svcproto.PanelResultOp, svcproto.PanelResult{ID: m.PanelRequest.ID, Text: &text})
		}()
	})
	var got svcproto.PanelResult
	if err := caller.Call(mcpproto.PanelOp, nil, &got); err != nil || got.Text == nil || *got.Text != "correct window" || got.ID != "" {
		t.Fatalf("bad panel result: %+v, %v", got, err)
	}
	register(other, 17)
	if err := caller.Call(mcpproto.PanelOp, nil, nil); err == nil || !strings.Contains(err.Error(), "More than one") {
		t.Fatalf("request should reject ambiguous windows, got %v", err)
	}
}
