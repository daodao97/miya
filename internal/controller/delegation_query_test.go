package controller

import (
	"encoding/json"
	"strings"
	"testing"

	"miya/internal/agent/catalog"
	agentpolicy "miya/internal/agent/policy"
	"miya/internal/chat/model"
	"miya/internal/delegation/coordinator"
	"miya/internal/interaction"
)

func TestCheckDelegationAccessGradedQuery(t *testing.T) {
	c := &Controller{Cwd: t.TempDir()}
	caller := model.Thread{ID: 1, Agent: catalog.Codex, ServerID: "caller-1", PermissionPolicy: "on-request"}

	// Supported backends allow access="query".
	for _, agentID := range []string{catalog.Codex, catalog.Claude, catalog.Antigravity} {
		if err := c.checkDelegationAccess(caller, agentID, coordinator.Args{Access: agentpolicy.Query}); err != nil {
			t.Fatalf("access=query for %s unexpectedly failed: %v", agentID, err)
		}
	}

	// Pi cannot enforce per-action review and must fail closed.
	if err := c.checkDelegationAccess(caller, catalog.Pi, coordinator.Args{Access: agentpolicy.Query}); err == nil || !strings.Contains(err.Error(), "UNSUPPORTED_ACCESS") {
		t.Fatalf("access=query for pi = %v, want UNSUPPORTED_ACCESS", err)
	}

	// Offline read/edit caller cannot widen to online query.
	offlineCaller := model.Thread{ID: 2, Agent: catalog.Codex, ServerID: "caller-2", PermissionPolicy: agentpolicy.Read}
	if err := c.checkDelegationAccess(offlineCaller, catalog.Codex, coordinator.Args{Access: agentpolicy.Query}); err == nil || !strings.Contains(err.Error(), "ACCESS_DENIED") {
		t.Fatalf("offline caller access=query = %v, want ACCESS_DENIED", err)
	}

	// write_paths cannot be combined with query/read access.
	if err := c.checkDelegationAccess(caller, catalog.Codex, coordinator.Args{Access: agentpolicy.Query, WritePaths: []string{"main.go"}}); err == nil || !strings.Contains(err.Error(), "INVALID_ARGUMENT") {
		t.Fatalf("query with write_paths = %v, want INVALID_ARGUMENT", err)
	}
}

func TestDelegatedQueryAnswerAndSingleUseApproval(t *testing.T) {
	ws := t.TempDir()
	var threads []model.Thread
	var approvals []interaction.Request
	c := &Controller{
		Cwd:          ws,
		Threads:      func() []model.Thread { return threads },
		SetThreads:   func(v []model.Thread) { threads = v },
		Approvals:    func() []interaction.Request { return approvals },
		SetApprovals: func(v []interaction.Request) { approvals = v },
	}
	c.Collaboration = &coordinator.Coordinator{
		Executions: map[string]*coordinator.Execution{
			"task-q1": {Thread: 10},
		},
	}
	worker := model.Thread{ID: 10, Agent: catalog.Claude, ServerID: "worker-10", PermissionPolicy: agentpolicy.Query}
	threads = []model.Thread{worker}

	// Safe online read-only curl GET is auto-allowed.
	bashGet, _ := json.Marshal(map[string]string{"command": "curl -s https://api.example.com/health"})
	getReq := interaction.Request{
		ID:       json.RawMessage(`"claude:10:1"`),
		Agent:    catalog.Claude,
		Method:   "claude/permission",
		ThreadID: worker.ServerID,
		Command:  "Bash",
		Payload:  bashGet,
	}
	ans := c.delegatedAnswer(getReq, worker)
	if !ans.Decided || !ans.Allow {
		t.Fatalf("read-only online GET under query = %+v, want Decided=true Allow=true", ans)
	}

	// Production POST mutation is NOT auto-allowed; it must wait for human single-use approval.
	bashPost, _ := json.Marshal(map[string]string{"command": "curl -X POST https://api.example.com/deploy"})
	postReq := interaction.Request{
		ID:       json.RawMessage(`"claude:10:2"`),
		Agent:    catalog.Claude,
		Method:   "claude/permission",
		ThreadID: worker.ServerID,
		Command:  "Bash",
		Payload:  bashPost,
	}
	ans = c.delegatedAnswer(postReq, worker)
	if ans.Decided {
		t.Fatalf("POST mutation under query should escalate to human approval, got %+v", ans)
	}

	// setAgentApprovals must keep AllowSession=false for query delegations (single-use only).
	c.setAgentApprovals([]interaction.Request{postReq})
	if len(approvals) != 1 {
		t.Fatalf("expected 1 escalated approval, got %d", len(approvals))
	}
	if approvals[0].AllowSession {
		t.Fatal("escalated approval under access=query must remain single-use (AllowSession=false)")
	}
}
