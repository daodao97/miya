package controller

import (
	"slices"
	"strings"
	"testing"
	"time"

	"miya/internal/agent"
	agentmeta "miya/internal/agent/catalog"
	"miya/internal/appmodel"
	"miya/internal/chat/model"
	"miya/internal/delegation/coordinator"
	svcclient "miya/internal/service/client"
)

func TestDelegationValidatesEffortAgainstTargetModel(t *testing.T) {
	project := t.TempDir()
	c := &Controller{
		WindowState: appmodel.WindowState{
			Cwd:             project,
			ReferenceSource: "0123456789abcdef0123456789abcdef",
			Remote:          &svcclient.Client{},
		},
		agents: agentSwitches{agentmeta.Antigravity: true},
	}
	c.Antigravity.binary = "/usr/local/bin/agy"
	c.Antigravity.catalog = map[string]agent.SessionMetadata{
		project: {
			Known:           true,
			ModelsUpdatedAt: time.Now(),
			Models: []agent.ModelOption{
				{Value: "", Label: "Default model", Efforts: []string{"", "low", "medium", "high", "xhigh"}, DefaultEffort: "high"},
				{Value: "gemini-4-neon", Label: "Gemini 4 Neon", Efforts: []string{"", "low", "medium", "high", "xhigh"}, DefaultEffort: "high"},
				{Value: "gemini-4-carbon", Label: "Gemini 4 Carbon", Efforts: []string{"", "low", "medium", "high"}},
				{Value: "gemini-pro-orchestrator-neon", Label: "Orchestrator (Neon)", Efforts: []string{""}},
			},
		},
	}
	caller := model.Thread{ID: 1, ServerID: "caller-1", Agent: agentmeta.Antigravity, HistoryLoaded: true}

	// Desktop currently selects Orchestrator (Neon), which offers no thinking levels.
	c.Antigravity.model = "gemini-pro-orchestrator-neon"
	c.Antigravity.effort = ""

	in, err := c.prepareDelegation(caller, coordinator.Args{
		RequestID: "req-1",
		Agent:     agentmeta.Antigravity,
		Model:     "gemini-4-neon",
		Effort:    "xhigh",
		Task:      "inspect",
	})
	if err != nil {
		t.Fatalf("delegating to gemini-4-neon with xhigh failed while desktop uses Orchestrator: %v", err)
	}
	if in.Effective.Model != "gemini-4-neon" || in.Effective.Effort != "xhigh" {
		t.Fatalf("effective config = %+v, want gemini-4-neon/xhigh", in.Effective)
	}

	// Carbon does not offer xhigh even though Neon does.
	if _, err := c.prepareDelegation(caller, coordinator.Args{
		RequestID: "req-2",
		Agent:     agentmeta.Antigravity,
		Model:     "gemini-4-carbon",
		Effort:    "xhigh",
		Task:      "inspect",
	}); err == nil || !strings.Contains(err.Error(), "Thinking option is unavailable") {
		t.Fatalf("unsupported effort for carbon was accepted: %v", err)
	}

	// list_agents exposes per-model thinking choices even when desktop is on Orchestrator.
	listed := c.agentList(project)
	agents, _ := listed["agents"].([]map[string]any)
	found := false
	for _, entry := range agents {
		if entry["id"] != agentmeta.Antigravity {
			continue
		}
		found = true
		me, _ := entry["model_efforts"].(map[string][]string)
		if !slices.Equal(me["gemini-4-neon"], []string{"low", "medium", "high", "xhigh"}) {
			t.Fatalf("model_efforts[gemini-4-neon] = %v", me["gemini-4-neon"])
		}
		if got, ok := me["gemini-pro-orchestrator-neon"]; !ok || len(got) != 0 {
			t.Fatalf("model_efforts[gemini-pro-orchestrator-neon] = %v (ok=%v)", got, ok)
		}
	}
	if !found {
		t.Fatal("Antigravity missing from agentList")
	}

	// Desktop currently selects Gemini 4 Neon (high).
	c.Antigravity.model = "gemini-4-neon"
	c.Antigravity.effort = "high"

	// Explicitly requesting effort for Orchestrator must be rejected.
	if _, err := c.prepareDelegation(caller, coordinator.Args{
		RequestID: "req-3",
		Agent:     agentmeta.Antigravity,
		Model:     "gemini-pro-orchestrator-neon",
		Effort:    "high",
		Task:      "inspect",
	}); err == nil || !strings.Contains(err.Error(), "Thinking option is unavailable") {
		t.Fatalf("effort for Orchestrator was accepted while desktop uses Neon: %v", err)
	}

	// Omitting effort when targeting Orchestrator must not inherit desktop's incompatible effort.
	in, err = c.prepareDelegation(caller, coordinator.Args{
		RequestID: "req-4",
		Agent:     agentmeta.Antigravity,
		Model:     "gemini-pro-orchestrator-neon",
		Task:      "inspect",
	})
	if err != nil {
		t.Fatalf("delegating to Orchestrator without effort failed: %v", err)
	}
	if in.Effective.Model != "gemini-pro-orchestrator-neon" || in.Effective.Effort != "" {
		t.Fatalf("effective config = %+v, want Orchestrator with empty effort", in.Effective)
	}

	// Omitting both model and effort keeps inheriting desktop's model and effort.
	in, err = c.prepareDelegation(caller, coordinator.Args{
		RequestID: "req-5",
		Agent:     agentmeta.Antigravity,
		Task:      "inspect",
	})
	if err != nil {
		t.Fatalf("default delegation failed: %v", err)
	}
	if in.Effective.Model != "gemini-4-neon" || in.Effective.Effort != "high" {
		t.Fatalf("default effective config = %+v, want gemini-4-neon/high", in.Effective)
	}
}
