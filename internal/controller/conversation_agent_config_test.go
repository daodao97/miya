package controller

import (
	"testing"

	threadlist "miya/internal/chat/history"
	"miya/internal/chat/model"
	mcpproto "miya/internal/mcp/protocol"
	projectmodel "miya/internal/project/model"
	"miya/internal/uiruntime"
)

func TestConversationAgentConfigPersistsOnlyOnTargetThread(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	c := &Controller{}
	c.Cwd = t.TempDir()
	c.ProjectCache = map[string][]model.Thread{}
	c.Threads, c.SetThreads = uiruntime.CreateSignal([]model.Thread{})
	c.Projects, c.SetProjects = uiruntime.CreateSignal([]projectmodel.Project{})
	c.Active, c.SetActive = uiruntime.CreateSignal(0)
	c.Status, c.SetStatus = uiruntime.CreateSignal("")
	c.Revision, c.SetRevision = uiruntime.CreateSignal(0)
	c.ClaudeModel, c.ClaudeEffort = "claude-sonnet-5-5", "medium"
	first := model.Thread{ID: 1, ServerID: "first", Agent: model.AgentClaude, PermissionPolicy: "on-request"}
	second := model.Thread{ID: 2, ServerID: "second", Agent: model.AgentClaude}
	c.SetThreads([]model.Thread{first, second})
	h := mcpHost{c}
	modelID, effort := "claude-opus-5-5", "high"
	value, err := h.AgentConfig(first, &mcpproto.AgentConfigChange{Model: &modelID, Effort: &effort})
	if err != nil {
		t.Fatal(err)
	}
	got := value.(conversationAgentConfig)
	if got.Model != modelID || got.Effort != effort || !got.Override || got.Policy != "on-request" ||
		c.ClaudeModel != "claude-sonnet-5-5" || c.ThreadWithID(second.ID).AgentConfig.Set {
		t.Fatalf("unexpected configuration update: %+v", got)
	}
	threads := threadlist.Load()[c.Cwd]
	if len(threads) != 2 || !threads[0].AgentConfig.Set || threads[1].AgentConfig.Set {
		t.Fatalf("configured conversation was not persisted independently: %+v", threads)
	}
	invalid := "invalid-effort"
	if _, err := h.AgentConfig(c.ThreadWithID(first.ID), &mcpproto.AgentConfigChange{Effort: &invalid}); err == nil {
		t.Fatal("unsupported effort was accepted")
	}
	if value, err := h.AgentConfig(c.ThreadWithID(first.ID), &mcpproto.AgentConfigChange{Reset: true}); err != nil || value.(conversationAgentConfig).Override {
		t.Fatalf("reset failed: %+v, %v", value, err)
	}
}
