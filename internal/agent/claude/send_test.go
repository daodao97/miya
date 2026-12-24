package claude

import (
	"strings"
	"testing"

	"miya/internal/openui"
)

func TestClaudeLaunchArgsInjectsAndMergesOpenUIHint(t *testing.T) {
	// Default: appends --append-system-prompt with openui.PromptHint.
	args := claudeLaunchArgs([]string{"--settings", "/tmp/s.json"}, t.TempDir())
	found := false
	for i := 0; i < len(args)-1; i++ {
		if args[i] == "--append-system-prompt" && args[i+1] == openui.PromptHint {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("missing default --append-system-prompt in %q", args)
	}

	// Custom user --append-system-prompt: merges both prompts cleanly without duplicating the flag.
	merged := claudeLaunchArgs([]string{"--append-system-prompt", "Reply in Chinese"}, t.TempDir())
	count := 0
	for i := 0; i < len(merged)-1; i++ {
		if merged[i] == "--append-system-prompt" {
			count++
			if !strings.Contains(merged[i+1], "Reply in Chinese") || !strings.Contains(merged[i+1], openui.PromptHint) {
				t.Fatalf("merged prompt lost user or openui content: %q", merged[i+1])
			}
		}
	}
	if count != 1 {
		t.Fatalf("expected 1 --append-system-prompt flag, got %d in %q", count, merged)
	}

	// Custom --append-system-prompt=... form: preserves flag format and appends openui.PromptHint.
	eq := claudeLaunchArgs([]string{"--append-system-prompt=Be concise"}, t.TempDir())
	matchedEq := false
	for _, a := range eq {
		if strings.HasPrefix(a, "--append-system-prompt=") {
			if !strings.Contains(a, "Be concise") || !strings.Contains(a, openui.PromptHint) {
				t.Fatalf("merged = prompt lost content: %q", a)
			}
			matchedEq = true
		}
	}
	if !matchedEq {
		t.Fatalf("missing merged --append-system-prompt= arg in %q", eq)
	}
}
