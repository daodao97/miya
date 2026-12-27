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

func TestExtractTurnPlanSupportsLegacyUpdateStepsAndClaudeTasks(t *testing.T) {
	// 1. Cached legacy Antigravity Run update_steps message without prior migration.
	rawAgy := `{"steps":[{"title":"Check ACP events","status":"done"},{"title":"Render checklist","status":"in_progress"}]}`
	agyMsgs := []model.Message{
		{
			ID: 10, Role: "activity", Kind: "tool", Status: "completed", Content: rawAgy,
			Presentation: &model.MessagePresentation{Title: "Run update_steps", Content: rawAgy, Format: "text"},
		},
		{ID: 11, Role: "assistant", Content: "Done."},
	}
	agyPlan, agyBody := ExtractTurnPlan(agyMsgs)
	if agyPlan.MessageID != 10 || len(agyPlan.Steps) != 2 ||
		agyPlan.Steps[0].Status != "completed" || agyPlan.Steps[1].Status != "inProgress" {
		t.Fatalf("legacy agy plan = %+v", agyPlan)
	}
	if len(agyBody) != 1 || agyBody[0].ID != 11 {
		t.Fatalf("legacy agy filtered = %+v", agyBody)
	}

	// 2. Multi-turn Claude Code 2.1+ TaskCreate / TaskUpdate aggregation, including
	// partial deletion, failed update retention, and cross-turn task updates.
	threadMsgs := []model.Message{
		{ID: 1, Role: "user", Content: "Build feature"},
		{ID: 2, Role: "tool", Kind: "claudeTool", Status: "completed", Content: "TaskCreate\n{\"subject\":\"Inspect models\"}\nTask #1 created successfully: Inspect models"},
		{ID: 3, Role: "tool", Kind: "claudeTool", Status: "completed", Content: "TaskCreate\n{\"subject\":\"Obsolete step\"}\nTask #2 created successfully: Obsolete step"},
		{ID: 4, Role: "tool", Kind: "claudeTool", Status: "completed", Content: "TaskCreate\n{\"subject\":\"Write tests\"}\nTask #3 created successfully: Write tests"},
		{ID: 5, Role: "tool", Kind: "claudeTool", Status: "completed", Content: "TaskUpdate\n{\"taskId\":\"1\",\"status\":\"completed\"}\nUpdated task #1"},
		{ID: 6, Role: "tool", Kind: "claudeTool", Status: "completed", Content: "TaskUpdate\n{\"taskId\":\"2\",\"status\":\"deleted\"}\nUpdated task #2"},
		{ID: 7, Role: "tool", Kind: "claudeTool", Status: "completed", Content: "Read\n{\"file_path\":\"model.go\"}"},
		{ID: 8, Role: "assistant", Content: "Turn 1 progress."},
		{ID: 9, Role: "user", Content: "Finish tests"},
		{ID: 10, Role: "tool", Kind: "claudeTool", Status: "failed", Content: "TaskUpdate\n{\"taskId\":\"999\",\"status\":\"completed\"}\nTask #999 not found"},
		{ID: 11, Role: "tool", Kind: "claudeTool", Status: "completed", Content: "TaskUpdate\n{\"taskId\":\"3\",\"subject\":\"Write unit and integration tests\",\"status\":\"in_progress\"}\nUpdated task #3"},
		{ID: 12, Role: "assistant", Content: "Running tests now."},
	}
	SyncClaudeTaskPlans(threadMsgs)
	groups := GroupMessages(threadMsgs)
	if len(groups) != 4 {
		t.Fatalf("groups len = %d, want 4", len(groups))
	}

	turn1Plan, turn1Body := ExtractTurnPlan(groups[1].Messages)
	if len(turn1Plan.Steps) != 2 ||
		turn1Plan.Steps[0] != (model.PresentedPlanStep{Step: "Inspect models", Status: "completed"}) ||
		turn1Plan.Steps[1] != (model.PresentedPlanStep{Step: "Write tests", Status: "pending"}) {
		t.Fatalf("turn 1 plan = %+v", turn1Plan)
	}
	if len(turn1Body) != 2 || turn1Body[0].ID != 7 || turn1Body[1].ID != 8 {
		t.Fatalf("turn 1 body = %+v", turn1Body)
	}

	turn2Plan, turn2Body := ExtractTurnPlan(groups[3].Messages)
	if len(turn2Plan.Steps) != 2 ||
		turn2Plan.Steps[0] != (model.PresentedPlanStep{Step: "Inspect models", Status: "completed"}) ||
		turn2Plan.Steps[1] != (model.PresentedPlanStep{Step: "Write unit and integration tests", Status: "inProgress"}) {
		t.Fatalf("turn 2 plan = %+v", turn2Plan)
	}
	// Failed TaskUpdate (ID 10) must remain visible in turn 2's inline stream.
	if len(turn2Body) != 2 || turn2Body[0].ID != 10 || turn2Body[1].ID != 12 {
		t.Fatalf("turn 2 body = %+v", turn2Body)
	}
}
