package controller

import (
	"encoding/json"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"miya/internal/agent/catalog"
	"miya/internal/agent/profile"
	"miya/internal/agent/provider"
	"miya/internal/chat/model"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
)

func TestPiComposerFollowsMirroredProvider(t *testing.T) {
	c := NewMirrorController()
	defer c.Cancel()
	pid := profile.LegacyID(catalog.Pi)
	s := svcproto.State{
		PiBinary: "pi", PiModel: "old-model",
		ClaudeEnv:    []string{"ANTHROPIC_BASE_URL=https://claude.example", "ANTHROPIC_AUTH_TOKEN=test"},
		AgentEnabled: map[string]bool{catalog.Pi: true},
		Providers:    []provider.View{{ID: "old", Models: []string{"old-model"}}, {ID: "new", Models: []string{"new-model", "other"}}},
		ProviderUse:  map[string]string{catalog.Pi: "old"},
		Profiles:     []profile.View{{ID: pid, Agent: catalog.Pi, Enabled: true, Legacy: true, AuthMode: profile.AuthProvider, ProviderID: "old", Usable: true}},
	}
	c.ApplyState(s)
	c.SetAgent(catalog.Pi)
	b := c.CurrentAgentControls()
	if got := b.ModelChoices(); !slices.Equal(got, []string{"", "old-model"}) || b.Model() != "old-model" {
		t.Fatalf("before change: choices %q, model %q", got, b.Model())
	}
	s.ProviderUse = map[string]string{catalog.Pi: "new"}
	s.Profiles[0].ProviderID = "new"
	c.ApplyState(s)
	if got := b.ModelChoices(); !slices.Equal(got, []string{"", "new-model", "other"}) || b.Model() != "" || !strings.HasSuffix(b.ModelLabel(""), "new-model") {
		t.Fatalf("after change: choices %q, model %q, default %q", got, b.Model(), b.ModelLabel(""))
	}
	if c.piSnapshot().Provider.Usable() {
		t.Fatal("window resolved launch credentials for mirrored provider")
	}
	rev := c.Revision()
	s.Providers = slices.Clone(s.Providers)
	s.Providers[1].Models = []string{"edited"}
	c.ApplyState(s)
	if got := b.ModelChoices(); !slices.Equal(got, []string{"", "edited"}) || c.Revision() == rev {
		t.Fatalf("provider edit: choices %q, revision %d -> %d", got, rev, c.Revision())
	}
	s.Profiles[0].AuthMode = profile.AuthNative
	s.Profiles[0].ProviderID = ""
	s.ProviderUse = nil
	c.ApplyState(s)
	if got := b.ModelChoices(); !slices.Contains(got, "claude-opus-5-5") || slices.Contains(got, "edited") {
		t.Fatalf("unbound choices %q", got)
	}
}

func TestPiComposerUsesSelectedProfileProvider(t *testing.T) {
	host, _ := setupStage4Controller(t)
	host.Pi.Binary = "/bin/echo"
	host.agents = agentSwitches{catalog.Pi: true}
	host.AgentAccounts = map[string]bool{catalog.Pi: true}
	host.Providers.cfg = provider.Config{
		Providers: []provider.Provider{
			{ID: "first", Name: "First", APIKey: "test", Endpoints: []provider.Endpoint{{API: provider.Anthropic, BaseURL: "https://first.example"}}, Models: []string{"one"}},
			{ID: "second", Name: "Second", APIKey: "test", Endpoints: []provider.Endpoint{{API: provider.Responses, BaseURL: "https://second.example"}}, Models: []string{"two", "three"}},
		}, Use: map[string]string{catalog.Pi: "first"}}
	host.applyProviders()
	host.syncLegacyProfilesFromProviders()
	if _, err := host.SaveProfile(profile.Edit{ID: "pi-work", Name: "Work", Agent: catalog.Pi, AuthMode: profile.AuthProvider, ProviderID: "second", Enabled: boolPtr(true)}); err != nil {
		t.Fatal(err)
	}
	c := NewMirrorController()
	defer c.Cancel()
	window, service := net.Pipe()
	defer service.Close()
	c.Remote = svcclient.NewClient(window)
	defer c.Remote.Close()
	c.ApplyState(host.SnapshotState())
	c.SelectProfile("pi-work")
	b := c.CurrentAgentControls()
	if got := b.ModelChoices(); !slices.Equal(got, []string{"", "two", "three"}) {
		t.Fatalf("work profile choices %q", got)
	}
	requests := make(chan svcproto.Request, 1)
	go func() {
		defer close(requests)
		var req svcproto.Request
		if err := json.NewDecoder(service).Decode(&req); err == nil {
			requests <- req
		}
	}()
	b.SetModel("three")
	if b.Model() != "three" {
		t.Fatalf("selected %q", b.Model())
	}
	select {
	case req := <-requests:
		if _, err := host.ServiceRequest(req); err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("model choice did not reach service")
	}
	c.ApplyState(host.SnapshotState())
	if got := c.CurrentAgentControls().Model(); got != "three" || host.piSnapshotForProfile("pi-work").Model != got || host.Pi.Model != "" {
		t.Fatalf("model %q not saved to work profile alone", got)
	}
	c.SetThreads([]model.Thread{{ID: 1, Agent: catalog.Pi, ProfileID: profile.LegacyID(catalog.Pi),
		AgentConfig: model.AgentConfig{Set: true, Model: "previous-model"}}})
	c.Mirror.SetActive(1)
	if got := c.CurrentAgentControls().Model(); got != "" {
		t.Fatalf("stale conversation override %q did not fall back to default", got)
	}
	if got := c.CurrentAgentControls().ModelChoices(); !slices.Equal(got, []string{"", "one"}) {
		t.Fatalf("existing thread choices %q", got)
	}
	c.SelectThreadProfile("pi-work")
	if !c.BackendReady() || c.CurrentAgentControls().Model() != "three" {
		t.Fatal("pending switch did not select the ready work profile and its model")
	}
	if got := c.CurrentAgentControls().ModelChoices(); !slices.Equal(got, []string{"", "two", "three"}) {
		t.Fatalf("pending switch choices %q", got)
	}
}

func TestPiMirrorOnlyReusesExplicitClaudeProfile(t *testing.T) {
	c := NewMirrorController()
	defer c.Cancel()
	s := svcproto.State{
		PiBinary: "pi", AgentEnabled: map[string]bool{catalog.Pi: true},
		Providers:   []provider.View{{ID: "global", Models: []string{"global-model"}}, {ID: "shared", Models: []string{"shared-model"}}},
		ProviderUse: map[string]string{catalog.Pi: "global"},
		Profiles: []profile.View{
			{ID: "pi-work", Agent: catalog.Pi, Enabled: true, AuthMode: profile.AuthNative, Usable: true},
			{ID: "claude-work", Agent: catalog.Claude, Enabled: true, AuthMode: profile.AuthProvider, ProviderID: "shared", Usable: true},
		},
	}
	c.ApplyState(s)
	c.SelectProfile("pi-work")
	if got := c.CurrentAgentControls().ModelChoices(); !slices.Equal(got, []string{""}) {
		t.Fatalf("native Pi inherited provider models %q", got)
	}
	s.Profiles[0].ReuseClaudeProfileID = "claude-work"
	c.ApplyState(s)
	if got := c.CurrentAgentControls().ModelChoices(); !slices.Equal(got, []string{"", "shared-model"}) {
		t.Fatalf("Claude profile choices %q", got)
	}
}
