package server

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"miya/internal/async"
	"miya/internal/remote"
	svcproto "miya/internal/service/protocol"
)

// HandleAgentConn binds the grant to the transport, before the peer can
// send an operation or become a subscriber to window state.
func (s *Service) HandleAgentConn(_ context.Context, conn *remote.Conn) {
	s.HandleConn(&Peer{Wire: conn, agentGrant: true})
}

// handleAgent is restricted to one connection, with one turn per connection.
// Calls never grant the runtime a general client for the project service.
func (s *Service) handleAgent(p *Peer, req svcproto.Request) (any, error) {
	if req.Op == svcproto.AgentToolReplyOp && p.agentStream != nil {
		var result svcproto.AgentToolResult
		if err := json.Unmarshal(req.Args, &result); err != nil {
			return nil, err
		}
		return nil, p.agentStream.deliver(result)
	}
	if req.ID == 0 {
		return nil, errors.New("Missing agent request ID")
	}
	switch req.Op {
	case svcproto.AgentHelloOp:
		if p != nil && p.Wire != nil && len(req.Args) > 0 {
			var ci svcproto.ClientIdentity
			if json.Unmarshal(req.Args, &ci) == nil {
				kind := ci.Kind
				if kind == "" {
					kind = "desktop"
				}
				p.Wire.ReportMeta(remote.PeerMeta{
					ClientID: ci.ID,
					Name:     ci.Name,
					Kind:     kind,
					OS:       ci.OS,
					Probe:    ci.Probe,
				})
			}
		}
		return svcproto.Hello{Version: svcproto.Version}, nil
	case svcproto.AgentCatalogOp:
		req.Context = p.ctx
		return s.host.ServiceRequest(req)
	case svcproto.AgentTurnOp:
		if p.agentStream != nil {
			return nil, errors.New("This connection already started a turn")
		}
		var turn svcproto.AgentTurn
		_ = json.Unmarshal(req.Args, &turn)
		if p.Wire != nil && turn.Agent != "" {
			p.Wire.ReportMeta(remote.PeerMeta{Activity: turn.Agent, Agent: turn.Agent})
		}
		ctx, cancel := context.WithCancel(p.ctx)
		stream := &agentStream{ctx: ctx, abort: func() { _ = p.Wire.Close() }, send: func(event svcproto.AgentEvent) error {
			return p.Wire.Send(svcproto.Envelope{Event: "agent", AgentEvent: &event})
		}}
		p.agentStream = stream
		req.Context, req.AgentStream = ctx, stream
		reply, err := s.host.ServiceRequest(req)
		if run, ok := reply.(async.Reply); ok && err == nil {
			return async.Reply(func() (any, error) {
				defer cancel()
				defer func() {
					if p.Wire != nil {
						p.Wire.ReportMeta(remote.PeerMeta{ClearAct: true})
					}
				}()
				return run()
			}), nil
		}
		if p.Wire != nil {
			p.Wire.ReportMeta(remote.PeerMeta{ClearAct: true})
		}
		cancel()
		return reply, err
	}
	return nil, errors.New("Unsupported operation on an agent connection")
}

type agentStream struct {
	ctx   context.Context
	abort func()
	send  func(svcproto.AgentEvent) error
	// Serialize calls so writes, approvals and replies stay ordered even
	// when an agent issues parallel tool requests.
	calls   sync.Mutex
	mu      sync.Mutex
	seq     uint64
	pending chan svcproto.AgentToolResult
}

func (a *agentStream) Text(delta string) error {
	if delta == "" || a.ctx.Err() != nil {
		return a.ctx.Err()
	}
	return a.send(svcproto.AgentEvent{Delta: delta})
}

func (a *agentStream) Tool(ctx context.Context, name string, args json.RawMessage) (string, error) {
	a.calls.Lock()
	defer a.calls.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := a.ctx.Err(); err != nil {
		return "", err
	}
	a.mu.Lock()
	a.seq++
	id := a.seq
	reply := make(chan svcproto.AgentToolResult, 1)
	a.pending = reply
	a.mu.Unlock()
	defer func() { a.mu.Lock(); a.pending = nil; a.mu.Unlock() }()
	if err := a.send(svcproto.AgentEvent{Call: &svcproto.WorkspaceCall{ID: id, Tool: name, Arguments: args}}); err != nil {
		return "", err
	}
	select {
	case <-ctx.Done():
		// A canceled native tool request may still have a pending review
		// on the project computer. Closing the turn withdraws it there.
		a.abort()
		return "", ctx.Err()
	case <-a.ctx.Done():
		return "", a.ctx.Err()
	case result := <-reply:
		if result.Failed {
			return "", errors.New(result.Text)
		}
		return result.Text, nil
	}
}

func (a *agentStream) deliver(result svcproto.AgentToolResult) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ctx.Err() != nil || result.ID != a.seq || a.pending == nil {
		return errors.New("Workspace request is no longer active")
	}
	a.pending <- result
	a.pending = nil
	return nil
}
