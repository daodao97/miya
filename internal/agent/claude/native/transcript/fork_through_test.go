package transcript

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestForkThroughClonesWholeAndPrefixWithoutMutatingOriginal(t *testing.T) {
	dir := t.TempDir()
	orig := filepath.Join(dir, "orig.jsonl")
	lines := []string{
		`{"type":"user","uuid":"u1","parentUuid":null,"sessionId":"orig","message":{"role":"user","content":"first question"}}`,
		`{"type":"assistant","uuid":"a1","parentUuid":"u1","sessionId":"orig","message":{"role":"assistant","content":[{"type":"text","text":"first answer"}]}}`,
		`{"type":"user","uuid":"u2","parentUuid":"a1","sessionId":"orig","message":{"role":"user","content":"second question"}}`,
		`{"type":"assistant","uuid":"a2","parentUuid":"u2","sessionId":"orig","message":{"role":"assistant","content":[{"type":"text","text":"second answer"}]}}`,
	}
	if err := os.WriteFile(orig, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if id, err := ForkBeforeMessage(orig, 1, "u1"); err == nil || id != "" {
		t.Fatal("a stale prompt index must not fork past the selected message")
	}

	// Fork keeping only turn 1 (promptCount=1)
	midID, err := ForkThrough(orig, 1)
	if err != nil {
		t.Fatalf("ForkThrough(1): %v", err)
	}
	midBytes, err := os.ReadFile(filepath.Join(dir, midID+".jsonl"))
	if err != nil {
		t.Fatalf("read mid fork: %v", err)
	}
	midText := string(midBytes)
	if !strings.Contains(midText, "first answer") || strings.Contains(midText, "second question") {
		t.Fatalf("mid fork had unexpected content:\n%s", midText)
	}
	if strings.Contains(midText, `"orig"`) {
		t.Fatalf("mid fork still references original sessionId:\n%s", midText)
	}

	// Fork keeping the entire branch (promptCount=0)
	fullID, err := ForkThrough(orig, 0)
	if err != nil {
		t.Fatalf("ForkThrough(0): %v", err)
	}
	fullBytes, err := os.ReadFile(filepath.Join(dir, fullID+".jsonl"))
	if err != nil {
		t.Fatalf("read full fork: %v", err)
	}
	fullText := string(fullBytes)
	if !strings.Contains(fullText, "first answer") || !strings.Contains(fullText, "second answer") {
		t.Fatalf("full fork missing turns:\n%s", fullText)
	}
}
