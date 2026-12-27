package memory

import (
	"math/rand"
	"strings"
	"testing"
)

// TestStripContextIdempotenceAndPermutationProperty proves two invariants
// about StripContext (and guards regression 42e6a02):
//  1. Idempotence: StripContext(StripContext(x)) == StripContext(x) for all x.
//  2. Order-independent stripping: appending any subset and permutation of
//     host-injected blocks (<miya-memory>, <miya-turn-note>,
//     <miya_collaboration_v1>, and legacy overlap notices) to arbitrary user
//     text always recovers the exact original user text.
func TestStripContextIdempotenceAndPermutationProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(20261208))

	userTexts := []string{
		"",
		"hello world",
		"fix the login bug\nwith multiple lines",
		"请帮我检查 internal/memory/context.go 的边界情况",
		"User mentions <miya-memory> inline without suffix",
		"trailing spaces   ",
	}

	blocks := []string{
		contextPrefix + "- fact 1\n- fact 2" + contextSuffix,
		turnNotePrefix + "Other worktree is editing auth.go" + turnNoteSuffix,
		"\n\n<miya_collaboration_v1>\npeer=alpha\n</miya_collaboration_v1>",
		legacyOverlapPrefix + "2 peers):\n- peer1: foo.go" + legacyOverlapSuffix,
	}

	for _, base := range userTexts {
		// Base text itself must be a fixed point.
		if got := StripContext(base); got != base {
			t.Fatalf("StripContext altered clean user text %q -> %q", base, got)
		}

		// Try 40 random non-empty permutations of subsets of blocks.
		for trial := 0; trial < 40; trial++ {
			k := 1 + rng.Intn(len(blocks))
			perm := rng.Perm(len(blocks))[:k]
			var sb strings.Builder
			sb.WriteString(base)
			for _, idx := range perm {
				sb.WriteString(blocks[idx])
			}
			augmented := sb.String()

			once := StripContext(augmented)
			if once != base {
				t.Fatalf("permutation %v failed to recover base %q: got %q", perm, base, once)
			}
			twice := StripContext(once)
			if twice != once {
				t.Fatalf("idempotence violated: StripContext(%q) = %q", once, twice)
			}
		}
	}

	// Adversarial strings containing partial tags must still be idempotent.
	frags := []string{
		contextPrefix, contextSuffix, turnNotePrefix, turnNoteSuffix,
		"\n\n<miya_collaboration_v1>\n", "\n</miya_collaboration_v1>",
		legacyOverlapPrefix, legacyOverlapSuffix, "hello\n", "  ",
	}
	for i := 0; i < 200; i++ {
		n := 1 + rng.Intn(6)
		var sb strings.Builder
		for j := 0; j < n; j++ {
			sb.WriteString(frags[rng.Intn(len(frags))])
		}
		raw := sb.String()
		once := StripContext(raw)
		twice := StripContext(once)
		if twice != once {
			t.Fatalf("idempotence violated on adversarial input:\nraw:   %q\nonce:  %q\ntwice: %q", raw, once, twice)
		}
	}
}
