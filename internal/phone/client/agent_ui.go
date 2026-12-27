package client

import (
	"encoding/json"
	"errors"
	"sync"
	"time"

	"miya/internal/agentui"
	"miya/internal/remote"
	"miya/internal/textutil"
)

type agentPageRequests struct {
	pending sync.Map
}

// AgentUICall invokes an interactive agent UI page RPC over the paired desktop link.
func (m *Client) AgentUICall(conn *remote.Conn, q agentui.Request) (agentui.Reply, error) {
	if conn == nil {
		return agentui.Reply{}, errors.New(tr("Not connected to desktop"))
	}
	data, err := json.Marshal(q)
	if err != nil {
		return agentui.Reply{}, err
	}
	id := textutil.NewID()
	ch := make(chan agentui.Reply, 1)
	m.pageRequests.pending.Store(id, ch)
	defer m.pageRequests.pending.Delete(id)
	if err = m.write(conn, remote.Request{Op: "agent-ui", RequestID: id, Result: data}); err != nil {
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

func (m *Client) ReceiveAgentUI(raw json.RawMessage) {
	var reply agentui.Reply
	if json.Unmarshal(raw, &reply) != nil {
		return
	}
	if ch, ok := m.pageRequests.pending.LoadAndDelete(reply.RequestID); ok {
		ch.(chan agentui.Reply) <- reply
	}
}
