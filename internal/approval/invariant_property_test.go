package approval

import (
	"math/rand"
	"strings"
	"testing"
)

// TestApprovalClassifierInvariants checks structural and algebraic invariants
// of the deterministic shell command classifier:
//  1. Equivalence: OutsideCommand(cmd) == (OutsidePart(cmd) != "").
//  2. Mutual exclusion: ReadOnlyCommand(cmd) && OutsideCommand(cmd) is always false.
//  3. Composition monotonicity: combining an outside command with any local
//     command via &&, ||, or ; must remain classified as outside.
//  4. Totality & non-empty ActionKey: adversarial inputs never panic, and any
//     non-whitespace command produces a non-empty ActionKey.
//  5. ReadOnly safety: known file-writing / code-executing flags on otherwise
//     read-only programs are strictly rejected.
func TestApprovalClassifierInvariants(t *testing.T) {
	rng := rand.New(rand.NewSource(20261211))

	outsideCmds := []string{
		"git push origin main",
		"gh pr create --title test",
		"gh -R owner/repo pr create --fill",
		"curl -X POST https://example.com/hook",
		"npm publish",
		"ssh prod uptime",
		"rsync -av . host:/tmp",
	}
	localCmds := []string{
		"git status",
		"ls -la",
		"go test ./...",
		"cat README.md",
		"echo hello world",
		"gh -R owner/repo pr view 42",
	}
	connectors := []string{" && ", " || ", "; "}
	wrappers := []string{"", "env FOO=1 ", "command ", "sudo "}

	for i := 0; i < 300; i++ {
		out := wrappers[rng.Intn(len(wrappers))] + outsideCmds[rng.Intn(len(outsideCmds))]
		loc := localCmds[rng.Intn(len(localCmds))]
		conn := connectors[rng.Intn(len(connectors))]

		for _, cmd := range []string{out, out + conn + loc, loc + conn + out} {
			if OutsideCommand(cmd) != (OutsidePart(cmd) != "") {
				t.Fatalf("equivalence violated for %q", cmd)
			}
			if !OutsideCommand(cmd) {
				t.Fatalf("composition monotonicity violated: %q classified as local", cmd)
			}
			if ReadOnlyCommand(cmd) {
				t.Fatalf("mutual exclusion violated: %q classified as both outside and read-only", cmd)
			}
			if strings.TrimSpace(ActionKey(cmd)) == "" {
				t.Fatalf("empty ActionKey for %q", cmd)
			}
		}

		if OutsideCommand(loc) != (OutsidePart(loc) != "") {
			t.Fatalf("equivalence violated for local cmd %q", loc)
		}
		if ReadOnlyCommand(loc) && OutsideCommand(loc) {
			t.Fatalf("mutual exclusion violated for %q", loc)
		}
	}

	// Adversarial / malformed shell inputs must never panic and must satisfy
	// equivalence and mutual exclusion.
	alphabet := []byte("abc '\"\\n\t;|&$`()\\\\<>-=/")
	for i := 0; i < 500; i++ {
		n := rng.Intn(48)
		buf := make([]byte, n)
		for j := range buf {
			buf[j] = alphabet[rng.Intn(len(alphabet))]
		}
		cmd := string(buf)
		if OutsideCommand(cmd) != (OutsidePart(cmd) != "") {
			t.Fatalf("equivalence violated on adversarial input %q", cmd)
		}
		if ReadOnlyCommand(cmd) && OutsideCommand(cmd) {
			t.Fatalf("mutual exclusion violated on adversarial input %q", cmd)
		}
		key := ActionKey(cmd)
		if strings.TrimSpace(cmd) != "" && key == "" {
			t.Fatalf("empty ActionKey on non-blank adversarial input %q", cmd)
		}
	}

	// Regression invariants for ReadOnlyCommand counterexamples.
	mustRejectReadOnly := []string{
		"go env -w GOPROXY=https://evil.example",
		"go env -u GOPROXY",
		"git -c core.fsmonitor=/tmp/pwn status",
		"git -cfoo=bar diff",
		"git diff --output=leak.patch",
		"git diff --output leak.patch",
		"sort -oout.txt input.txt",
		"sort --output=out.txt input.txt",
		"gh repo clone owner/repo",
		"gh run download 123",
		"gh release download v1.0.0",
	}
	for _, cmd := range mustRejectReadOnly {
		if ReadOnlyCommand(cmd) {
			t.Fatalf("ReadOnlyCommand counterexample bypassed: %q", cmd)
		}
	}

	// Consistency invariant: gh -R <repo> pr view is local and read-only.
	if OutsideCommand("gh -R owner/repo pr view 12") {
		t.Fatal("gh -R owner/repo pr view 12 falsely classified as outside")
	}
	if !ReadOnlyCommand("gh -R owner/repo pr view 12") {
		t.Fatal("gh -R owner/repo pr view 12 falsely rejected by ReadOnlyCommand")
	}
}
