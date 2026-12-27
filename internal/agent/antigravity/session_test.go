package antigravity

import (
	"strings"
	"testing"

	"miya/internal/agent/antigravity/native"
	"miya/internal/interaction"
	"miya/internal/openui"
)

func TestDecisionPromptRequiresInteractiveSessionAndAppendSupport(t *testing.T) {
	for _, tc := range []struct {
		name, id          string
		prompt, supported bool
	}{
		{"new", "", true, true},
		{"resume", "session", true, true},
		{"history", "session", false, true},
		{"unsupported", "", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var caps native.Capabilities
			caps.Meta.Antigravity.SystemPrompt.Append = tc.supported
			p, err := sessionParams(caps, "agy", t.TempDir(), tc.id, nil, tc.prompt)
			if err != nil {
				t.Fatal(err)
			}
			if !tc.prompt || !tc.supported {
				if p.Meta != nil {
					t.Fatalf("unexpected session metadata: %v", p.Meta)
				}
				return
			}
			meta, _ := p.Meta["antigravity"].(map[string]any)
			prompt, _ := meta["systemPrompt"].(map[string]string)
			text := prompt["append"]
			if !strings.Contains(text, openui.PromptHint) || strings.Count(text, interaction.DecisionPrompt("ask_question")) != 1 {
				t.Fatalf("unexpected prompt: %q", text)
			}
		})
	}
}
