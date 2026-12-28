package controller

import (
	"encoding/json"
	"testing"

	"miya/internal/chat/model"
	"miya/internal/interaction"
	"miya/internal/uiruntime"
)

func TestSetAgentApprovalsMarksAllowSessionAndRemembersPerScope(t *testing.T) {
	c := &Controller{}
	c.Approvals, c.SetApprovals = uiruntime.CreateSignal([]interaction.Request{})
	c.Threads, c.SetThreads = uiruntime.CreateSignal([]model.Thread{
		{ID: 1, Agent: model.AgentClaude, ServerID: "s-1"},
		{ID: 2, Agent: model.AgentClaude, ServerID: "s-2"},
	})

	id1, _ := json.Marshal("claude:1:req-1")
	req1 := interaction.Request{
		ID:       id1,
		Agent:    model.AgentClaude,
		Method:   "claude/permission",
		ThreadID: "s-1",
		Command:  "Bash",
		Payload:  json.RawMessage(`{"command":"go test ./..."}`),
	}
	c.setAgentApprovals([]interaction.Request{req1})
	if len(c.Approvals()) != 1 || !c.Approvals()[0].AllowSession {
		t.Fatalf("expected Claude approval with AllowSession=true, got %+v", c.Approvals())
	}

	// Clicking "Always allow in this conversation" remembers the trusted scope.
	c.Answer(c.Approvals()[0], interaction.Response{Action: interaction.Allow, Remember: true})
	if len(c.Approvals()) != 0 {
		t.Fatalf("expected approval to be cleared, got %+v", c.Approvals())
	}

	// Same thread + same tool (Bash) is remembered and auto-allowed.
	id2, _ := json.Marshal("claude:1:req-2")
	req2 := interaction.Request{
		ID:       id2,
		Agent:    model.AgentClaude,
		Method:   "claude/permission",
		ThreadID: "s-1",
		Command:  "Bash",
		Payload:  json.RawMessage(`{"command":"go build ./..."}`),
	}
	scope2, ok := c.sessionApprovalScope(req2)
	if !ok || !c.RememberedApprovalScope(scope2) {
		t.Fatal("expected second Bash approval in same thread to be remembered")
	}

	// Different tool (Edit) in same thread is NOT remembered.
	id3, _ := json.Marshal("claude:1:req-3")
	req3 := interaction.Request{
		ID:       id3,
		Agent:    model.AgentClaude,
		Method:   "claude/permission",
		ThreadID: "s-1",
		Command:  "Edit",
		Payload:  json.RawMessage(`{"file_path":"a.go"}`),
	}
	c.setAgentApprovals([]interaction.Request{req3})
	if len(c.Approvals()) != 1 || c.Approvals()[0].Command != "Edit" || !c.Approvals()[0].AllowSession {
		t.Fatalf("expected Edit approval to still prompt, got %+v", c.Approvals())
	}

	// Same tool (Bash) in a different thread is NOT remembered.
	id4, _ := json.Marshal("claude:2:req-4")
	req4 := interaction.Request{
		ID:       id4,
		Agent:    model.AgentClaude,
		Method:   "claude/permission",
		ThreadID: "s-2",
		Command:  "Bash",
		Payload:  json.RawMessage(`{"command":"go test ./..."}`),
	}
	c.setAgentApprovals(append(append([]interaction.Request(nil), c.Approvals()...), req4))
	if len(c.Approvals()) != 2 {
		t.Fatalf("expected Bash in different thread to still prompt, got %+v", c.Approvals())
	}
}
