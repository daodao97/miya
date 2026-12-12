package controller

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	agentmeta "miya/internal/agent/catalog"
	"miya/internal/agentui"
	"miya/internal/async"
	"miya/internal/chat/model"
	"miya/internal/mcp"
	mcpproto "miya/internal/mcp/protocol"
	"miya/internal/remote"
	svcproto "miya/internal/service/protocol"
)

func TestAgentUIFromMCPToPhone(t *testing.T) {
	for _, backend := range []string{agentmeta.Codex, agentmeta.Claude, agentmeta.Pi, agentmeta.Antigravity} {
		t.Run(backend, func(t *testing.T) {
			c := &Controller{}
			c.ReferenceSource = strings.Repeat("a", 32)
			c.Cwd = t.TempDir()
			ready := make(chan struct{}, 4)
			c.uiStore = agentui.New("", func() { ready <- struct{}{} })
			defer c.uiStore.Stop()
			raw := json.RawMessage(`{"html":"<h1>Test</h1>","waitForResponse":true}`)
			item := model.Message{ID: 3, ItemID: "tool", Role: "tool", Kind: "mcpToolCall", Status: "inProgress", Item: &model.Activity{Server: "miya", Tool: "show_ui", Arguments: raw}}
			if backend == agentmeta.Claude || backend == agentmeta.Pi {
				item.Kind, item.Item, item.Content = "claudeTool", nil, "mcp__miya__show_ui\n"+string(raw)
			}
			thread := model.Thread{ID: 7, Agent: backend, ServerID: "session", Busy: true, PermissionPolicy: "never", Messages: []model.Message{item}}
			c.Threads = func() []model.Thread { return []model.Thread{thread} }
			req := mcpproto.Request{Tool: "show_ui", Arguments: raw}
			thread.ReadOnly = true
			if _, err := c.agentUITool(t.Context(), req); err == nil {
				t.Fatal("read-only caller accepted")
			}
			thread.ReadOnly = false
			req.Arguments = json.RawMessage(`{"html":"different"}`)
			if _, err := c.agentUITool(t.Context(), req); err == nil {
				t.Fatal("unverified call accepted")
			}

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			call := func(op string, args, out any) error {
				input, err := json.Marshal(args)
				if err != nil {
					return err
				}
				v, err := c.ServiceRequest(svcproto.Request{Context: ctx, Op: op, Args: input})
				if err != nil {
					return err
				}
				reply, err := v.(async.Reply)()
				if err != nil {
					return err
				}
				data, err := json.Marshal(reply)
				if err != nil {
					return err
				}
				return json.Unmarshal(data, out)
			}
			server := mcp.NewServer(c.Cwd, call, time.Sleep)
			result := make(chan string, 1)
			go func() {
				v, err := server.CallTool("show_ui", raw)
				if err != nil {
					v = err.Error()
				}
				result <- v
			}()
			select {
			case <-ready:
			case v := <-result:
				t.Fatal(v)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			pages := agentui.ForThread(c.uiStore.List(), c.ReferenceSource, thread)
			if len(pages) != 1 || pages[0].Item != "tool" || !pages[0].Waiting {
				t.Fatal(pages)
			}
			var desktop agentui.Reply
			if err := call("agentUI", pages[0].Request("read"), &desktop); err != nil || desktop.Document.HTML != "<h1>Test</h1>" {
				t.Fatal(desktop, err)
			}
			phone := phoneSession{c: c, send: func(f remote.Frame) bool {
				var response agentui.Reply
				if f.Type != "agent-ui" || json.Unmarshal(f.Data, &response) != nil || response.RequestID != "phone1" || response.Error != "" {
					t.Fatalf("bad phone acknowledgement %s", f.Data)
				}
				return true
			}}
			q := pages[0].Request("submit")
			q.Data = json.RawMessage(`{"ok":true}`)
			data, _ := json.Marshal(q)
			if !phoneRequests["agent-ui"](&phone, remote.Request{RequestID: "phone1", Result: data}) {
				t.Fatal("connection interrupted")
			}
			if err := call("agentUI", q, &desktop); err == nil {
				t.Fatal("duplicate desktop submission accepted")
			}
			select {
			case v := <-result:
				var got agentui.Result
				if json.Unmarshal([]byte(v), &got) != nil || got.Status != agentui.Submitted || string(got.Data) != string(q.Data) || got.ID != q.ID {
					t.Fatalf("wrong response %s", v)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		})
	}
}
