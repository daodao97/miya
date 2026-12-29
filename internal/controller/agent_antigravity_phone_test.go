package controller

import (
	"context"
	"strings"
	"testing"
	"time"

	"miya/internal/agent"
	agentmeta "miya/internal/agent/catalog"
	"miya/internal/agent/profile"
	"miya/internal/appmodel"
	"miya/internal/remote"
)

func TestAntigravityModelsReuseAcrossProjects(t *testing.T) {
	projectA := t.TempDir()
	projectB := t.TempDir()
	c := &Controller{
		WindowState: appmodel.WindowState{
			Ctx: context.Background(),
			Cwd: projectB,
		},
		agents: agentSwitches{agentmeta.Antigravity: true},
	}
	now := time.Now()
	c.Antigravity.catalog = map[string]agent.SessionMetadata{
		projectA: {
			Known:           true,
			ModelsUpdatedAt: now,
			Models: []agent.ModelOption{
				{Value: "", Label: "Default model", Efforts: []string{"", "low", "medium", "high", "xhigh"}, DefaultEffort: "high"},
				{Value: "gemini-4-neon", Label: "Gemini 4 Neon", Efforts: []string{"", "low", "medium", "high", "xhigh"}, DefaultEffort: "high"},
				{Value: "gemini-pro-orchestrator-neon", Label: "Orchestrator (Neon)", Efforts: []string{""}},
			},
		},
	}

	// Project B has not been discovered yet, so Known remains false,
	// while Models reuses the freshest catalog discovered in Project A.
	metaB := (antigravityAgentHost{agentWorkspace: agentWorkspace{c}}).Metadata(projectB, false)
	if metaB.Known {
		t.Fatal("undiscovered project unexpectedly marked Known")
	}
	if len(metaB.Models) != 3 || metaB.Models[1].Value != "gemini-4-neon" {
		t.Fatalf("cross-project fallback models = %+v", metaB.Models)
	}

	// PhoneSendRequest in Project B immediately accepts gemini-4-neon + xhigh.
	req, err := c.PhoneSendRequest(remote.Request{
		Project: projectB,
		Agent:   agentmeta.Antigravity,
		Text:    "hello",
		Options: &remote.SendOptions{Model: "gemini-4-neon", Effort: "xhigh", Policy: "on-request"},
	}, nil, agentmeta.Antigravity)
	if err != nil {
		t.Fatalf("PhoneSendRequest in undiscovered project failed: %v", err)
	}
	if req.Model != "gemini-4-neon" || req.Effort != "xhigh" || !req.ExplicitSettings {
		t.Fatalf("unexpected PhoneSendRequest result: %+v", req)
	}

	// Unknown model is still rejected once any project has discovered models.
	if _, err := c.PhoneSendRequest(remote.Request{
		Project: projectB,
		Agent:   agentmeta.Antigravity,
		Text:    "hello",
		Options: &remote.SendOptions{Model: "bogus-model", Effort: "high", Policy: "on-request"},
	}, nil, agentmeta.Antigravity); err == nil || !strings.Contains(err.Error(), "Model bogus-model is unavailable") {
		t.Fatalf("expected unavailable model error, got %v", err)
	}

	// Non-primary profile also falls back to primary catalog across projects.
	altID := "antigravity-alt"
	c.Profiles.Profiles = []profile.Profile{
		{ID: profile.LegacyID(agentmeta.Antigravity), Agent: agentmeta.Antigravity, Enabled: true, Legacy: true},
		{ID: altID, Agent: agentmeta.Antigravity, Enabled: true, ConfigDir: t.TempDir()},
	}
	metaAlt := (antigravityAgentHost{agentWorkspace: agentWorkspace{c}, profileID: altID}).Metadata(projectB, false)
	if len(metaAlt.Models) != 3 || metaAlt.Models[1].Value != "gemini-4-neon" {
		t.Fatalf("non-primary cross-project fallback models = %+v", metaAlt.Models)
	}
}

func TestAntigravityPhoneSendAllowedWhileCatalogPending(t *testing.T) {
	project := t.TempDir()
	c := &Controller{
		WindowState: appmodel.WindowState{
			Ctx: context.Background(),
			Cwd: project,
		},
		agents: agentSwitches{agentmeta.Antigravity: true},
	}

	// Cold start: no Antigravity project has completed discovery yet.
	req, err := c.PhoneSendRequest(remote.Request{
		Project: project,
		Agent:   agentmeta.Antigravity,
		Text:    "hello",
		Options: &remote.SendOptions{Model: "gemini-4-neon", Effort: "xhigh", Policy: "on-request"},
	}, nil, agentmeta.Antigravity)
	if err != nil {
		t.Fatalf("PhoneSendRequest rejected model while catalog is pending: %v", err)
	}
	if req.Model != "gemini-4-neon" || req.Effort != "xhigh" || !req.ExplicitSettings {
		t.Fatalf("unexpected cold-start PhoneSendRequest: %+v", req)
	}

	// Once discovery populates the catalog, unknown models are rejected and
	// unsupported Antigravity efforts are cleared.
	c.Antigravity.catalog = map[string]agent.SessionMetadata{
		project: {
			Known:           true,
			ModelsUpdatedAt: time.Now(),
			Models: []agent.ModelOption{
				{Value: "", Label: "Default model", Efforts: []string{"", "high"}},
				{Value: "gemini-pro-orchestrator-neon", Label: "Orchestrator (Neon)", Efforts: []string{""}},
			},
		},
	}
	if _, err := c.PhoneSendRequest(remote.Request{
		Project: project,
		Agent:   agentmeta.Antigravity,
		Text:    "hello",
		Options: &remote.SendOptions{Model: "gemini-4-neon", Effort: "high", Policy: "on-request"},
	}, nil, agentmeta.Antigravity); err == nil || !strings.Contains(err.Error(), "Model gemini-4-neon is unavailable") {
		t.Fatalf("expected unavailable error after catalog loaded, got %v", err)
	}
	req, err = c.PhoneSendRequest(remote.Request{
		Project: project,
		Agent:   agentmeta.Antigravity,
		Text:    "hello",
		Options: &remote.SendOptions{Model: "gemini-pro-orchestrator-neon", Effort: "high", Policy: "on-request"},
	}, nil, agentmeta.Antigravity)
	if err != nil || req.Model != "gemini-pro-orchestrator-neon" || req.Effort != "" {
		t.Fatalf("expected stale effort cleared after catalog loaded: req=%+v err=%v", req, err)
	}
}
