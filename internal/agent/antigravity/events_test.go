package antigravity

import (
	"bufio"
	"encoding/json"
	"strings"
	"testing"

	"miya/internal/agent/antigravity/native"
	"miya/internal/chat/model"
	"miya/internal/chat/presentation"
	dg "miya/internal/delegation"
	"miya/internal/memory/manager"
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

func TestProjectionRecognizesRunMCPToolTitles(t *testing.T) {
	for _, tc := range []struct {
		tool, rawInput, arguments string
	}{
		{"list_threads", `{"toolSummary":"List threads"}`, `{}`},
		{"read_thread", `{"id":"probe-id","toolSummary":"Read thread"}`, `{"id":"probe-id"}`},
		{"search_memory", `{"query":"project"}`, `{"query":"project"}`},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			var messages []model.Message
			p := projection{prefix: "turn"}
			title := "Run mcp_miya_" + tc.tool
			p.apply(&messages, native.Update{
				Type: "tool_call",
				ToolCall: native.ToolCall{
					ID: "call", Title: title, Status: "in_progress", RawInput: json.RawMessage(tc.rawInput),
				},
			}, 1, func() int { return 1 })
			message := messages[0]
			call, ok := presentation.ToolCall(message)
			if !ok || call.Server != "miya" || call.Name != tc.tool || string(call.Arguments) != tc.arguments {
				t.Fatalf("MCP caller evidence = %+v, ok = %v", call, ok)
			}
			if message.Status != "inProgress" || message.Presentation.Title != title || message.Presentation.Content != tc.rawInput {
				t.Fatalf("tool activity = %+v", message)
			}
		})
	}
}

func TestProjectionRecognizesLazyCallMCPTool(t *testing.T) {
	const wire = `
{"sessionUpdate":"tool_call","toolCallId":"call_1","name":"call_mcp_tool","status":"in_progress","kind":"execute","title":"MCP Tool search_memory","rawInput":{"Arguments":{"alternates":["start","docker compose"],"query":"启动服务"},"ServerName":"miya","ToolName":"search_memory"}}
{"sessionUpdate":"tool_call_update","toolCallId":"call_1","status":"completed","kind":"execute","content":[{"type":"content","content":{"type":"text","text":"0 memories"}}]}
{"sessionUpdate":"tool_call","toolCallId":"call_2","name":"call_mcp_tool","status":"in_progress","kind":"execute","title":"MCP Tool list_projects","rawInput":{"Arguments":null,"ServerName":"miya","ToolName":"list_projects"}}
{"sessionUpdate":"tool_call","toolCallId":"call_3","name":"call_mcp_tool","status":"in_progress","kind":"execute","title":"MCP Tool start_task","rawInput":{"Arguments":{"request_id":"req-1","title":"Inspect","task":"Check health","agent":"codex"},"ServerName":"miya","ToolName":"start_task"}}
{"sessionUpdate":"tool_call","toolCallId":"call_4","name":"call_mcp_tool","status":"in_progress","kind":"execute","title":"MCP Tool search_memory","rawInput":{"Arguments":{"query":"external"},"ServerName":"other","ToolName":"search_memory"}}
`
	var messages []model.Message
	p := projection{prefix: "turn"}
	i := 0
	lines := strings.Split(strings.TrimSpace(wire), "\n")
	applyLine := func(line string) {
		var u native.Update
		if err := json.Unmarshal([]byte(line), &u); err != nil {
			t.Fatal(err)
		}
		p.apply(&messages, u, 1, func() int { i++; return i })
	}

	applyLine(lines[0])
	call, ok := presentation.ToolCall(messages[0])
	if !ok || call.Server != "miya" || call.Name != "search_memory" || string(call.Arguments) != `{"alternates":["start","docker compose"],"query":"启动服务"}` {
		t.Fatalf("live lazy MCP caller evidence = %+v, ok = %v", call, ok)
	}
	if messages[0].Status != "inProgress" || messages[0].Presentation.Action != "" {
		t.Fatalf("live lazy MCP presentation = %+v", messages[0])
	}

	applyLine(lines[1])
	call, ok = presentation.ToolCall(messages[0])
	if !ok || call.Server != "miya" || call.Name != "search_memory" || string(call.Arguments) != `{"alternates":["start","docker compose"],"query":"启动服务"}` {
		t.Fatalf("completed lazy MCP caller evidence = %+v, ok = %v", call, ok)
	}
	if messages[0].Status != "completed" || messages[0].Presentation.Content != "0 memories" || messages[0].Presentation.Action != "" {
		t.Fatalf("completed lazy MCP presentation = %+v", messages[0])
	}
	if summary := presentation.SummarizeActivities(messages[:1]); summary.Label != "1 activity" {
		t.Fatalf("lazy MCP summary label = %q, want 1 activity", summary.Label)
	}

	applyLine(lines[2])
	if call, ok := presentation.ToolCall(messages[1]); !ok || call.Server != "miya" || call.Name != "list_projects" || string(call.Arguments) != `{}` {
		t.Fatalf("null-arguments lazy MCP caller evidence = %+v, ok = %v", call, ok)
	}

	applyLine(lines[3])
	if reqID, card, ok := presentation.DelegationCall(messages[2]); !ok || reqID != "req-1" || card.Title != "Inspect" {
		t.Fatalf("lazy MCP delegation card = (%q, %+v, %v)", reqID, card, ok)
	}

	applyLine(lines[4])
	if call, ok := presentation.ToolCall(messages[3]); !ok || call.Server != "other" || call.Name != "search_memory" {
		t.Fatalf("non-miya lazy MCP server = %+v, ok = %v", call, ok)
	}
}

func TestProjectionSemanticActionsDiffsUsageAndPlan(t *testing.T) {
	var messages []model.Message
	p := projection{prefix: "turn"}
	nextID := 0
	gen := func() int { nextID++; return nextID }

	p.apply(&messages, native.Update{
		Type:      "agent_thought_chunk",
		MessageID: "th1",
		Content:   native.Content{Text: "Inspecting the presentation pipeline."},
	}, 1000, gen)
	if got := presentation.Message(messages[0]).Title; got != "Thinking…" {
		t.Fatalf("live reasoning title = %q, want Thinking…", got)
	}

	p.apply(&messages, native.Update{
		Type: "tool_call",
		ToolCall: native.ToolCall{
			ID: "r1", Title: "Read events.go", Kind: "read", Status: "completed",
			Locations: []struct{ Path string }{{Path: "internal/agent/antigravity/events.go"}},
		},
	}, 7000, gen)
	if got := presentation.Message(messages[0]).Title; got != "Thought for 6s" {
		t.Fatalf("completed reasoning title = %q, want Thought for 6s", got)
	}

	old := "a := 1\n"
	p.apply(&messages, native.Update{
		Type: "tool_call",
		ToolCall: native.ToolCall{
			ID: "e1", Title: "Edit events.go", Kind: "edit", Status: "completed",
			Content: []native.Content{{Type: "diff", Path: "internal/agent/antigravity/events.go", OldText: &old, NewText: "a := 2\nb := 3\n"}},
		},
	}, 8000, gen)
	if messages[2].Presentation.Format != "files" || len(messages[2].Presentation.Changes) != 1 {
		t.Fatalf("diff tool presentation = %+v", messages[2].Presentation)
	}

	p.apply(&messages, native.Update{
		Type: "tool_call",
		ToolCall: native.ToolCall{
			ID: "c1", Kind: "execute", Status: "completed",
			RawInput: json.RawMessage(`{"toolSummary":"Run unit tests"}`),
		},
	}, 9000, gen)
	if messages[3].Presentation.Title != "Run unit tests" || messages[3].Presentation.Action != "execute" {
		t.Fatalf("fallback summary title = %+v", messages[3].Presentation)
	}

	p.apply(&messages, native.Update{
		Type: "plan",
		Entries: []native.PlanEntry{
			{Content: "Read", Status: "done"},
			{Content: "Skip", Status: "skipped"},
		},
	}, 10000, gen)
	if messages[4].Status != "completed" || messages[4].Presentation.Plan[0].Status != "completed" || messages[4].Presentation.Plan[1].Status != "skipped" {
		t.Fatalf("plan normalization = %+v", messages[4])
	}

	summary := presentation.SummarizeActivities(messages[1:4])
	if summary.Label != "Edited 1 file · Read 1 file · Ran 1 command" || summary.DiffStats != (model.DiffLineStats{Added: 2, Deleted: 1}) {
		t.Fatalf("summary = %+v", summary)
	}
	files := presentation.TurnFiles(messages)
	if len(files) != 1 || files[0].Path != "internal/agent/antigravity/events.go" || files[0].Stats != (model.DiffLineStats{Added: 2, Deleted: 1}) {
		t.Fatalf("turn files = %+v", files)
	}

	var th model.Thread
	applyUsageUpdate(&th, native.Update{Used: 4200, OutputTokens: 120, ThoughtTokens: 80})
	applyUsageUpdate(&th, native.Update{Usage: &native.TokenUsage{TotalTokens: 5000, OutputTokens: 50}})
	if th.Tokens != 5000 || th.TurnOutputTokens == nil || *th.TurnOutputTokens != 250 {
		t.Fatalf("usage update = tokens:%d turnOut:%v", th.Tokens, th.TurnOutputTokens)
	}
}

func TestProjectionCompletesChunksAtStreamBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name, firstID, secondID, replyID string
	}{
		{name: "with message IDs", firstID: "thought-1", secondID: "thought-2", replyID: "reply"},
		{name: "without message IDs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var messages []model.Message
			p := projection{prefix: "turn"}
			id := 0
			updates := []native.Update{
				{Type: "agent_thought_chunk", MessageID: tc.firstID, Content: native.Content{Text: "First thought"}},
				{Type: "tool_call", ToolCall: native.ToolCall{ID: "call", Status: "in_progress"}},
				{Type: "agent_thought_chunk", MessageID: tc.secondID, Content: native.Content{Text: "Second thought"}},
				{Type: "agent_message_chunk", MessageID: tc.replyID, Content: native.Content{Text: "Reply"}},
				{Type: "agent_message_chunk", MessageID: tc.replyID, Content: native.Content{Text: " continues"}},
			}
			for i, u := range updates {
				p.apply(&messages, u, int64(i+1), func() int { id++; return id })
			}
			want := []struct {
				kind, content, status string
				completedAt           int64
			}{
				{"reasoning", "First thought", "completed", 2},
				{"tool", "", "inProgress", 0},
				{"reasoning", "Second thought", "completed", 4},
				{"agentMessage", "Reply continues", "inProgress", 0},
			}
			if len(messages) != len(want) {
				t.Fatalf("messages = %+v, want %d items", messages, len(want))
			}
			for i, w := range want {
				m := messages[i]
				if m.Kind != w.kind || m.Content != w.content || m.Status != w.status || m.CompletedAtMs != w.completedAt {
					t.Errorf("messages[%d] = %+v, want %+v", i, m, w)
				}
			}
		})
	}
}

func TestProjectionReopensKnownChunk(t *testing.T) {
	var messages []model.Message
	p := projection{prefix: "turn"}
	var now int64
	apply := func(u native.Update) {
		now++
		p.apply(&messages, u, now, func() int { return int(now) })
	}
	apply(native.Update{Type: "tool_call", ToolCall: native.ToolCall{ID: "call", Status: "completed"}})
	apply(native.Update{Type: "agent_thought_chunk", MessageID: "thought", Content: native.Content{Text: "First"}})
	apply(native.Update{Type: "tool_call_update", ToolCall: native.ToolCall{ID: "call", Title: "Updated title"}})
	if tool, thought := messages[0], messages[1]; tool.Status != "completed" || tool.CompletedAtMs != 1 || thought.Status != "completed" || thought.CompletedAtMs != 3 {
		t.Fatalf("after tool update: tool = %+v, thought = %+v", tool, thought)
	}
	apply(native.Update{Type: "agent_thought_chunk", MessageID: "thought", Content: native.Content{Text: " again"}})
	if thought := messages[1]; len(messages) != 2 || thought.Content != "First again" || thought.Presentation.Content != thought.Content || thought.Status != "inProgress" || thought.CompletedAtMs != 0 {
		t.Fatalf("after resuming thought: messages = %+v", messages)
	}
	apply(native.Update{Type: "agent_thought_chunk", MessageID: "other", Content: native.Content{Text: "Another thought"}})
	apply(native.Update{Type: "plan"})
	if first, second := messages[1], messages[2]; first.Status != "completed" || first.CompletedAtMs != 5 || second.Status != "completed" || second.CompletedAtMs != 6 {
		t.Fatalf("after plan: first thought = %+v, second thought = %+v", first, second)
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

	lazyReadOnly := native.ToolCall{
		Name:     "call_mcp_tool",
		Title:    "MCP Tool update_status",
		Kind:     "execute",
		RawInput: json.RawMessage(`{"ServerName":"miya","ToolName":"update_status","Arguments":{"purpose":"test"}}`),
	}
	for _, policy := range []string{"read", "edit", "on-request", "on-failure", "never"} {
		if option, auto := autoPermission(policy, lazyReadOnly); option != "allow_once" || !auto {
			t.Errorf("lazy miya read-only tool under %s = (%q, %v), want (allow_once, true)", policy, option, auto)
		}
	}

	lazyMutating := native.ToolCall{
		Name:     "call_mcp_tool",
		Title:    "MCP Tool start_task",
		Kind:     "execute",
		RawInput: json.RawMessage(`{"ServerName":"miya","ToolName":"start_task","Arguments":{"request_id":"r1","task":"x"}}`),
	}
	if option, auto := autoPermission("read", lazyMutating); option != "reject_once" || !auto {
		t.Errorf("lazy miya mutating tool under read = (%q, %v), want (reject_once, true)", option, auto)
	}
	if option, auto := autoPermission("on-request", lazyMutating); option != "" || auto {
		t.Errorf("lazy miya mutating tool under on-request = (%q, %v), want (\"\", false)", option, auto)
	}

	lazyExternal := native.ToolCall{
		Name:     "call_mcp_tool",
		Title:    "MCP Tool search_memory",
		Kind:     "execute",
		RawInput: json.RawMessage(`{"ServerName":"other","ToolName":"search_memory","Arguments":{"query":"x"}}`),
	}
	if option, auto := autoPermission("read", lazyExternal); option != "reject_once" || !auto {
		t.Errorf("external lazy MCP tool under read = (%q, %v), want (reject_once, true)", option, auto)
	}
	if option, auto := autoPermission("on-request", lazyExternal); option != "" || auto {
		t.Errorf("external lazy MCP tool under on-request = (%q, %v), want (\"\", false)", option, auto)
	}
}

func TestProjectionMapsUpdateStepsToolCallsAndUpgradesSavedHistory(t *testing.T) {
	const wire = `
{"sessionUpdate":"tool_call","toolCallId":"steps_1","name":"update_steps","title":"Run update_steps","kind":"other","status":"in_progress","rawInput":{"steps":[{"title":"Inspect ACP schema","status":"in_progress"},{"title":"Wire checklist hoisting","status":"pending"},{"title":"Verify snapshot tests","status":"pending"}]}}
{"sessionUpdate":"tool_call_update","toolCallId":"steps_1","status":"completed","content":[{"type":"content","content":{"type":"text","text":"OK"}}]}
{"sessionUpdate":"tool_call","toolCallId":"read_1","title":"Read events.go","kind":"read","status":"completed","locations":[{"path":"internal/agent/antigravity/events.go"}]}
{"sessionUpdate":"tool_call","toolCallId":"steps_2","title":"Run update_steps","kind":"other","status":"in_progress","rawInput":{"steps":[{"title":"Inspect ACP schema","status":"done"},{"title":"Wire checklist hoisting","status":"failed"},{"title":"Verify snapshot tests","status":"skipped"}]}}
{"sessionUpdate":"tool_call_update","toolCallId":"steps_2","status":"completed","rawOutput":"\"OK\""}
{"sessionUpdate":"agent_message_chunk","messageId":"ans","content":{"type":"text","text":"All done."}}
`
	var messages []model.Message
	p := projection{prefix: "turn"}
	next := 0
	for _, line := range strings.Split(strings.TrimSpace(wire), "\n") {
		var u native.Update
		if err := json.Unmarshal([]byte(line), &u); err != nil {
			t.Fatal(err)
		}
		p.apply(&messages, u, 10, func() int { next++; return next })
	}

	if len(messages) != 4 {
		t.Fatalf("messages len = %d, want 4: %+v", len(messages), messages)
	}
	for _, idx := range []int{0, 2} {
		m := messages[idx]
		if m.Kind != "plan" || m.Status != "completed" || m.Content != "" || m.Presentation.Content != "" {
			t.Fatalf("messages[%d] = %+v, pres = %+v", idx, m, m.Presentation)
		}
	}
	plan, body := presentation.ExtractTurnPlan(messages)
	if len(plan.Steps) != 3 ||
		plan.Steps[0] != (model.PresentedPlanStep{Step: "Inspect ACP schema", Status: "completed"}) ||
		plan.Steps[1] != (model.PresentedPlanStep{Step: "Wire checklist hoisting", Status: "failed"}) ||
		plan.Steps[2] != (model.PresentedPlanStep{Step: "Verify snapshot tests", Status: "skipped"}) {
		t.Fatalf("extracted plan = %+v", plan)
	}
	if got := presentation.PlanSummaryLabel(plan.Steps); got != "Plan · 1 / 3 completed · 1 failed · 1 skipped" {
		t.Fatalf("summary label = %q", got)
	}
	if len(body) != 2 || body[0].Presentation.Title != "Read events.go" || body[1].Role != "assistant" {
		t.Fatalf("filtered body = %+v", body)
	}

	// Saved pre-migration Antigravity history with Kind=="tool" and raw JSON steps
	// should upgrade cleanly on readHistory.
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	rawSteps := `{"steps":[{"status":"done","title":"Step A"},{"status":"in_progress","title":"Step B"}]}`
	legacy := []model.Message{
		{
			ID: 1, Role: "activity", Kind: "tool", Status: "completed", Content: rawSteps,
			Presentation: &model.MessagePresentation{Title: "Run update_steps", Content: rawSteps, Format: "text"},
		},
	}
	if err := saveHistory("legacy-steps", legacy); err != nil {
		t.Fatal(err)
	}
	loaded, err := readHistory("legacy-steps")
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded) != 1 || loaded[0].Kind != "plan" || loaded[0].Content != "" || len(loaded[0].Presentation.Plan) != 2 ||
		loaded[0].Presentation.Plan[0].Status != "completed" || loaded[0].Presentation.Plan[1].Status != "inProgress" {
		t.Fatalf("upgraded legacy history = %+v, pres = %+v", loaded, loaded[0].Presentation)
	}
}

type activityTestHost struct {
	Host
	thread model.Thread
	run    *Run
	nextID int
}

func (h *activityTestHost) Dispatch(fn func())                      { fn() }
func (h *activityTestHost) Run(int) *Run                            { return h.run }
func (h *activityTestHost) SetRun(_ int, r *Run)                    { h.run = r }
func (h *activityTestHost) ThreadWithID(int) model.Thread           { return h.thread }
func (h *activityTestHost) NextID() int                             { h.nextID++; return h.nextID }
func (h *activityTestHost) State() State                            { return State{} }
func (h *activityTestHost) Cancelled(error) bool                    { return false }
func (h *activityTestHost) Memories() *manager.Manager              { return &manager.Manager{} }
func (h *activityTestHost) FinishPausedDelivery(string, error) bool { return false }
func (h *activityTestHost) ManagedResult(int, dg.State, string)     {}
func (h *activityTestHost) DrainQueue(int)                          {}
func (h *activityTestHost) Update(_ int, fn func(*model.Thread))    { fn(&h.thread) }

func TestStreamingDoesNotBumpLastActivityUntilFinish(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	host := &activityTestHost{
		thread: model.Thread{ID: 1, ServerID: "sess-1", Busy: true, LastActivityAt: 100},
	}
	run := &Run{
		epoch:         "turn-1",
		sessionID:     "sess-1",
		streaming:     true,
		promptWritten: make(chan struct{}),
		projection:    projection{prefix: "turn-1"},
	}
	close(run.promptWritten)
	host.run = run

	adapter := New(host)
	handle := adapter.handler(run, 1, t.TempDir())
	for _, raw := range []string{
		`{"sessionId":"sess-1","update":{"sessionUpdate":"agent_thought_chunk","messageId":"m1","content":{"type":"text","text":"thinking..."}}}`,
		`{"sessionId":"sess-1","update":{"sessionUpdate":"tool_call","toolCallId":"t1","title":"Read file","kind":"read","status":"in_progress"}}`,
		`{"sessionId":"sess-1","update":{"sessionUpdate":"agent_message_chunk","messageId":"m2","content":{"type":"text","text":"hello"}}}`,
	} {
		handle(nil, "session/update", nil, json.RawMessage(raw))
	}
	if host.thread.LastOutputAtMs == 0 {
		t.Fatal("streaming did not update LastOutputAtMs")
	}
	host.thread.LastOutputAtMs = 1
	handle(nil, "session/update", nil, json.RawMessage(`{"sessionId":"sess-1","update":{"sessionUpdate":"usage_update","used":512,"outputTokens":42}}`))
	if host.thread.LastOutputAtMs <= 1 {
		t.Fatalf("usage_update did not refresh LastOutputAtMs: %d", host.thread.LastOutputAtMs)
	}
	if host.thread.LastActivityAt != 100 {
		t.Fatalf("streaming bumped LastActivityAt to %d, want 100", host.thread.LastActivityAt)
	}

	adapter.finish(run, 1, model.SendRequest{}, "end_turn", nil)
	if host.thread.Busy {
		t.Fatal("thread still busy after finish")
	}
	if host.thread.CompletedAtMs <= 100 || host.thread.LastActivityAt != host.thread.CompletedAtMs {
		t.Fatalf("completion did not update LastActivityAt to CompletedAtMs: completed=%d activity=%d", host.thread.CompletedAtMs, host.thread.LastActivityAt)
	}
}
