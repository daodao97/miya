package view

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
)

func TestTurnOutlineExtractsTurnsAndAggregatesDiffStats(t *testing.T) {
	edit, _ := json.Marshal(map[string]any{
		"file_path":  "/repo/internal/widgets/git_panel.go",
		"old_string": "old",
		"new_string": "new1\nnew2\nnew3",
	})
	thread := model.Thread{
		ID: 1,
		Messages: []model.Message{
			{ID: 1, Role: "user", Content: "First prompt to refactor the diff toolbar", SentAtMs: 100},
			{ID: 2, Role: "tool", Kind: "claudeTool", Content: "Edit\n" + string(edit), Status: "completed"},
			{ID: 3, Role: "assistant", Content: "Done refactoring.", CompletedAtMs: 120},
			{ID: 4, Role: "user", Content: strings.Repeat("Long prompt text ", 10), SentAtMs: 200},
			{ID: 5, Role: "assistant", Content: "Handled second turn.", CompletedAtMs: 240},
		},
	}

	entries := TurnOutlineFor(thread, false)
	if len(entries) != 2 {
		t.Fatalf("TurnOutlineFor returned %d entries, want 2: %+v", len(entries), entries)
	}
	if entries[0].Turn != 1 || entries[0].GroupIndex != 0 || entries[0].Preview != "First prompt to refactor the diff toolbar" {
		t.Fatalf("unexpected entry 0: %+v", entries[0])
	}
	if entries[0].Added != 3 || entries[0].Deleted != 1 || entries[0].Files != 1 {
		t.Fatalf("entry 0 diff stats = +%d -%d (%d files), want +3 -1 (1 file)", entries[0].Added, entries[0].Deleted, entries[0].Files)
	}
	if entries[1].Turn != 2 || !strings.HasSuffix(entries[1].Preview, "…") {
		t.Fatalf("unexpected entry 1: %+v", entries[1])
	}
	if entries[1].GroupIndex <= entries[0].GroupIndex {
		t.Fatalf("expected increasing group indices, got %d <= %d", entries[1].GroupIndex, entries[0].GroupIndex)
	}
}

func TestTurnFilesReviewInGitButtonCallback(t *testing.T) {
	edit, _ := json.Marshal(map[string]any{
		"file_path":  "/repo/internal/a.go",
		"old_string": "a",
		"new_string": "b",
	})
	host := newSnapshotHost(model.Thread{ID: 1, HistoryLoaded: true, Messages: []model.Message{
		{ID: 1, Role: "user", Content: "fix"},
		{ID: 2, Role: "tool", Kind: "claudeTool", Content: "Edit\n" + string(edit), Status: "completed"},
		{ID: 3, Role: "assistant", Kind: "agentMessage", Content: "Done.", Status: "completed"},
	}})
	var opened string
	v := NewConversationView(host)
	v.OpenFileInGit = func(p string) { opened = p }
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { v.MessageList(host.ViewThread) })
	}, 744, 600)
	defer tt.Close()
	tt.Frame()
	if err := tt.Click(tr("Review in Git")); err != nil {
		t.Fatalf("failed clicking Review in Git: %v", err)
	}
	if opened != "/repo/internal/a.go" {
		t.Fatalf("OpenFileInGit got %q, want /repo/internal/a.go", opened)
	}
}
