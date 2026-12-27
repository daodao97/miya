package controller

import (
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"

	"miya/internal/agent"
	agentmeta "miya/internal/agent/catalog"
	"miya/internal/agent/cliupdate"
	"miya/internal/appmodel"
	"miya/internal/chat/composer"
	"miya/internal/chat/model"
	"miya/internal/processenv"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
)

func TestAgentSwitchesRoundTrip(t *testing.T) {
	s := parseAgentSwitches("pi=1, codex=0,bogus")
	if !s["pi"] || s["codex"] || len(s) != 2 {
		t.Fatalf("switches = %v", s)
	}
	if got := s.String(); got != "codex=0,pi=1" {
		t.Fatalf("encoded = %q", got)
	}
}

func TestPiIsEnabledOnlyOnceInstalledUnlessChosen(t *testing.T) {
	c := &Controller{}
	c.Pi.Error = "pi not found"
	if c.AgentEnabled(agentmeta.Pi) {
		t.Fatal("pi should be off while not installed")
	}
	c.Pi.Binary, c.Pi.Error = "/opt/homebrew/bin/pi", ""
	if !c.AgentEnabled(agentmeta.Pi) {
		t.Fatal("pi should be on once installed")
	}
	c.agents = agentSwitches{agentmeta.Pi: false}
	if c.AgentEnabled(agentmeta.Pi) {
		t.Fatal("the user's choice should win")
	}
	if !c.AgentEnabled(agentmeta.Claude) || !c.AgentEnabled(agentmeta.Codex) {
		t.Fatal("built-in agents default to on")
	}
}

func TestTheLastEnabledAgentStaysOn(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	c := &Controller{agents: agentSwitches{agentmeta.Codex: false, agentmeta.Pi: false}}
	c.SetAgentEnabled(agentmeta.Claude, false)
	if !c.AgentEnabled(agentmeta.Claude) {
		t.Fatal("the last enabled agent was turned off")
	}
	c.SetAgentEnabled(agentmeta.Pi, true)
	c.SetAgentEnabled(agentmeta.Claude, false)
	if c.AgentEnabled(agentmeta.Claude) || len(c.EnabledAgents()) != 1 || c.EnabledAgents()[0] != agentmeta.Pi {
		t.Fatalf("enabled = %v", c.EnabledAgents())
	}
	if got := loadAgentSwitches(); got[agentmeta.Claude] || !got[agentmeta.Pi] {
		t.Fatalf("saved switches = %v", got)
	}
}

func TestAntigravityRequiresOptInAndProvidesPhoneOptions(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	c := &Controller{}
	if c.AgentEnabled(agentmeta.Antigravity) {
		t.Fatal("Antigravity must be explicitly enabled")
	}
	c.SetAgentEnabled(agentmeta.Antigravity, true)
	if !c.AgentEnabled(agentmeta.Antigravity) || !loadAgentSwitches()[agentmeta.Antigravity] {
		t.Fatal("opt-in was not persisted")
	}
	for _, option := range c.phoneAgentOptions() {
		if option.Agent == agentmeta.Antigravity {
			if !option.Descriptor.NativeCommands || !option.Descriptor.Capabilities.Effort ||
				len(option.Models) != 1 || option.Models[0].Value != "" {
				t.Fatalf("options before discovery = %+v", option)
			}
			return
		}
	}
	t.Fatal("enabled Antigravity is missing from phone AgentOptions")
}

func TestAntigravityModelChoicesRefreshAnExpiredMirrorCatalog(t *testing.T) {
	window, service := net.Pipe()
	defer service.Close()
	remote := svcclient.NewClient(window)
	defer remote.Close()
	requests := make(chan svcproto.Request, 1)
	go func() {
		defer close(requests)
		var req svcproto.Request
		if err := json.NewDecoder(service).Decode(&req); err == nil {
			requests <- req
		}
	}()

	project := t.TempDir()
	c := &Controller{
		WindowState: appmodel.WindowState{Ctx: context.Background(), Cwd: project, Remote: remote},
		agents:      agentSwitches{agentmeta.Antigravity: true},
	}
	meta := agent.SessionMetadata{Known: true, ModelsUpdatedAt: time.Now(), Models: []agent.ModelOption{{Value: "hydrogen"}}}
	c.applyAntigravityServiceState(&svcproto.AgentSessionState{Catalog: map[string]agent.SessionMetadata{project: meta}})
	adapter := c.antigravityAdapter()
	adapter.ModelChoices()
	if !c.Antigravity.probes[project].IsZero() {
		t.Fatal("model choices started discovery with a fresh catalog")
	}

	meta.ModelsUpdatedAt = time.Now().Add(-antigravityCatalogTTL - time.Minute)
	c.applyAntigravityServiceState(&svcproto.AgentSessionState{Catalog: map[string]agent.SessionMetadata{project: meta}})
	if got := adapter.ModelChoices(); len(got) != 1 || got[0] != "hydrogen" {
		t.Fatalf("cached model choices while discovery starts = %v", got)
	}
	select {
	case req := <-requests:
		var got string
		if err := json.Unmarshal(req.Args, &got); err != nil || req.Op != "antigravityDiscover" || got != project {
			t.Fatalf("discovery request = %+v", req)
		}
	case <-time.After(time.Second):
		t.Fatal("expired model choices did not start discovery")
	}
}

func TestAgentInstallShowsMissingCLIWithoutInstaller(t *testing.T) {
	c := &Controller{agentUpdates: map[string]cliupdate.Info{
		agentmeta.Antigravity: {Path: processenv.WSLBinary("Ubuntu", "agy"), Missing: true},
	}}
	if path, problem := c.AgentInstall(agentmeta.Antigravity); path != "" || problem != tr("CLI not found") {
		t.Fatalf("missing CLI shown as %q, %q", path, problem)
	}
}

func TestAccountAvailabilityFiltersNewAgentChoices(t *testing.T) {
	c := NewMirrorController()
	defer c.Cancel()
	c.SetAgent(agentmeta.Codex)
	c.ApplyState(svcproto.State{
		Cwd:           t.TempDir(),
		AgentEnabled:  map[string]bool{agentmeta.Antigravity: false},
		AgentAccounts: map[string]bool{agentmeta.Claude: true, agentmeta.Antigravity: true},
	})
	if got := c.AvailableAgents(); len(got) != 1 || got[0] != agentmeta.Claude {
		t.Fatalf("available agents = %v", got)
	}
	if got := c.CurrentAgent(); got != agentmeta.Claude {
		t.Fatalf("new conversation agent = %q", got)
	}
	if got := c.phoneAgentOptions(); len(got) != 1 || got[0].Agent != agentmeta.Claude {
		t.Fatalf("phone agent options = %+v", got)
	}
	c.SetThreads([]model.Thread{{ID: 7, Agent: agentmeta.Codex}})
	c.SetActive(7)
	if got := c.CurrentAgent(); got != agentmeta.Codex {
		t.Fatalf("existing conversation agent = %q", got)
	}
	c.SetActive(0)
	c.ApplyState(svcproto.State{Cwd: c.Cwd, AgentAccounts: map[string]bool{}})
	if got := c.phoneAgentOptions(); got == nil || len(got) != 0 {
		t.Fatalf("phone options must explicitly encode an empty list, got %#v", got)
	}
	if got := composer.AgentChoices("", c.AvailableAgents()); len(got) != 0 {
		t.Fatalf("delegation choices = %v", got)
	}
	if got := c.CurrentAgent(); got != "" || c.BackendReady() {
		t.Fatalf("unchecked agents must not become the default: %q", got)
	}
}
