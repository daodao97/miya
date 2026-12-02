package antigravity

import (
	"bufio"
	"encoding/json"
	"strings"
	"testing"

	"miya/internal/agent/antigravity/native"
	"miya/internal/chat/model"
	"miya/internal/chat/presentation"
)

func TestProjectionMergesACPUpdates(t *testing.T) {
	const fixture = `
{"sessionUpdate":"user_message_chunk","messageId":"u","content":{"type":"text","text":"inspect"}}
{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"Check."}}
{"sessionUpdate":"agent_message_chunk","messageId":"a","content":{"type":"text","text":"First"}}
{"sessionUpdate":"agent_message_chunk","messageId":"a","content":{"type":"text","text":" message."}}
{"sessionUpdate":"tool_call","toolCallId":"call","title":"MCP tool: miya/start_task","kind":"other","status":"in_progress","rawInput":{"agent":"antigravity"}}
{"sessionUpdate":"tool_call_update","toolCallId":"call","status":"completed","content":[{"type":"content","content":{"type":"text","text":"Tool result"}}]}
{"sessionUpdate":"plan","entries":[{"content":"Check","status":"in_progress"}]}
{"sessionUpdate":"plan","entries":[{"content":"Check","status":"completed"}]}
{"sessionUpdate":"agent_message_chunk","messageId":"b","content":{"type":"text","text":"Finished."}}
`
	var messages []model.Message
	p := projection{prefix: "turn"}
	i := 0
	scanner := bufio.NewScanner(strings.NewReader(strings.TrimSpace(fixture)))
	for scanner.Scan() {
		var u native.Update
		if err := json.Unmarshal(scanner.Bytes(), &u); err != nil {
			t.Fatal(err)
		}
		p.apply(&messages, u, 1, func() int { i++; return i })
	}
	if len(messages) != 6 {
		t.Fatalf("messages = %+v", messages)
	}
	if m := messages[2]; m.Role != "assistant" || m.Presentation.Content != "First message." {
		t.Fatalf("message chunks = %+v", m)
	}
	tool := messages[3]
	if tool.Status != "completed" || tool.Presentation.Title != "MCP tool: miya/start_task" || tool.Presentation.Content != "Tool result" {
		t.Fatalf("merged tool = %+v", tool)
	}
	if call, ok := presentation.ToolCall(tool); !ok || call.Name != "start_task" || string(call.Arguments) != `{"agent":"antigravity"}` {
		t.Fatalf("MCP caller evidence = %+v, ok = %v", call, ok)
	}
	if steps := messages[4].Presentation.Plan; len(steps) != 1 || steps[0].Status != "completed" {
		t.Fatalf("plan = %+v", steps)
	}
	finishMessages(messages, "interrupted", 2)
	if messages[3].Status != "completed" || messages[5].Status != "interrupted" {
		t.Fatalf("turn finalization overwrote terminal status or missed pending update")
	}
}

func TestLocalArchiveAndDelete(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	for _, id := range []string{"archive", "../delete"} {
		if !Visible(id) {
			t.Fatal("new session should be visible")
		}
		if err := saveHistory(id, []model.Message{{Role: "assistant", Content: "reply"}}); err != nil {
			t.Fatal(err)
		}
		deleted := id != "archive"
		if err := hideSession(id, deleted); err != nil || Visible(id) {
			t.Fatalf("hidden = %v, error = %v", !Visible(id), err)
		}
		if messages, err := readHistory(id); (err != nil) != deleted || (!deleted && len(messages) != 1) {
			t.Fatalf("deleted = %v, messages = %+v, error = %v", deleted, messages, err)
		}
	}
}

func TestPermissionModes(t *testing.T) {
	for _, tt := range []struct {
		policy, kind, mode, option string
		auto                       bool
	}{
		{"read", "execute", "plan", "reject_once", true},
		{"read", "read", "plan", "allow_once", true},
		{"edit", "execute", "accept-edits", "reject_once", true},
		{"never", "execute", "default", "allow_once", true},
		{"on-request", "execute", "default", "", false},
		{"on-failure", "execute", "auto", "", false},
	} {
		option, auto := autoPermission(tt.policy, native.ToolCall{Kind: tt.kind})
		if mode := permissionMode(tt.policy); mode != tt.mode || option != tt.option || auto != tt.auto {
			t.Errorf("%s/%s: mode = %s, option = %s, auto = %v", tt.policy, tt.kind, mode, option, auto)
		}
	}
}
