package pi

import (
	"encoding/json"
	"miya/internal/agent"
	pinative "miya/internal/agent/pi/native"
	"strings"
	"testing"

	"miya/internal/chat/model"
	chattext "miya/internal/chat/text"
	dg "miya/internal/delegation"
)

func TestToolCallsShowAsClaudeTools(t *testing.T) {
	for _, tc := range []struct {
		name, args, want string
	}{
		{"bash", `{"command":"go test ./..."}`, "go test ./..."},
		{"read", `{"path":"/tmp/a.go"}`, "/tmp/a.go"},
		{"edit", `{"path":"/tmp/b.go","oldText":"x","newText":"y"}`, "/tmp/b.go"},
		{"grep", `{"pattern":"TODO"}`, "TODO"},
		{"custom_tool", `{"query":"q"}`, "custom_tool · q"},
	} {
		name, input := ToolCall(tc.name, json.RawMessage(tc.args))
		title := chattext.ToolTitle(model.Message{Kind: "claudeTool", Status: "completed", Content: name + "\n" + input})
		if !strings.Contains(title, tc.want) {
			t.Errorf("%s: title %q lacks %q", tc.name, title, tc.want)
		}
	}
}

func TestDefaultModelFollowsClaudeProvider(t *testing.T) {
	s := State{ClaudeModel: "claude-opus-5-5"}
	if defaultModel(s) != "" {
		t.Fatal("without a provider pi chooses its own model")
	}
	s.Provider.BaseURL, s.Provider.Token = "http://proxy", "t"
	if got := defaultModel(s); got != "claude-opus-5-5" {
		t.Fatalf("default = %q", got)
	}
	s.Provider.Model = "claude-pinned"
	if got := defaultModel(s); got != "claude-pinned" {
		t.Fatalf("default = %q", got)
	}
}

func TestStaleModelFallsBackToProviderDefault(t *testing.T) {
	s := State{Model: "claude-sonnet-5-5"}
	if got := servedModel(s, s.Model); got != "claude-sonnet-5-5" {
		t.Fatalf("without a provider pi runs any model, got %q", got)
	}
	s.Provider = pinative.Provider{BaseURL: "https://api.deepseek.com/anthropic", Token: "t", Models: []string{"deepseek-flash", "deepseek-v4-pro"}}
	if got := servedModel(s, s.Model); got != "" {
		t.Fatalf("a model the provider does not serve must not reach set_model, got %q", got)
	}
	if got := firstOf(servedModel(s, s.Model), defaultModel(s)); got != "deepseek-flash" {
		t.Fatalf("turn model = %q", got)
	}
	if got := servedModel(s, "deepseek-v4-pro"); got != "deepseek-v4-pro" {
		t.Fatalf("served model = %q", got)
	}
}

func TestPiCommandsGoToPi(t *testing.T) {
	choices := CommandChoices([]pinative.Command{{Name: "purge:1", Description: " reset persona ", Source: "extension"}, {Name: ""}, {Name: "skill:setup", Source: "skill"}})
	if len(choices) != 2 || choices[0].Name != "purge:1" || choices[0].Detail != "reset persona" || choices[1].Name != "skill:setup" {
		t.Fatalf("choices = %+v", choices)
	}
	cat := agent.CommandCatalog{Choices: choices, Native: true}
	if !cat.TakesCommand("purge:1") || !cat.TakesCommand("anything else") || cat.TakesCommand("model") {
		t.Fatal("pi takes every slash command but Miya's own")
	}
}

func TestSettleUpdatesLastActivityToCompletionTime(t *testing.T) {
	th := model.Thread{ID: 1, Busy: true, LastActivityAt: 100}
	settle(&th, dg.Completed)
	if th.Busy {
		t.Fatal("thread still busy after settle")
	}
	if th.CompletedAtMs <= 100 || th.LastActivityAt != th.CompletedAtMs {
		t.Fatalf("settle did not update LastActivityAt to CompletedAtMs: completed=%d activity=%d", th.CompletedAtMs, th.LastActivityAt)
	}
}
