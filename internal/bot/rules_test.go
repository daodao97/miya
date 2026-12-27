package bot

import (
	"strings"
	"testing"
)

func TestStoreEnsureDefaultAndDismiss(t *testing.T) {
	root := t.TempDir()
	store, err := NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	v, created, err := store.EnsureDefault("codex", "codex-default", "on-request")
	if err != nil || !created || !v.Builtin || v.Name != DefaultCoordinatorName {
		t.Fatalf("EnsureDefault = (%+v, %v, %v)", v, created, err)
	}
	// Calling EnsureDefault again is a no-op.
	if _, again, err := store.EnsureDefault("codex", "codex-default", "on-request"); err != nil || again {
		t.Fatalf("second EnsureDefault created=%v err=%v", again, err)
	}
	// Built-in coordinator sorts before alphabetically earlier custom bots.
	if _, err := store.Create(CreateInput{Name: "Alpha", Agent: "codex"}); err != nil {
		t.Fatal(err)
	}
	list := store.List()
	if len(list) != 2 || !list[0].Builtin || list[1].Name != "Alpha" {
		t.Fatalf("unexpected bot sort order: %+v", list)
	}

	// Deleting the built-in bot records DefaultDismissed across reloads.
	if err := store.Delete(v.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(list[1].ID, true); err != nil {
		t.Fatal(err)
	}
	reloaded, err := NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, resurrected, err := reloaded.EnsureDefault("codex", "codex-default", "on-request"); err != nil || resurrected {
		t.Fatalf("deleted default bot resurrected=%v err=%v", resurrected, err)
	}
}

func TestStandingRulesAndTurnContextDelta(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	v, err := store.Create(CreateInput{Name: "Scout", Agent: "codex"})
	if err != nil {
		t.Fatal(err)
	}

	rules, added, err := store.AddRule(v.ID, "Always lead status updates with the conclusion.")
	if err != nil || !added || len(rules) != 1 {
		t.Fatalf("AddRule 1 = (%v, %v, %v)", rules, added, err)
	}
	// Case-insensitive duplicate is ignored cleanly.
	rules, added, err = store.AddRule(v.ID, "always lead status updates with the conclusion.")
	if err != nil || added || len(rules) != 1 {
		t.Fatalf("AddRule dup = (%v, %v, %v)", rules, added, err)
	}
	rules, added, err = store.AddRule(v.ID, "Run go vet before reporting done.")
	if err != nil || !added || len(rules) != 2 {
		t.Fatalf("AddRule 2 = (%v, %v, %v)", rules, added, err)
	}

	b, _ := store.Get(v.ID)
	tc := NewTurnContext()
	tasks := []RecentTask{{ID: "task-42", Title: "Fix export encoding", Project: "miya", State: "completed"}}
	note1 := tc.PrepareWithTasks("s1", b, ReadHomeFiles(v.HomePath), false, tasks)
	if !strings.Contains(note1, "## Standing rules (RULES.md)") || !strings.Contains(note1, "1. Always lead status updates") || !strings.Contains(note1, "`task-42`") {
		t.Fatalf("initial TurnNote missing rules or recent tasks:\n%s", note1)
	}

	// Unchanged files and tasks emit empty delta.
	if note2 := tc.PrepareWithTasks("s1", b, ReadHomeFiles(v.HomePath), false, tasks); note2 != "" {
		t.Fatalf("expected empty delta, got:\n%s", note2)
	}

	// Removing by 1-based index updates RULES.md and triggers a compact delta.
	rules, removed, ok, err := store.RemoveRule(v.ID, "#1")
	if err != nil || !ok || !strings.Contains(removed, "conclusion") || len(rules) != 1 {
		t.Fatalf("RemoveRule(#1) = (%v, %q, %v, %v)", rules, removed, ok, err)
	}
	note3 := tc.PrepareWithTasks("s1", b, ReadHomeFiles(v.HomePath), false, tasks)
	if !strings.Contains(note3, "RULES.md changed") || !strings.Contains(note3, "Run go vet") {
		t.Fatalf("expected rules delta, got:\n%s", note3)
	}

	// Removing by substring clears the remaining rule.
	rules, removed, ok, err = store.RemoveRule(v.ID, "go vet")
	if err != nil || !ok || len(rules) != 0 || !strings.Contains(removed, "go vet") {
		t.Fatalf("RemoveRule(substring) = (%v, %q, %v, %v)", rules, removed, ok, err)
	}
	note4 := tc.PrepareWithTasks("s1", b, ReadHomeFiles(v.HomePath), false, tasks)
	if !strings.Contains(note4, "no standing rules") {
		t.Fatalf("expected empty rules delta, got:\n%s", note4)
	}
}

func TestBotAvatarNormalizationAndPersistence(t *testing.T) {
	if got := NormalizeAvatar("CLOVER:RED"); got != "clover:red" {
		t.Fatalf("NormalizeAvatar = %q, want clover:red", got)
	}
	if got := NormalizeAvatar("initials"); got != AvatarInitials {
		t.Fatalf("NormalizeAvatar(initials) = %q", got)
	}
	if got := NormalizeAvatar("unknown:blue"); got != "" {
		t.Fatalf("NormalizeAvatar(unknown) = %q, want empty", got)
	}
	if _, ok := ParseAvatar(AvatarInitials, "Scout", false); ok {
		t.Fatal("expected initials mode to disable mascot")
	}
	spec, ok := ParseAvatar("", "Miya", true)
	if !ok || spec.Shape != "blob" || spec.Color != "blue" {
		t.Fatalf("builtin default avatar = (%+v, %v)", spec, ok)
	}

	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	v, err := store.Create(CreateInput{Name: "Scout", Avatar: "clover:red", Agent: "codex"})
	if err != nil || v.Avatar != "clover:red" {
		t.Fatalf("Create avatar = (%q, %v)", v.Avatar, err)
	}
	nextAvatar := "star:violet"
	updated, err := store.Update(UpdateInput{ID: v.ID, Version: v.Version, Avatar: &nextAvatar})
	if err != nil || updated.Avatar != "star:violet" {
		t.Fatalf("Update avatar = (%q, %v)", updated.Avatar, err)
	}
}
