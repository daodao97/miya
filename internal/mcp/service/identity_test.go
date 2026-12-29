package service_test

import (
	"encoding/json"
	"strings"
	"testing"

	"miya/internal/automation"
	"miya/internal/chat/model"
	"miya/internal/delegation/coordinator"
	mcpproto "miya/internal/mcp/protocol"
	"miya/internal/mcp/service"
)

type snapshotHost struct {
	service.Host
	threads        []model.Thread
	cwd            string
	workspaces     map[int]string
	botWorkspaces  map[string]string
	projects       []mcpproto.ProjectInfo
	automations    *automation.Runner
	submitted      []model.SendRequest
	toggled        map[string]bool
	parentOf       map[int]int
	refSource      string
}

func (h *snapshotHost) Cwd() string                         { return h.cwd }
func (h *snapshotHost) Collaboration() *coordinator.Coordinator { return nil }
func (h *snapshotHost) AllThreads() []model.Thread          { return h.threads }
func (h *snapshotHost) RememberedApprovalScope(string) bool { return false }
func (h *snapshotHost) ThreadWorkspace(id int) string {
	if w, ok := h.workspaces[id]; ok {
		return w
	}
	return h.cwd
}
func (h *snapshotHost) BotIDForWorkspace(ws string) string { return h.botWorkspaces[ws] }
func (h *snapshotHost) RegisteredProjects() []mcpproto.ProjectInfo {
	return h.projects
}
func (h *snapshotHost) Automations() *automation.Runner { return h.automations }
func (h *snapshotHost) AutomationOp(op string, req automation.Request) (any, error) {
	if op == "automationSave" && req.Action == "validate" && req.Automation != nil {
		a := *req.Automation
		if err := a.Normalize(); err != nil {
			return nil, err
		}
		return a, nil
	}
	if op == "automationToggle" {
		if h.toggled == nil {
			h.toggled = map[string]bool{}
		}
		h.toggled[req.ID] = req.Enabled
		return nil, nil
	}
	return nil, nil
}
func (h *snapshotHost) ParentOf(id int) (int, bool) {
	p, ok := h.parentOf[id]
	return p, ok
}
func (h *snapshotHost) ThreadRef(t model.Thread) model.ThreadRef {
	return model.ThreadRef{Source: "0123456789abcdef0123456789abcdef", Backend: model.ThreadAgent(t), SessionID: t.ServerID}
}
func (h *snapshotHost) ThreadTitle(t model.Thread) string { return t.Title }
func (h *snapshotHost) Submit(req model.SendRequest) int {
	h.submitted = append(h.submitted, req)
	return 100 + len(h.submitted)
}
func (h *snapshotHost) ThreadWithID(id int) model.Thread {
	for _, t := range h.threads {
		if t.ID == id {
			return t
		}
	}
	return model.Thread{ID: id, Agent: model.AgentCodex, ServerID: "child"}
}
func (h *snapshotHost) NoteDelegation(model.Thread, int, string) {}

func TestCallerMatchingUsesConversationSnapshotsWithoutController(t *testing.T) {
	message := model.Message{ID: 4, Role: "tool", Kind: "claudeTool", Status: "inProgress", Content: "mcp__miya__search_memory\n{\"query\":\"project\"}"}
	host := &snapshotHost{threads: []model.Thread{{ID: 1, Messages: []model.Message{message}}}}
	api := service.New(host)
	raw := json.RawMessage(`{"query":"project"}`)
	thread, call, err := api.CallerWithArguments("search_memory", raw)
	if err != nil || thread.ID != 1 || call.ID != 4 {
		t.Fatalf("caller was not resolved: %v %+v %+v", err, thread, call)
	}
	host.threads = append(host.threads, model.Thread{ID: 2, Messages: []model.Message{message}})
	if _, _, err := api.CallerWithArguments("search_memory", raw); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("duplicate identity accepted: %v", err)
	}
	if _, _, err := api.CallerWithArguments("search_memory", json.RawMessage(`null`)); err == nil {
		t.Fatal("non-object arguments accepted")
	}
}

func TestGatewayCallerMatchingUsesOuterToolAndArguments(t *testing.T) {
	outerRaw := json.RawMessage(`{"action":"search_memory","args":{"query":"project"}}`)
	innerRaw := json.RawMessage(`{"query":"project"}`)
	message := model.Message{
		ID:      7,
		Role:    "tool",
		Kind:    "claudeTool",
		Status:  "inProgress",
		Content: "mcp__miya__miya_read\n" + string(outerRaw),
	}
	other := model.Message{
		ID:      8,
		Role:    "tool",
		Kind:    "claudeTool",
		Status:  "inProgress",
		Content: `mcp__miya__miya_read` + "\n" + `{"action":"list_projects"}`,
	}
	host := &snapshotHost{threads: []model.Thread{
		{ID: 1, Messages: []model.Message{message}},
		{ID: 2, Messages: []model.Message{other}},
	}}
	api := service.New(host)

	req := mcpproto.Request{
		Tool:            "search_memory",
		Arguments:       innerRaw,
		CallerTool:      "miya_read",
		CallerArguments: outerRaw,
	}
	thread, call, err := api.CallerWithArgumentsForRequest(req)
	if err != nil || thread.ID != 1 || call.ID != 7 {
		t.Fatalf("gateway CallerWithArgumentsForRequest failed: %v %+v %+v", err, thread, call)
	}
	if caller, err := api.CallerForRequest(req); err != nil || caller.ID != 1 {
		t.Fatalf("gateway CallerForRequest failed: %v %+v", err, caller)
	}

	// Forged or mismatched outer arguments must be rejected even when another
	// conversation has an in-progress call to the same gateway tool.
	forged := mcpproto.Request{
		Tool:            "search_memory",
		Arguments:       innerRaw,
		CallerTool:      "miya_read",
		CallerArguments: json.RawMessage(`{"action":"search_memory","args":{"query":"other"}}`),
	}
	if _, _, err := api.CallerWithArgumentsForRequest(forged); err == nil {
		t.Fatal("mismatched gateway arguments were accepted")
	}
	if _, err := api.CallerForRequest(forged); err == nil || err.Error() != mcpproto.CallerUnknown {
		t.Fatalf("mismatched gateway CallerForRequest = %v, want CallerUnknown", err)
	}

	// Ambiguous concurrent gateway calls must surface the ambiguity error
	// immediately instead of collapsing into CallerUnknown.
	host.threads = append(host.threads, model.Thread{ID: 3, Messages: []model.Message{message}})
	if _, err := api.CallerForRequest(req); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("ambiguous gateway CallerForRequest = %v, want ambiguity error", err)
	}
}

func TestBotListProjectsFailsClosedWithoutFallback(t *testing.T) {
	host := &snapshotHost{
		cwd:           "/bot/home",
		botWorkspaces: map[string]string{"/bot/home": "bot-1"},
		projects: []mcpproto.ProjectInfo{
			{Name: "alpha", Path: "/proj/alpha"},
			{Name: "beta", Path: "/proj/beta"},
		},
	}
	api := service.New(host)
	// Without an active matching caller, list_projects must NOT fall back to Cwd (which is a Bot workspace) or r.Workspace.
	if _, err := api.Handle("mcpBot", mcpproto.Request{
		Workspace:       "/bot/home",
		Tool:            "list_projects",
		CallerTool:      "miya_read",
		CallerArguments: json.RawMessage(`{"action":"list_projects"}`),
	}); err == nil || err.Error() != mcpproto.CallerUnknown {
		t.Fatalf("expected CallerUnknown fail-closed, got %v", err)
	}
}

func TestUpdateAutomationToggleRequiresAuthorizedCaller(t *testing.T) {
	stored := automation.Automation{
		ID:           "auto-1",
		Name:         "Nightly",
		Project:      "/proj/alpha",
		Agent:        model.AgentCodex,
		Instructions: "Check tests",
		Schedule:     "0 9 * * *",
		Enabled:      true,
	}
	if err := stored.Normalize(); err != nil {
		t.Fatal(err)
	}
	rn := &automation.Runner{
		Store: automation.Store{
			Automations: []automation.Automation{stored},
		},
	}
	off := false
	req := mcpproto.Request{
		Tool:            "update_automation",
		CallerTool:      "miya_automation",
		CallerArguments: json.RawMessage(`{"action":"update_automation","args":{"id":"auto-1","enabled":false}}`),
		Auto:            &mcpproto.AutomationArgs{ID: "auto-1", Enabled: &off},
	}
	callMsg := model.Message{
		ID:      1,
		Role:    "tool",
		Kind:    "claudeTool",
		Status:  "inProgress",
		Content: "mcp__miya__miya_automation\n" + string(req.CallerArguments),
	}

	// 1. Unknown caller denied.
	host := &snapshotHost{automations: rn, workspaces: map[int]string{}, botWorkspaces: map[string]string{}}
	api := service.New(host)
	if _, err := api.Handle("mcpAutomationUpdate", req); err == nil || err.Error() != mcpproto.CallerUnknown {
		t.Fatalf("unknown caller toggle = %v, want CallerUnknown", err)
	}

	// 2. Non-bot caller in another project denied.
	host.threads = []model.Thread{{ID: 10, Agent: model.AgentClaude, ServerID: "s1", Messages: []model.Message{callMsg}}}
	host.workspaces[10] = "/proj/beta"
	if _, err := api.Handle("mcpAutomationUpdate", req); err == nil || !strings.Contains(err.Error(), "ACCESS_DENIED") {
		t.Fatalf("cross-project non-bot toggle = %v, want ACCESS_DENIED", err)
	}

	// 3. Restricted unattended caller in same project denied.
	host.threads[0].PermissionPolicy = "read"
	host.workspaces[10] = "/proj/alpha"
	if _, err := api.Handle("mcpAutomationUpdate", req); err == nil || !strings.Contains(err.Error(), "ACCESS_DENIED") {
		t.Fatalf("restricted read caller toggle = %v, want ACCESS_DENIED", err)
	}

	// 4. Interactive caller in same project allowed.
	host.threads[0].PermissionPolicy = "on-request"
	res, err := api.Handle("mcpAutomationUpdate", req)
	if err != nil || !strings.Contains(res.(string), "Paused") {
		t.Fatalf("same-project toggle = (%v, %v), want Paused", res, err)
	}
}

func TestDelegateClampsPolicyForRestrictedCallers(t *testing.T) {
	msg := model.Message{
		ID:      1,
		Role:    "tool",
		Kind:    "claudeTool",
		Status:  "inProgress",
		Content: "mcp__miya__delegate\n{}",
	}
	host := &snapshotHost{
		cwd: "/proj/alpha",
		threads: []model.Thread{{
			ID:               1,
			Agent:            model.AgentClaude,
			ServerID:         "sess-read",
			PermissionPolicy: "read",
			Messages:         []model.Message{msg},
		}},
		workspaces: map[int]string{1: "/proj/alpha"},
	}
	api := service.New(host)
	if _, err := api.Delegate(mcpproto.Request{Tool: "delegate", Task: "Inspect files", NoContext: true}); err != nil {
		t.Fatalf("Delegate failed: %v", err)
	}
	if len(host.submitted) != 1 || host.submitted[0].Policy != "read" {
		t.Fatalf("restricted read caller escalated child policy: %+v", host.submitted)
	}
}
