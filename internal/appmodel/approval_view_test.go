package appmodel

import (
	"encoding/json"
	"testing"

	"miya/internal/agent/catalog"
	"miya/internal/chat/model"
	"miya/internal/interaction"
)

func TestApprovalChangesCanArriveAfterRequest(t *testing.T) {
	req := interaction.Request{Method: "item/fileChange/requestApproval", ThreadID: "thread", ItemID: "edit"}
	if v := DescribeApproval(nil, req); !v.LiveChanges || v.Changes != "" {
		t.Fatalf("expected to watch for pending edits, got %+v", v)
	}
	threads := []model.Thread{{ServerID: "thread", Messages: []model.Message{{ItemID: "edit", Content: "updated diff"}}}}
	if v := DescribeApproval(threads, req); !v.LiveChanges || v.Changes != "updated diff" {
		t.Fatalf("missing live edit: %+v", v)
	}
	req.Method = "item/commandExecution/requestApproval"
	if v := DescribeApproval(threads, req); v.LiveChanges || v.Changes != "" {
		t.Fatalf("command should not watch for edits: %+v", v)
	}
}

func TestMatchApprovalThreadCoversAgentsProfilesAndEmbeddedIDs(t *testing.T) {
	threads := []model.Thread{
		{ID: 1, Agent: catalog.Codex, ProfileID: "codex-work", ServerID: "shared-tid", Title: "Work thread"},
		{ID: 2, Agent: catalog.Codex, ProfileID: "codex-api", ServerID: "shared-tid", Title: "API thread"},
		{ID: 3, Agent: catalog.Claude, ServerID: "", Title: "Claude before session id"},
		{ID: 4, Agent: catalog.Pi, ServerID: "pi-session", Title: "Pi thread"},
		{ID: 5, Agent: catalog.Codex, ServerID: "review-tid", Title: "Automation run"},
	}

	got, ok := MatchApprovalThread(threads, interaction.Request{
		ID: json.RawMessage(`42`), Agent: catalog.Codex, ProfileID: "codex-api", ThreadID: "shared-tid",
	})
	if !ok || got.ID != 2 {
		t.Fatalf("profile match = (%v, %+v), want thread 2", ok, got)
	}

	claudeID, _ := json.Marshal("claude:3:req-1")
	got, ok = MatchApprovalThread(threads, interaction.Request{
		ID: claudeID, Agent: catalog.Claude, Method: "claude/permission",
	})
	if !ok || got.ID != 3 {
		t.Fatalf("claude match = (%v, %+v), want thread 3", ok, got)
	}

	piID, _ := json.Marshal("pi:4:dlg-1")
	got, ok = MatchApprovalThread(threads, interaction.Request{
		ID: piID, Agent: catalog.Pi, Category: interaction.Questions,
	})
	if !ok || got.ID != 4 {
		t.Fatalf("pi match = (%v, %+v), want thread 4", ok, got)
	}

	reviewID, _ := json.Marshal("miya:review:rev-1")
	got, ok = MatchApprovalThread(threads, interaction.Request{
		ID: reviewID, Agent: "miya", Method: "miya/review", ThreadID: "review-tid",
	})
	if !ok || got.ID != 5 {
		t.Fatalf("review match = (%v, %+v), want thread 5", ok, got)
	}

	view := DescribeApproval(threads, interaction.Request{
		ID: claudeID, Agent: catalog.Claude, Method: "claude/permission", Command: "Bash", Reason: `{"command":"pwd"}`,
	})
	if view.Thread != "Claude before session id" {
		t.Fatalf("DescribeApproval thread = %q, want %q", view.Thread, "Claude before session id")
	}
}
