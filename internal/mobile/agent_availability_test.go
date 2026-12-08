package mobile

import (
	"encoding/json"
	"testing"

	"miya/internal/agent/catalog"
	phoneproto "miya/internal/phone/protocol"
)

func TestMobileAgentSelectionUsesTheServerList(t *testing.T) {
	m := &App{NewAgent: catalog.Codex}
	s := phoneproto.State{
		Agent:  catalog.Codex,
		Agents: []phoneproto.AgentOptions{{Agent: catalog.Claude}},
	}
	if err := roundTripAgentState(&m.State, s); err != nil {
		t.Fatal(err)
	}
	if got := m.composerAgent(); got != catalog.Claude {
		t.Fatalf("stale selection took precedence: %q", got)
	}
	s.Agents = []phoneproto.AgentOptions{}
	if err := roundTripAgentState(&m.State, s); err != nil {
		t.Fatal(err)
	}
	if got := m.composerAgent(); got != "" || len(m.agentDescriptors()) != 0 || len(m.availableAgentIDs()) != 0 {
		t.Fatalf("empty list restored unavailable agents, composer agent %q", got)
	}
}

func roundTripAgentState(out *phoneproto.State, in phoneproto.State) error {
	data, err := json.Marshal(in)
	if err != nil {
		return err
	}
	*out = phoneproto.State{}
	return json.Unmarshal(data, out)
}
