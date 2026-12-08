package presentation

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"miya/internal/chat/model"
)

// TestMessagePresentationInvariants turns historical regressions (cca896d
// Antigravity activity icon crash, 42e6a02 workspace coordination note leak)
// into property tests over randomized messages.
func TestMessagePresentationInvariants(t *testing.T) {
	rng := rand.New(rand.NewSource(20261208))

	// 1. Regression cca896d: legacy icon names ("terminal", "lightbulb", "")
	// must NEVER survive Message(m); every icon must be mapped to a valid
	// non-legacy widget icon.
	legacyIcons := []string{"", "terminal", "lightbulb", "terminal-2", "bulb", "file", "search"}
	kinds := []string{"", "reasoning", "commandExecution", "fileChange", "claudeTool", "plan", "diff", "webSearch"}
	statuses := []string{"", "inProgress", "in_progress", "completed", "failed", "interrupted"}

	for i := 0; i < 200; i++ {
		icon := legacyIcons[rng.Intn(len(legacyIcons))]
		kind := kinds[rng.Intn(len(kinds))]
		status := statuses[rng.Intn(len(statuses))]
		m := model.Message{
			ID:      i + 1,
			Role:    "tool",
			Kind:    kind,
			Status:  status,
			Content: "Thinking...",
			Presentation: &model.MessagePresentation{
				Icon:    icon,
				Title:   "activity",
				Content: "Thinking...",
				Format:  "text",
			},
		}
		got := Message(m)
		if got.Icon == "terminal" || got.Icon == "lightbulb" {
			t.Fatalf("legacy crashing icon %q leaked for message %#v", got.Icon, m)
		}
		if strings.EqualFold(kind, "reasoning") && got.Content != "" {
			t.Fatalf("placeholder reasoning content %q was not cleared", got.Content)
		}
	}

	// 2. Regression 42e6a02: user messages (both with and without Presentation)
	// must never expose injected host coordination/memory blocks.
	injected := []string{
		"\n\n<miya-turn-note>\nOther conversation editing main.go\n</miya-turn-note>",
		"\n\n<miya_collaboration_v1>\npeer=1\n</miya_collaboration_v1>",
		"\n\nOther conversations work in this repository (1 peer):\n- a: foo.go\nDo not commit, revert, stash, or overwrite files the other conversations changed; coordinate or use a separate worktree if editing overlapping code.",
	}
	for i := 0; i < 60; i++ {
		clean := fmt.Sprintf("user request %d", i)
		block := injected[rng.Intn(len(injected))]
		for _, withPres := range []bool{false, true} {
			m := model.Message{
				ID:      i + 1,
				Role:    "user",
				Content: clean + block,
			}
			if withPres {
				m.Presentation = &model.MessagePresentation{Content: clean + block, Format: "text"}
			}
			got := Message(m)
			if got.Content != clean {
				t.Fatalf("withPres=%v: host note leaked in user message: got %q, want %q", withPres, got.Content, clean)
			}
		}
	}
}

// TestTurnFilesInvariants checks algebraic invariants of TurnFiles, editDiff,
// splitUnifiedDiff, and FilesStats:
//  1. FilesStats(TurnFiles(msgs)) == sum of individual file Stats, all >= 0.
//  2. editDiff(x, x) == "" (zero diff for identity edit).
//  3. In-progress / failed / interrupted claudetool edits never appear in TurnFiles.
//  4. Order of files in TurnFiles preserves first-touch order without duplicates.
func TestTurnFilesInvariants(t *testing.T) {
	rng := rand.New(rand.NewSource(20261208))

	// Identity edit invariant.
	for i := 0; i < 50; i++ {
		s := strings.Repeat("line\n", rng.Intn(5))
		if d := editDiff(s, s); d != "" {
			t.Fatalf("editDiff(s, s) = %q, want empty", d)
		}
	}

	// In-progress (both camelCase and snake_case), failed, interrupted tools
	// must be excluded from TurnFiles.
	for _, st := range []string{"inProgress", "in_progress", "failed", "interrupted"} {
		msgs := []model.Message{
			{
				ID:      1,
				Role:    "tool",
				Kind:    "claudeTool",
				Status:  st,
				Content: "Write\n{\"file_path\":\"secret.go\",\"content\":\"package main\\n\"}",
			},
		}
		if files := TurnFiles(msgs); len(files) != 0 {
			t.Fatalf("status=%q claudetool leaked into TurnFiles: %#v", st, files)
		}
	}

	// Randomized multi-file git unified diff splitting & stats aggregation.
	paths := []string{"a.go", "dir/b.go", "internal/c.go", "README.md"}
	for trial := 0; trial < 50; trial++ {
		var sb strings.Builder
		var expectedOrder []string
		seen := map[string]bool{}
		nFiles := 1 + rng.Intn(6)
		for f := 0; f < nFiles; f++ {
			p := paths[rng.Intn(len(paths))]
			if !seen[p] {
				seen[p] = true
				expectedOrder = append(expectedOrder, p)
			}
			sb.WriteString(fmt.Sprintf("diff --git a/%s b/%s\n--- a/%s\n+++ b/%s\n@@ -1,1 +1,2 @@\n-old\n+new1\n+new2\n", p, p, p, p))
		}
		msgs := []model.Message{
			{ID: 1, Role: "tool", Kind: "diff", TurnID: "t1", Content: sb.String()},
		}
		files := TurnFiles(msgs)
		if len(files) != len(expectedOrder) {
			t.Fatalf("trial=%d: got %d files, want %d", trial, len(files), len(expectedOrder))
		}
		var sumAdded, sumDeleted int
		for i, fc := range files {
			if fc.Path != expectedOrder[i] {
				t.Fatalf("trial=%d: order mismatch at %d: got %q, want %q", trial, i, fc.Path, expectedOrder[i])
			}
			if fc.Stats.Added < 0 || fc.Stats.Deleted < 0 {
				t.Fatalf("negative diff stats: %+v", fc.Stats)
			}
			sumAdded += fc.Stats.Added
			sumDeleted += fc.Stats.Deleted
		}
		total := FilesStats(files)
		if total.Added != sumAdded || total.Deleted != sumDeleted {
			t.Fatalf("FilesStats=%+v != sum (+%d/-%d)", total, sumAdded, sumDeleted)
		}
	}
}
