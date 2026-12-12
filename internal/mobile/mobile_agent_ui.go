package mobile

import (
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"miya/internal/agentui"
	conversation "miya/internal/chat/view"
	"miya/internal/remote"
	"miya/internal/textutil"
)

type pageRequests struct{ pending sync.Map }

func (m *App) agentPages() *conversation.AgentPages {
	return &conversation.AgentPages{
		Connection: func() any { return m.Conn },
		Window:     func() *mygo.Window { return m.win },
		Dark:       func() bool { m.revision().Get(); return m.Dark },
		List: func() []agentui.Meta {
			m.revision().Get()
			if !m.Connected || m.Open == 0 {
				return nil
			}
			return agentui.ForThread(m.State.AgentUIs, m.State.ReferenceSource, m.Viewer.Current())
		},
		Call: func() conversation.PageCall {
			conn := m.Conn
			return func(q agentui.Request) (agentui.Reply, error) { return m.pageRequests.call(conn, q) }
		},
	}
}

func (p *pageRequests) call(conn *remote.Conn, q agentui.Request) (agentui.Reply, error) {
	if conn == nil {
		return agentui.Reply{}, errors.New(tr("Not connected to desktop"))
	}
	data, err := json.Marshal(q)
	if err != nil {
		return agentui.Reply{}, err
	}
	id := textutil.NewID()
	ch := make(chan agentui.Reply, 1)
	p.pending.Store(id, ch)
	defer p.pending.Delete(id)
	if err = conn.Send(remote.Request{Op: "agent-ui", RequestID: id, Result: data}); err != nil {
		return agentui.Reply{}, err
	}
	select {
	case result := <-ch:
		if result.Error != "" {
			return result, errors.New(result.Error)
		}
		return result, nil
	case <-conn.Context().Done():
		return agentui.Reply{}, conn.Context().Err()
	case <-time.After(15 * time.Second):
		return agentui.Reply{}, errors.New(tr("Not connected to desktop"))
	}
}

func (p *pageRequests) receive(raw json.RawMessage) {
	var reply agentui.Reply
	if json.Unmarshal(raw, &reply) != nil {
		return
	}
	if ch, ok := p.pending.LoadAndDelete(reply.RequestID); ok {
		ch.(chan agentui.Reply) <- reply
	}
}
