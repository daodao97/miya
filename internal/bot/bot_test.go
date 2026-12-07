package bot

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStoreCreateUpdateFilesAndUndo(t *testing.T) {
	root := filepath.Join(t.TempDir(), "bots")
	store, err := NewStore(root)
	if err != nil {
		t.Fatal(err)
	}

	view, err := store.Create(CreateInput{
		Name:    "Scout",
		Purpose: "Tracks pull requests and CI across my repos.",
		Agent:   "claude-code",
		Policy:  "on-request",
	})
	if err != nil {
		t.Fatal(err)
	}
	if view.Folder != "scout" {
		t.Fatalf("folder = %q, want scout", view.Folder)
	}
	if !view.FirstRun {
		t.Fatal("expected FirstRun=true on new bot")
	}
	if !strings.Contains(view.Purpose, "Tracks pull requests") {
		t.Fatalf("purpose = %q", view.Purpose)
	}
	if !store.IsHomePath(view.HomePath) {
		t.Fatalf("expected IsHomePath(%q) = true", view.HomePath)
	}
	if store.IsHomePath(filepath.Dir(root)) {
		t.Fatal("parent dir must not match IsHomePath")
	}

	// Ensure AGENTS.md and CLAUDE.md are NOT written inside bot home.
	for _, forbidden := range []string{"AGENTS.md", "CLAUDE.md"} {
		if _, err := os.Stat(filepath.Join(view.HomePath, forbidden)); !os.IsNotExist(err) {
			t.Fatalf("did not expect %s in bot home", forbidden)
		}
	}

	// Duplicate name is rejected case-insensitively.
	if _, err := store.Create(CreateInput{Name: "scout"}); err != ErrNameExists {
		t.Fatalf("duplicate create err = %v, want ErrNameExists", err)
	}

	// Save files & forget memory line & undo.
	mem := "# Memory\n\n- [2026-12-07] Prefer terse PR summaries.\n- [2026-12-07] Run go test before shipping.\n"
	soul := "# Scout\n\nWatches CI and summarizes failures.\n"
	detail, err := store.SaveFiles(FilesUpdate{ID: view.ID, Soul: &soul, Memory: &mem})
	if err != nil {
		t.Fatal(err)
	}
	if !detail.Bot.CanUndoMem {
		t.Fatal("expected CanUndoMem=true after memory write")
	}
	if detail.Bot.Purpose != "Watches CI and summarizes failures." {
		t.Fatalf("updated purpose = %q", detail.Bot.Purpose)
	}

	forgot, err := store.ForgetMemory(view.ID, "terse pr summaries")
	if err != nil || !forgot {
		t.Fatalf("ForgetMemory = %v, %v", forgot, err)
	}
	afterForget, err := store.Detail(view.ID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(afterForget.Memory, "terse PR summaries") {
		t.Fatalf("expected fact removed, got:\n%s", afterForget.Memory)
	}
	if !strings.Contains(afterForget.Memory, "Run go test") {
		t.Fatalf("expected other fact kept, got:\n%s", afterForget.Memory)
	}

	undone, err := store.UndoMemory(view.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(undone.Memory, "terse PR summaries") {
		t.Fatalf("expected UndoMemory to restore fact, got:\n%s", undone.Memory)
	}

	// Reload from disk preserves bot and home lookup.
	reloaded, err := NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	b, ok := reloaded.ByHomePath(view.HomePath)
	if !ok || b.ID != view.ID {
		t.Fatalf("ByHomePath after reload = %+v, %v", b, ok)
	}

	// MarkFirstRunDone clears FirstRun.
	if err := reloaded.MarkFirstRunDone(view.ID); err != nil {
		t.Fatal(err)
	}
	b, _ = reloaded.Get(view.ID)
	if b.FirstRun {
		t.Fatal("expected FirstRun=false after MarkFirstRunDone")
	}

	// Version guard catches stale updates.
	paused := true
	if _, err := reloaded.Update(UpdateInput{ID: view.ID, Version: 1, Paused: &paused}); err != ErrVersion {
		t.Fatalf("stale update err = %v, want ErrVersion", err)
	}
	updated, err := reloaded.Update(UpdateInput{ID: view.ID, Version: b.Version, Paused: &paused})
	if err != nil || !updated.Paused {
		t.Fatalf("Update = %+v, %v", updated, err)
	}

	// Delete with removeFiles cleans up home directory.
	if err := reloaded.Delete(view.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(view.HomePath); !os.IsNotExist(err) {
		t.Fatalf("expected home folder deleted, stat err = %v", err)
	}
}

func TestTurnContextPreambleAndIncrementalUpdates(t *testing.T) {
	tc := NewTurnContext()
	b := Bot{ID: "bot_1", Name: "Scout", FirstRun: true}
	files := HomeFiles{
		Soul:   "# Scout\n\nHelps triage bugs.\n",
		Memory: "# Memory\n\n- [2026-12-07] Use ``` fences safely.\n",
		Topics: []string{"release.md"},
		Skills: []string{"triage"},
	}

	first := tc.Prepare("sess-1", b, files, true)
	if !strings.Contains(first, "You are Scout") || !strings.Contains(first, "## First run") || !strings.Contains(first, "communication & coordination layer") {
		t.Fatalf("first preamble missing expected sections:\n%s", first)
	}
	if !strings.Contains(first, "````text") {
		t.Fatalf("expected 4-backtick fence for memory containing triple backticks:\n%s", first)
	}

	// Second turn with identical files produces no redundant note.
	if second := tc.Prepare("sess-1", b, files, false); second != "" {
		t.Fatalf("expected empty delta when unchanged, got:\n%s", second)
	}

	// Editing MEMORY.md triggers only a MEMORY.md delta.
	files.Memory += "- [2026-12-07] Always check CI logs first.\n"
	third := tc.Prepare("sess-1", b, files, false)
	if !strings.Contains(third, "MEMORY.md changed") || strings.Contains(third, "SOUL.md changed") {
		t.Fatalf("unexpected delta:\n%s", third)
	}

	// Rebind preserves session state across native ID assignment.
	tc.Rebind("sess-1", "native-1")
	if fourth := tc.Prepare("native-1", b, files, false); fourth != "" {
		t.Fatalf("expected empty delta after rebind, got:\n%s", fourth)
	}
}

func TestCapMemoryIndexAndAppend(t *testing.T) {
	folder := t.TempDir()
	for i := 0; i < 5; i++ {
		if err := AppendMemoryFact(folder, "fact line", time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(filepath.Join(folder, MemoryFileName))
	if err != nil {
		t.Fatal(err)
	}
	capped := CapMemoryIndex(string(raw), 3)
	if !strings.Contains(capped, "more lines in MEMORY.md not loaded") {
		t.Fatalf("expected truncation summary, got:\n%s", capped)
	}
}
