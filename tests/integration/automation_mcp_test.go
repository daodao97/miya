package integration

import (
	"strings"
	"testing"
	"time"

	codex "miya/internal/agent/codex/native"
	"miya/internal/agent/profile"
	"miya/internal/appmodel"
	"miya/internal/async"
	"miya/internal/automation"
	"miya/internal/chat/model"
	"miya/internal/controller"
	mcpproto "miya/internal/mcp/protocol"
	"miya/internal/widgets"
)

// automationCaller is a conversation in the middle of a miya tool call.
func automationCaller(h *automationHarness, tool string) model.Thread {
	id := h.c.NextID()
	h.c.AddThread("", model.Thread{ID: id, Agent: appmodel.AgentClaude, ServerID: "s-" + tool, Busy: true,
		Messages: []model.Message{{ID: h.c.NextID(), Role: "tool", Kind: "claudeTool", Status: "inProgress", Content: "mcp__miya__" + tool + "\n{}"}}})
	return h.c.ThreadWithID(id)
}

func startDeferred(t *testing.T, res any, err error) <-chan any {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	d, ok := res.(async.Reply)
	if !ok {
		t.Fatalf("not waiting for the user: %v", res)
	}
	out := make(chan any, 1)
	go func() {
		v, err := d()
		if err != nil {
			out <- err
			return
		}
		out <- v
	}()
	return out
}

func await(t *testing.T, out <-chan any) string {
	t.Helper()
	select {
	case v := <-out:
		s, ok := v.(string)
		if !ok {
			t.Fatalf("bad answer: %v", v)
		}
		return s
	case <-time.After(5 * time.Second):
		t.Fatal("no answer")
		return ""
	}
}

func miyaCard(t *testing.T, c *controller.Controller) codex.Approval {
	t.Helper()
	for _, a := range c.Approvals() {
		if codex.IsMiyaApproval(a) {
			return a
		}
	}
	t.Fatal("no confirmation card")
	return codex.Approval{}
}

func TestMCPCreateAutomationAsksFirst(t *testing.T) {
	h := newAutomationHarness(t)
	h.c.Run = func(f func()) { f() }
	caller := automationCaller(h, "create_automation")
	args := &mcpproto.AutomationArgs{Name: "每日分拣", Schedule: "0 9 * * 1-5", Instructions: "看 Issue", Check: "go test ./..."}
	res, err := h.c.MCP().Handle("mcpAutomationCreate", mcpproto.Request{Tool: "create_automation", Auto: args})
	out := startDeferred(t, res, err)
	card := miyaCard(t, h.c)
	if card.ThreadID != caller.ServerID || widgets.RequestAgent(card) != "Miya" || !strings.Contains(card.Command, "Weekdays 9:00") || !strings.Contains(card.Command, "Check: go test ./...; up to 3 rounds") || !h.c.ThreadAwaitsUser(caller) {
		t.Fatalf("bad card: %+v", card)
	}
	if len(h.s.Store.Automations) != 0 {
		t.Fatal("created before the user accepted")
	}
	h.c.Respond(card, codex.ApprovalResult(card, true))
	if got := await(t, out); !strings.Contains(got, "Created automation \"每日分拣\"") || !strings.Contains(got, "11/2 (Mon) 09:00") {
		t.Fatalf("bad answer: %q", got)
	}
	if len(h.s.Store.Automations) != 1 || len(h.c.Approvals()) != 0 {
		t.Fatalf("not created: %+v", h.s.Store.Automations)
	}
	a := h.s.Store.Automations[0]
	if a.Project != h.c.Cwd || a.Agent != appmodel.AgentClaude || a.Rounds != 3 || !a.Enabled {
		t.Fatalf("bad automation: %+v", a)
	}

	res, err = h.c.MCP().Handle("mcpAutomationCreate", mcpproto.Request{Tool: "create_automation", Auto: args})
	out = startDeferred(t, res, err)
	card = miyaCard(t, h.c)
	h.c.Respond(card, codex.ApprovalResult(card, false))
	if got := await(t, out); !strings.Contains(got, "No automation was created") || len(h.s.Store.Automations) != 1 {
		t.Fatalf("declined card created one: %q", got)
	}

	if _, err := h.c.MCP().Handle("mcpAutomationCreate", mcpproto.Request{Tool: "create_automation", Auto: &mcpproto.AutomationArgs{Name: "x", Schedule: "每天", Instructions: "y"}}); err == nil || len(h.c.Approvals()) != 0 {
		t.Fatalf("bad schedule reached the user: %v", err)
	}
	if _, err := h.c.MCP().Handle("mcpAutomationCreate", mcpproto.Request{Tool: "update_automation", Auto: args}); err == nil || err.Error() != mcpproto.CallerUnknown {
		t.Fatalf("unknown caller not reported: %v", err)
	}
}

func TestMCPUpdateAndListAutomations(t *testing.T) {
	h := newAutomationHarness(t)
	h.c.Run = func(f func()) { f() }
	a := h.add(t, automation.Automation{Name: "每日分拣", Instructions: "看 Issue", Schedule: "0 9 * * 1-5"})
	off := false
	if _, err := h.c.MCP().Handle("mcpAutomationUpdate", mcpproto.Request{Tool: "update_automation", Auto: &mcpproto.AutomationArgs{ID: a.ID, Enabled: &off}}); err == nil || err.Error() != mcpproto.CallerUnknown {
		t.Fatalf("unknown caller toggle should fail: %v", err)
	}
	automationCaller(h, "update_automation")
	res, err := h.c.MCP().Handle("mcpAutomationUpdate", mcpproto.Request{Tool: "update_automation", Auto: &mcpproto.AutomationArgs{ID: a.ID, Enabled: &off}})
	if err != nil || !strings.Contains(res.(string), "Paused") || h.s.Store.Automations[0].Enabled || len(h.c.Approvals()) != 0 {
		t.Fatalf("pausing: %v %v", res, err)
	}
	res, err = h.c.MCP().Handle("mcpAutomationUpdate", mcpproto.Request{Tool: "update_automation", Auto: &mcpproto.AutomationArgs{ID: "每日分拣", Schedule: "0 7 * * *"}})
	out := startDeferred(t, res, err)
	card := miyaCard(t, h.c)
	if !strings.Contains(card.Command, "Schedule: Weekdays 9:00 → Daily at 7:00") {
		t.Fatalf("bad diff: %q", card.Command)
	}
	h.c.Respond(card, codex.ApprovalResult(card, true))
	if got := await(t, out); !strings.Contains(got, "Updated") || h.s.Store.Automations[0].Schedule != "0 7 * * *" {
		t.Fatalf("not changed: %q %+v", got, h.s.Store.Automations[0])
	}
	list, err := h.c.MCP().Handle("mcpAutomationList", mcpproto.Request{Tool: "list_automations"})
	if err != nil || !strings.Contains(list.(string), a.ID+"\"每日分拣\"") || !strings.Contains(list.(string), "Paused") {
		t.Fatalf("bad list: %v %v", list, err)
	}
	if _, err := h.c.MCP().Handle("mcpAutomationUpdate", mcpproto.Request{Tool: "update_automation", Auto: &mcpproto.AutomationArgs{ID: "nope"}}); err == nil {
		t.Fatal("unknown automation changed")
	}
}

// A conversation in a background project, reached through Codex's shared
// app-server whose miya server was started for /, creates its automation in
// its own project.
func TestMCPCreateAutomationFromBackgroundProject(t *testing.T) {
	h := newAutomationHarness(t)
	h.c.Run = func(f func()) { f() }
	other := t.TempDir()
	h.c.ProjectCache = map[string][]model.Thread{h.c.Cwd: h.c.Threads(), other: {{ID: 77, Agent: appmodel.AgentCodex, ServerID: "cx", Busy: true,
		Messages: []model.Message{{ID: 78, Role: "tool", Kind: "mcpToolCall", Status: "inProgress", Item: &model.Activity{Server: "miya", Tool: "create_automation"}}}}}}
	res, err := h.c.MCP().Handle("mcpAutomationCreate", mcpproto.Request{Workspace: "/", Tool: "create_automation", Auto: &mcpproto.AutomationArgs{Name: "上游对账", Schedule: "0 8 * * *", Instructions: "对账"}})
	out := startDeferred(t, res, err)
	card := miyaCard(t, h.c)
	if card.ThreadID != "cx" {
		t.Fatalf("card not in the caller's conversation: %+v", card)
	}
	h.c.Respond(card, codex.ApprovalResult(card, true))
	if got := await(t, out); !strings.Contains(got, "Created") {
		t.Fatalf("bad answer: %q", got)
	}
	if a := h.s.Store.Automations[0]; a.Project != other || a.Agent != appmodel.AgentCodex {
		t.Fatalf("automation not in the caller's project: %+v", a)
	}
	list, err := h.c.MCP().Threads(mcpproto.Request{Tool: "create_automation"})
	if err != nil {
		t.Fatal(err)
	}
	for _, th := range list.Threads {
		if th.ID == 77 {
			t.Fatal("the caller listed itself")
		}
	}
}

func TestMCPUpdateAutomationAgentAndProfile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	h := newAutomationHarness(t)
	h.c.Run = func(f func()) { f() }
	h.c.ClaudeBinary = "/bin/echo"
	h.c.Profiles = profile.Config{
		Version: profile.CurrentVersion,
		Defaults: map[string]string{
			appmodel.AgentClaude: profile.LegacyID(appmodel.AgentClaude),
			appmodel.AgentCodex:  profile.LegacyID(appmodel.AgentCodex),
		},
		Profiles: []profile.Profile{
			{
				ID:       profile.LegacyID(appmodel.AgentClaude),
				Agent:    appmodel.AgentClaude,
				Name:     "Claude Code",
				Legacy:   true,
				Enabled:  true,
				AuthMode: profile.AuthNative,
			},
			{
				ID:        "claude-work",
				Agent:     appmodel.AgentClaude,
				Name:      "Claude Work",
				Enabled:   true,
				AuthMode:  profile.AuthNative,
				ConfigDir: t.TempDir(),
			},
			{
				ID:       profile.LegacyID(appmodel.AgentCodex),
				Agent:    appmodel.AgentCodex,
				Name:     "Codex",
				Legacy:   true,
				Enabled:  true,
				AuthMode: profile.AuthNative,
			},
			{
				ID:        "codex-work",
				Agent:     appmodel.AgentCodex,
				Name:      "Codex Work",
				Enabled:   true,
				AuthMode:  profile.AuthNative,
				ConfigDir: t.TempDir(),
			},
		},
	}

	a := h.add(t, automation.Automation{
		Name:         "Profile Switch Check",
		Agent:        appmodel.AgentClaude,
		ProfileID:    "claude-work",
		Instructions: "Check issues",
		Schedule:     "0 9 * * 1-5",
	})

	// 1. Updating agent without profile_id must clear stale claude-work ProfileID
	// and resolve to Codex's default profile instead of failing profile/agent mismatch.
	automationCaller(h, "update_automation")
	res, err := h.c.MCP().Handle("mcpAutomationUpdate", mcpproto.Request{
		Tool: "update_automation",
		Auto: &mcpproto.AutomationArgs{ID: a.ID, Agent: appmodel.AgentCodex},
	})
	out := startDeferred(t, res, err)
	card := miyaCard(t, h.c)
	h.c.Respond(card, codex.ApprovalResult(card, true))
	if got := await(t, out); !strings.Contains(got, "Updated") {
		t.Fatalf("unexpected update reply: %q", got)
	}
	if got := h.s.Store.Automations[0]; got.Agent != appmodel.AgentCodex || got.ProfileID != profile.LegacyID(appmodel.AgentCodex) {
		t.Fatalf("expected codex/%s after agent switch, got %s/%s", profile.LegacyID(appmodel.AgentCodex), got.Agent, got.ProfileID)
	}

	// 2. Updating profile_id directly (even across agents) resolves the target agent & profile.
	automationCaller(h, "update_automation")
	res, err = h.c.MCP().Handle("mcpAutomationUpdate", mcpproto.Request{
		Tool: "update_automation",
		Auto: &mcpproto.AutomationArgs{ID: a.ID, ProfileID: "claude-work"},
	})
	out = startDeferred(t, res, err)
	card = miyaCard(t, h.c)
	h.c.Respond(card, codex.ApprovalResult(card, true))
	if got := await(t, out); !strings.Contains(got, "Updated") {
		t.Fatalf("unexpected profile update reply: %q", got)
	}
	if got := h.s.Store.Automations[0]; got.Agent != appmodel.AgentClaude || got.ProfileID != "claude-work" {
		t.Fatalf("expected claude-code/claude-work after profile_id switch, got %s/%s", got.Agent, got.ProfileID)
	}
}
