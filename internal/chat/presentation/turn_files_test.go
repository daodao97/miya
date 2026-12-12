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

func TestCheckpointDiffSupersedesToolChangesAcrossTurnIDs(t *testing.T) {
	checkpointPatch := "diff --git a/app/api/order.go b/app/api/order.go\n" +
		"index 111..222 100644\n" +
		"--- a/app/api/order.go\n" +
		"+++ b/app/api/order.go\n" +
		"@@ -10,4 +10,4 @@\n" +
		" ctx\n" +
		"-oldPayType\n" +
		"+PayTypeAlipay\n" +
		" end\n" +
		"diff --git a/locales/zh/pricing.json b/locales/zh/pricing.json\n" +
		"index 333..444 100644\n" +
		"--- a/locales/zh/pricing.json\n" +
		"+++ b/locales/zh/pricing.json\n" +
		"@@ -1,2 +1,3 @@\n" +
		" {\n" +
		"+  \"alipay\": true,\n" +
		" }\n"

	// Antigravity reply: tool messages carry the agent epoch TurnID and absolute
	// paths, while the trailing checkpoint diff carries a synthetic t-* TurnID
	// and repo-relative paths.
	agyGroups := GroupMessages([]model.Message{
		{ID: 1, Role: "user", TurnID: "agy-epoch-1", Content: "switch xorpay to alipay"},
		{
			ID: 2, Role: "activity", Kind: "tool", TurnID: "agy-epoch-1", Status: "completed",
			Presentation: &model.MessagePresentation{
				Format: "files",
				Changes: []model.PresentedFileChange{
					{Path: "/Users/dev/repo/app/api/order.go", Diff: "@@ -1,3 +1,3 @@\n-a\n-b\n-c\n+x\n+y\n+z\n"},
				},
			},
		},
		{
			ID: 3, Role: "activity", Kind: "tool", TurnID: "agy-epoch-1", Status: "completed",
			Presentation: &model.MessagePresentation{
				Format: "files",
				Changes: []model.PresentedFileChange{
					{Path: "/Users/dev/repo/locales/zh/pricing.json", Diff: "@@ -1 +1,2 @@\n-{\n+{\n+  \"alipay\": true,\n"},
				},
			},
		},
		{ID: 4, Role: "assistant", Kind: "agentMessage", TurnID: "agy-epoch-1", Content: "updated"},
		{ID: 5, Role: "activity", Kind: "diff", ItemID: "checkpoint:t-100-1", TurnID: "t-100-1", Status: "completed", Content: checkpointPatch},
	})
	agyReply := agyGroups[len(agyGroups)-1]
	if len(agyReply.Files) != 2 || agyReply.Files[0].Path != "app/api/order.go" || agyReply.Files[1].Path != "locales/zh/pricing.json" {
		t.Fatalf("antigravity files = %+v, want 2 deduplicated checkpoint files", agyReply.Files)
	}
	wantStats := model.DiffLineStats{Added: 2, Deleted: 1}
	if agyReply.DiffStats != wantStats || FilesStats(agyReply.Files) != wantStats {
		t.Fatalf("antigravity stats = group:%+v files:%+v, want %+v", agyReply.DiffStats, FilesStats(agyReply.Files), wantStats)
	}

	// Claude Code / Pi reply: claudeTool edits carry empty TurnID and absolute
	// paths, followed by a checkpoint:* diff with TurnID "t-100-2".
	claudeGroups := GroupMessages([]model.Message{
		{ID: 10, Role: "user", Content: "switch xorpay to alipay"},
		tool("Edit", map[string]any{"file_path": "/Users/dev/repo/app/api/order.go", "old_string": "oldPayType", "new_string": "PayTypeAlipay"}, "completed"),
		tool("Write", map[string]any{"file_path": "/Users/dev/repo/locales/zh/pricing.json", "content": "{\n  \"alipay\": true,\n}\n"}, "completed"),
		{ID: 13, Role: "assistant", Kind: "agentMessage", Content: "updated"},
		{ID: 14, Role: "activity", Kind: "diff", ItemID: "checkpoint:t-100-2", TurnID: "t-100-2", Status: "completed", Content: checkpointPatch},
	})
	claudeReply := claudeGroups[len(claudeGroups)-1]
	if len(claudeReply.Files) != 2 || claudeReply.Files[0].Path != "app/api/order.go" || claudeReply.Files[1].Path != "locales/zh/pricing.json" {
		t.Fatalf("claude files = %+v, want 2 deduplicated checkpoint files", claudeReply.Files)
	}
	if claudeReply.DiffStats != wantStats || FilesStats(claudeReply.Files) != wantStats {
		t.Fatalf("claude stats = group:%+v files:%+v, want %+v", claudeReply.DiffStats, FilesStats(claudeReply.Files), wantStats)
	}
}
