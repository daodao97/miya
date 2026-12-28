package client

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"

	svcproto "miya/internal/service/protocol"
	"miya/locales"
)

// RunAgent owns this dedicated connection until the turn ends. The reader
// must keep receiving heartbeats (and disconnects) while a person reviews
// a tool call. There is at most one outstanding project operation.
func (cl *Client) RunAgent(parent context.Context, turn svcproto.AgentTurn, stream svcproto.AgentStream) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	defer cl.Close()
	stop := context.AfterFunc(ctx, cl.Close)
	defer stop()
	calls := make(chan svcproto.WorkspaceCall, 1)
	var pending atomic.Bool
	var seq uint64
	var size int
	cl.SetEvents(func(e svcproto.Envelope) {
		if e.Event != "agent" || e.AgentEvent == nil || ctx.Err() != nil {
			return
		}
		m := e.AgentEvent
		if m.Call != nil {
			if m.Delta != "" || m.Call.ID != seq+1 || !pending.CompareAndSwap(false, true) {
				cancel()
				return
			}
			seq++
			calls <- *m.Call
			return
		}
		size += len(m.Delta)
		if size > 16<<20 || stream.Text(m.Delta) != nil {
			cancel()
		}
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				return
			case call := <-calls:
				if ctx.Err() != nil {
					return
				}
				text, err := stream.Tool(ctx, call.Tool, call.Arguments)
				if ctx.Err() != nil {
					return
				}
				if err != nil {
					text = err.Error()
				}
				data, _ := json.Marshal(svcproto.AgentToolResult{ID: call.ID, Text: text, Failed: err != nil})
				pending.Store(false)
				if cl.Send(svcproto.Request{Op: svcproto.AgentToolReplyOp, Args: data}) != nil {
					cancel()
					return
				}
			}
		}
	}()
	err := cl.Call(svcproto.AgentTurnOp, turn, nil)
	interrupted := ctx.Err() != nil || pending.Load()
	cancel()
	<-done
	if parent.Err() != nil {
		return parent.Err()
	}
	if interrupted || err != nil && err.Error() == svcproto.ErrClosed.Error() {
		return errors.New(locales.T("The paired agent connection ended unexpectedly"))
	}
	return err
}
