package openui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnsureSkillRootMaterializesValidMiyaUISkill(t *testing.T) {
	base := t.TempDir()
	root, err := EnsureSkillRoot(base)
	if err != nil {
		t.Fatalf("EnsureSkillRoot failed: %v", err)
	}
	wantRoot := filepath.Join(base, "skills")
	if root != wantRoot {
		t.Fatalf("root = %q, want %q", root, wantRoot)
	}
	skillPath := filepath.Join(root, SkillName, "SKILL.md")
	data, err := os.ReadFile(skillPath)
	if err != nil {
		t.Fatalf("read SKILL.md: %v", err)
	}
	text := string(data)
	for _, want := range []string{
		"name: miya-ui",
		"```openui",
		"mcp__miya__show_ui",
		"Chart(type, data",
		"Svg(children, viewBox",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("SKILL.md missing %q", want)
		}
	}

	// Second call must be idempotent and leave the file untouched.
	info1, err := os.Stat(skillPath)
	if err != nil {
		t.Fatal(err)
	}
	root2, err := EnsureSkillRoot(base)
	if err != nil || root2 != wantRoot {
		t.Fatalf("second EnsureSkillRoot = (%q, %v), want (%q, nil)", root2, err, wantRoot)
	}
	info2, err := os.Stat(skillPath)
	if err != nil {
		t.Fatal(err)
	}
	if !info1.ModTime().Equal(info2.ModTime()) {
		t.Fatalf("EnsureSkillRoot rewrote unchanged SKILL.md")
	}

	// Verify the minimal working example embedded in SKILL.md parses and evaluates cleanly.
	_, afterFence, ok := strings.Cut(text, "````openui\n")
	if !ok {
		t.Fatal("missing embedded openui example fence in SKILL.md")
	}
	example, _, ok := strings.Cut(afterFence, "\n````")
	if !ok {
		t.Fatal("unterminated embedded openui example fence in SKILL.md")
	}
	rt := NewRuntime(example, false)
	if len(rt.Program().Errors) > 0 {
		t.Fatalf("embedded example produced parse errors: %+v", rt.Program().Errors)
	}
	rootNode := rt.Root()
	if rootNode == nil || rootNode.Type != "Card" {
		t.Fatalf("embedded example failed to evaluate root Card: %+v", rootNode)
	}
	if got, _ := rt.Get("price").StrictFloat(); got != 24.99 {
		t.Fatalf("example $price = %v, want 24.99", rt.Get("price"))
	}
	if got, _ := rt.Get("cost").StrictFloat(); got != 15 {
		t.Fatalf("example $cost = %v, want 15", rt.Get("cost"))
	}
	// Verify the formatted margin Title renders "$9.99" cleanly.
	grid := rootNode.Arg(0).AsNodes()[1]
	marginCard := grid.Arg(0).AsNodes()[1]
	marginTitle := marginCard.Arg(0).AsNodes()[1].Arg(0).DisplayString()
	if marginTitle != "$9.99" {
		t.Fatalf("example formatted unit margin = %q, want %q", marginTitle, "$9.99")
	}
}

func TestEnsureSkillRootRejectsEmptyBaseDir(t *testing.T) {
	if _, err := EnsureSkillRoot(""); err == nil {
		t.Fatal("expected error for empty baseDir")
	}
}
