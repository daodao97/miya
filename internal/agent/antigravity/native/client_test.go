package native

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"
)

func TestPromptNDJSON(t *testing.T) {
	in, peerOut := io.Pipe()
	peerIn, out := io.Pipe()
	t.Cleanup(func() {
		peerOut.Close()
		peerIn.Close()
	})
	client := newClient(out)
	events := make(chan Event, 1)
	go func() {
		client.readErr = client.read(in, func(c *Client, method string, id, params json.RawMessage) {
			switch method {
			case "session/update":
				var event Event
				if err := json.Unmarshal(params, &event); err != nil {
					t.Error(err)
				}
				events <- event
			case "session/request_permission":
				var p Permission
				if err := json.Unmarshal(params, &p); err != nil {
					t.Error(err)
				}
				if err := c.Reply(id, p.Outcome("allow_once")); err != nil {
					t.Error(err)
				}
			}
		})
		close(client.done)
	}()

	peer := bufio.NewReader(peerIn)
	go func() {
		request, err := peer.ReadString('\n')
		if err != nil {
			t.Error(err)
			return
		}
		if !strings.Contains(request, `"method":"session/prompt"`) ||
			!strings.Contains(request, `"prompt":[{"type":"text","text":"hello"}]`) {
			t.Errorf("invalid prompt request: %s", request)
		}
		_, _ = io.WriteString(peerOut, `{"jsonrpc":"2.0","method":"session/request_permission","id":"permission-1","params":{"sessionId":"s","toolCall":{"toolCallId":"tool-1","title":"Read file"},"options":[{"kind":"allow_once","optionId":"once"}]}}`+"\n")
		reply, err := peer.ReadString('\n')
		if err != nil {
			t.Error(err)
			return
		}
		if got := strings.TrimSpace(reply); got != `{"jsonrpc":"2.0","id":"permission-1","result":{"outcome":{"optionId":"once","outcome":"selected"}}}` {
			t.Errorf("invalid permission response: %s", reply)
		}
		_, _ = io.WriteString(peerOut, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}}}}`+"\n")
		_, _ = io.WriteString(peerOut, `{"jsonrpc":"2.0","id":1,"result":{"stopReason":"end_turn"}}`+"\n")
		peerOut.Close()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	reason, err := client.Prompt(ctx, "s", []Content{{Type: "text", Text: "hello"}}, nil)
	if err != nil || reason != "end_turn" {
		t.Fatalf("reason = %q, error = %v", reason, err)
	}
	if e := <-events; e.SessionID != "s" || e.Update.Content.Text != "ok" {
		t.Fatalf("update = %+v", e)
	}
	<-client.done
}

func TestSessionWireShapes(t *testing.T) {
	var s Session
	data := `{"sessionId":"s","configOptions":[{"id":"feature","type":"boolean","currentValue":true},{"id":"thought_level","currentValue":"high","options":[{"name":"Think","options":[{"name":"Low","value":"low"},{"name":"High","value":"high"}]}]}]}`
	if err := json.Unmarshal([]byte(data), &s); err != nil {
		t.Fatal(err)
	}
	effort := s.Config("thought_level")
	values := effort.Values()
	if effort.CurrentValue != "high" || len(values) != 2 || values[0].Value != "low" {
		t.Fatalf("effort = %+v, choices = %+v", effort, values)
	}
	data = `{"sessionUpdate":"tool_call","toolCallId":"t","title":"Write","kind":"edit","content":[{"type":"diff","path":"/tmp/file","newText":"new"}]}`
	var update Update
	if err := json.Unmarshal([]byte(data), &update); err != nil || update.ID != "t" || update.Title != "Write" || len(update.ToolCall.Content) != 1 {
		t.Fatalf("update = %+v, error = %v", update, err)
	}
	var p Permission
	if got := p.Outcome("reject_once")["outcome"]["outcome"]; got != "cancelled" {
		t.Fatalf("missing reject-once should cancel, got %q", got)
	}
}
