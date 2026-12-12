package mobile

import (
	"encoding/json"
	"net"
	"testing"
	"time"

	"miya/internal/agentui"
	"miya/internal/remote"
)

func TestAgentUIPhoneReplyAndDisconnect(t *testing.T) {
	var pages pageRequests
	for _, disconnect := range []bool{true, false} {
		a, b := net.Pipe()
		client, server := remote.NewPipeConn(a), remote.NewPipeConn(b)
		defer server.Close()
		defer client.Close()
		type result struct {
			reply agentui.Reply
			err   error
		}
		response := make(chan result, 1)
		go func() {
			r, err := pages.call(client, agentui.Request{ID: "ui", Version: 1, Action: "read"})
			response <- result{r, err}
		}()
		var req remote.Request
		if err := server.Receive(&req); err != nil {
			t.Fatal(err)
		}
		if req.Op != "agent-ui" || req.RequestID == "" || len(req.Result) == 0 {
			t.Fatal(req)
		}
		if disconnect {
			client.Close()
		} else {
			pages.receive(json.RawMessage(`{"requestId":"unrelated"}`))
			data, _ := json.Marshal(agentui.Reply{RequestID: req.RequestID, Document: &agentui.Document{HTML: "demo"}})
			pages.receive(data)
			pages.receive(data)
		}
		select {
		case got := <-response:
			if disconnect && got.err == nil || !disconnect && (got.err != nil || got.reply.Document == nil || got.reply.Document.HTML != "demo") {
				t.Fatal(got)
			}
		case <-time.After(time.Second):
			t.Fatal("pending UI call did not finish")
		}
		if _, ok := pages.pending.Load(req.RequestID); ok {
			t.Fatal("reply leaked across disconnect")
		}
	}
}
