package presentation

import (
	"encoding/json"
	"testing"

	"miya/internal/chat/model"
)

func tool(name string, input map[string]any, status string) model.Message {
	data, _ := json.Marshal(input)
	return model.Message{Role: "tool", Kind: "claudeTool", Content: name + "\n" + string(data), Status: status}
}

func TestTurnFilesFromEdits(t *testing.T) {
	files := TurnFiles([]model.Message{
		tool("Edit", map[string]any{"file_path": "/p/a.go", "old_string": "x := 1\ny := 2", "new_string": "x := 3"}, "completed"),
		tool("Write", map[string]any{"file_path": "/p/b.md", "content": "one\ntwo\n"}, "completed"),
		tool("MultiEdit", map[string]any{"file_path": "/p/a.go", "edits": []any{map[string]any{"old_string": "z", "new_string": "w"}}}, "completed"),
		tool("Edit", map[string]any{"file_path": "/p/failed.go", "old_string": "a", "new_string": "b"}, "failed"),
		tool("Read", map[string]any{"file_path": "/p/c.go"}, "completed"),
	})
	if len(files) != 2 || files[0].Path != "/p/a.go" || files[1].Path != "/p/b.md" {
		t.Fatalf("files %+v", files)
	}
	if s := files[0].Stats; s.Added != 2 || s.Deleted != 3 {
		t.Fatalf("a.go stats %+v, diff:\n%s", s, files[0].Diff)
	}
	if s := files[1].Stats; s.Added != 2 || s.Deleted != 0 {
		t.Fatalf("b.md stats %+v", s)
	}
}

func TestTurnFilesFromCodexDiff(t *testing.T) {
	diff := "diff --git a/x.go b/x.go\nindex 1..2 100644\n--- a/x.go\n+++ b/x.go\n@@ -1,2 +1,2 @@\n-old\n--- not a header\n+new\n" +
		"diff --git a/gone.txt b/gone.txt\ndeleted file mode 100644\n--- a/gone.txt\n+++ /dev/null\n@@ -1 +0,0 @@\n-bye\n"
	change := model.Message{Kind: "fileChange", TurnID: "t1", Status: "completed", Item: &model.Activity{}}
	files := TurnFiles([]model.Message{change, {Kind: "diff", TurnID: "t1", Content: "stale"}, {Kind: "diff", TurnID: "t1", Content: diff}})
	if len(files) != 2 || files[0].Path != "x.go" || files[1].Path != "gone.txt" {
		t.Fatalf("files %+v", files)
	}
	if s := files[0].Stats; s.Added != 1 || s.Deleted != 2 {
		t.Fatalf("x.go stats %+v", s)
	}
	if s := files[1].Stats; s.Added != 0 || s.Deleted != 1 {
		t.Fatalf("gone.txt stats %+v", s)
	}
}

func TestClaudeRepliesCountTheirEdits(t *testing.T) {
	groups := GroupMessages([]model.Message{
		{ID: 1, Role: "user", Content: "fix"},
		tool("Edit", map[string]any{"file_path": "/p/a.go", "old_string": "a", "new_string": "b\nc"}, "completed"),
		{ID: 3, Role: "assistant", Kind: "agentMessage", Content: "done"},
	})
	reply := groups[len(groups)-1]
	if len(reply.Files) != 1 || reply.DiffStats.Added != 2 || reply.DiffStats.Deleted != 1 {
		t.Fatalf("reply %+v", reply)
	}
}
