package claude

import (
	"slices"
	"strings"
	"testing"

	"miya/internal/interaction"
	"miya/internal/openui"
)

func TestClaudeLaunchArgsMergePromptHints(t *testing.T) {
	const flag = "--append-system-prompt"
	hints := openui.PromptHint + "\n\n" + interaction.DecisionPrompt("AskUserQuestion")
	for _, tc := range []struct {
		name       string
		args, want []string
	}{
		{"default", []string{"--settings", "/tmp/s.json"}, []string{"--settings", "/tmp/s.json", flag, hints}},
		{"separate", []string{flag, "Reply in Chinese"}, []string{flag, "Reply in Chinese\n\n" + hints}},
		{"equals", []string{flag + "=Be concise"}, []string{flag + "=Be concise\n\n" + hints}},
		{"repeated", []string{flag, "First", flag + "=Last"}, []string{flag, "First", flag + "=Last\n\n" + hints}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := slices.Clone(tc.args)
			got := claudeLaunchArgs(tc.args, t.TempDir())
			if !slices.Equal(tc.args, original) {
				t.Fatal("launch changed the saved arguments")
			}
			if len(got) < len(tc.want) || !slices.Equal(got[:len(tc.want)], tc.want) || strings.Count(strings.Join(got, "\n"), hints) != 1 {
				t.Fatalf("unexpected prompt arguments: %q", got)
			}
		})
	}
}
