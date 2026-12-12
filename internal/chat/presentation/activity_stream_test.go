package presentation

import (
	"encoding/json"
	"testing"

	"miya/internal/chat/model"
	"miya/locales"
)

func TestActivitySummarySeparatesLiveCountsFromHistory(t *testing.T) {
	messages := []model.Message{
		{Kind: "commandExecution", Status: "completed", StartedAtMs: 2000, CompletedAtMs: 8000},
		{Kind: "commandExecution", Status: "failed", StartedAtMs: 1000, CompletedAtMs: 6000},
		{Kind: "reasoning", Status: "inProgress", StartedAtMs: 9000},
		{Kind: "webSearch", Status: "running", StartedAtMs: 8500},
		{Kind: "tool", Status: "interrupted"},
	}
	s := SummarizeActivities(messages)
	if s.RunningCount != 2 || s.LatestRunningIndex != 3 || s.StartedAtMs != 1000 || s.CompletedAtMs != 8000 {
		t.Fatalf("live activities or elapsed time bounds = %+v", s)
	}
	if s.CompactLabel != "5 activities" || s.TitleLabel != "Ran 1 command · 2 running · 1 interrupted" || s.FailureLabel != "1 failed" ||
		s.Label != "Ran 1 command · 2 running · 1 failed · 1 interrupted" {
		t.Fatalf("activity labels = %+v", s)
	}
	messages[2].Status = "completed"
	messages[3].Status = "failed"
	done := SummarizeActivities(messages)
	if done.CompactLabel != s.CompactLabel || done.RunningCount != 0 || done.FailureLabel != "2 failed" {
		t.Fatalf("finished activities = %+v", done)
	}
}

func TestActivitySummaryCountsMessagesTrackingActiveAgentsOnce(t *testing.T) {
	s := SummarizeActivities([]model.Message{
		{Kind: "tool", Status: "in_progress", Agents: []model.SubAgent{{Status: "running"}}},
		{Kind: "tool", Status: "completed", Agents: []model.SubAgent{{Status: "running"}, {Status: "pending"}}},
		{Kind: "tool", Status: "completed", Agents: []model.SubAgent{{Status: "completed"}}},
	})
	if s.RunningCount != 2 || s.LatestRunningIndex != 1 || s.Label != "3 activities" || s.FailureLabel != "" {
		t.Fatalf("sub-agent activities = %+v", s)
	}
}

func TestActivitySummaryIgnoresStaleAgentsAndTurnTiming(t *testing.T) {
	s := SummarizeActivities([]model.Message{
		{Kind: "tool", Status: "completed", StartedAtMs: 1000, CompletedAtMs: 9000, Agents: []model.SubAgent{{ID: "one", Status: "running"}}},
		{Kind: "tool", Status: "completed", StartedAtMs: 1000, CompletedAtMs: 9000, Agents: []model.SubAgent{{ID: "one", Status: "completed"}}},
	})
	if s.RunningCount != 0 || s.CompletedAtMs != 0 {
		t.Fatalf("stale activity or duplicated turn time: %+v", s)
	}
}

func TestActivitySummaryLocalizedCounts(t *testing.T) {
	previous := locales.Current()
	t.Cleanup(func() { locales.SetCurrent(previous) })
	locales.SetCurrent("zh-Hans")
	failed := model.Message{Kind: "commandExecution", Status: "failed"}
	one := SummarizeActivities([]model.Message{failed})
	two := SummarizeActivities([]model.Message{failed, failed})
	if one.CompactLabel != "1 项活动" || one.FailureLabel != "1 项失败" || one.TitleLabel != "" ||
		two.CompactLabel != "2 项活动" || two.FailureLabel != "2 项失败" || two.TitleLabel != "" {
		t.Fatalf("Chinese labels = %+v, %+v", one, two)
	}
}

func TestExtractTurnPlanAndWindowing(t *testing.T) {
	todoArgs, _ := json.Marshal(map[string]any{
		"todos": []map[string]any{
			{"content": "Step 1", "status": "completed"},
			{"content": "Step 2", "status": "completed"},
			{"content": "Step 3", "status": "completed"},
			{"content": "Step 4", "status": "in_progress"},
			{"content": "Step 5", "status": "pending"},
			{"content": "Step 6", "status": "pending"},
			{"content": "Step 7", "status": "pending"},
			{"content": "Step 8", "status": "pending"},
			{"content": "Step 9", "status": "pending"},
		},
	})
	msgs := []model.Message{
		{ID: 1, Role: "activity", Kind: "plan", Plan: []model.PlanStep{{Step: "Old", Status: "completed"}}},
		{ID: 2, Role: "tool", Kind: "claudeTool", Status: "completed", Content: "Read\n{\"file_path\":\"a.go\"}"},
		{ID: 3, Role: "tool", Kind: "claudeTool", Status: "completed", Content: "TodoWrite\n" + string(todoArgs)},
		{ID: 4, Role: "assistant", Content: "Working on it."},
	}
	plan, filtered := ExtractTurnPlan(msgs)
	if plan.MessageID != 3 || len(plan.Steps) != 9 || plan.Steps[3].Status != "inProgress" {
		t.Fatalf("plan = %+v", plan)
	}
	if len(filtered) != 2 || filtered[0].ID != 2 || filtered[1].ID != 4 {
		t.Fatalf("filtered = %+v", filtered)
	}
	visible, before, after := WindowPlanSteps(plan.Steps, 5)
	if len(visible) != 5 || before != 1 || after != 3 || visible[2].Step != "Step 4" {
		t.Fatalf("window = len:%d before:%d after:%d first:%q mid:%q", len(visible), before, after, visible[0].Step, visible[2].Step)
	}
}

func TestExpandedActivityBlocksGroupsOnlyReadOnlyExploration(t *testing.T) {
	read := func(id int, path string) model.Message {
		return model.Message{
			ID: id, Role: "activity", Kind: "tool", Status: "completed",
			Presentation: &model.MessagePresentation{Title: "Read " + path, Action: "read", Paths: []string{path}},
		}
	}
	edit := model.Message{
		ID: 5, Role: "activity", Kind: "tool", Status: "completed",
		Presentation: &model.MessagePresentation{Title: "Edit main.go", Action: "edit", Paths: []string{"main.go"}},
	}
	failedRead := read(6, "missing.go")
	failedRead.Status = "failed"
	msgs := []model.Message{
		read(1, "a.go"),
		read(2, "b.go"),
		read(3, "c.go"),
		{ID: 4, Role: "activity", Kind: "reasoning", Status: "completed", Content: "Check."},
		edit,
		failedRead,
		read(7, "d.go"),
	}
	blocks := ExpandedActivityBlocks(msgs)
	if len(blocks) != 4 {
		t.Fatalf("blocks = %+v", blocks)
	}
	if !blocks[0].Grouped || len(blocks[0].Messages) != 4 {
		t.Fatalf("expected first 4 exploration items grouped, got %+v", blocks[0])
	}
	if blocks[1].Grouped || blocks[1].Messages[0].ID != 5 {
		t.Fatalf("edit should stay ungrouped: %+v", blocks[1])
	}
	if blocks[2].Grouped || blocks[2].Messages[0].ID != 6 {
		t.Fatalf("failed item should stay ungrouped: %+v", blocks[2])
	}
	if blocks[3].Grouped || blocks[3].Messages[0].ID != 7 {
		t.Fatalf("trailing single read should stay ungrouped: %+v", blocks[3])
	}
}

func TestReasoningPreviewAndDurationTitle(t *testing.T) {
	m := model.Message{
		ID: 1, Role: "activity", Kind: "reasoning", Status: "completed",
		StartedAtMs: 1000, CompletedAtMs: 14_000,
		Content: "## Checking tests\n- Found **two** `cases` to verify.",
	}
	if got := Message(m).Title; got != "Thought for 13s" {
		t.Fatalf("title = %q, want Thought for 13s", got)
	}
	if got := ReasoningPreview(m.Content); got != "Found two cases to verify." {
		t.Fatalf("preview = %q", got)
	}
}
