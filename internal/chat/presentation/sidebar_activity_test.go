package presentation

import (
	"testing"

	"miya/internal/chat/model"
)

func TestLiveOperationDetail(t *testing.T) {
	th := model.Thread{Busy: true, TurnID: "new", Messages: []model.Message{{Role: "activity", Kind: "commandExecution", Status: "inProgress", Content: "private args", TurnID: "new"}}}
	th.LiveOperation = LiveOperation(th)
	if th.LiveOperation != "command" || ActivityDetail(th, false, "") != tr("Running a command") {
		t.Fatal(th)
	}
	if got := ActivityDetail(th, true, "Choose a file"); got != "Choose a file" {
		t.Fatal(got)
	}
	th.TurnID = "another"
	if LiveOperation(th) != "" {
		t.Fatal("stale activity escaped its turn")
	}
	th.Busy = false
	th.CompletionNoticeBody = "Report ready."
	if got := ActivityDetail(th, false, ""); got != "Report ready." {
		t.Fatal(got)
	}
}

func TestActiveTurnToolSurvivesLongCronAndSteeredMessages(t *testing.T) {
	msgs := []model.Message{
		// Stale tool from an earlier turn must never leak into the active turn.
		{ID: 1, Role: "activity", Kind: "tool", Status: "inProgress", TurnID: "old-turn", StartedAtMs: 100},
		// Active turn starts with user prompt and an inProgress schedule/cron tool.
		{ID: 2, Role: "user", Content: "Monitor every 20 minutes", TurnID: "turn-2", SentAtMs: 1000},
		{ID: 3, Role: "activity", Kind: "tool", Status: "inProgress", TurnID: "turn-2", StartedAtMs: 1010},
	}
	// Append 45 completed tool + assistant rounds plus a steered user message.
	for i := 0; i < 45; i++ {
		msgs = append(msgs,
			model.Message{ID: 10 + i*2, Role: "activity", Kind: "tool", Status: "completed", TurnID: "turn-2", StartedAtMs: int64(1100 + i*10), CompletedAtMs: int64(1105 + i*10)},
			model.Message{ID: 11 + i*2, Role: "assistant", Kind: "agentMessage", Status: "completed", Content: "Round report", TurnID: "turn-2", StartedAtMs: int64(1106 + i*10), CompletedAtMs: int64(1109 + i*10)},
		)
	}
	msgs = append(msgs,
		model.Message{ID: 200, Role: "user", Content: "Also check US region", TurnID: "turn-2", SentAtMs: 2000},
		model.Message{ID: 201, Role: "assistant", Kind: "agentMessage", Status: "completed", Content: "Checked US region; waiting for next round.", TurnID: "turn-2", StartedAtMs: 2010, CompletedAtMs: 2020},
	)

	th := model.Thread{Busy: true, TurnID: "turn-2", StartedAtMs: 1000, Messages: msgs}
	if !HasActiveTurnTool(th) {
		t.Fatal("HasActiveTurnTool lost active schedule tool behind completed rounds and steered prompt")
	}
	if got := LiveOperation(th); got != "tool" {
		t.Fatalf("LiveOperation = %q, want tool", got)
	}

	// Once the schedule tool completes, only old-turn's stale tool remains inProgress,
	// which must NOT count for turn-2.
	th.Messages[2].Status = "completed"
	if HasActiveTurnTool(th) || LiveOperation(th) != "" {
		t.Fatalf("stale tool from old-turn leaked into turn-2: active=%v op=%q", HasActiveTurnTool(th), LiveOperation(th))
	}

	// In-progress reasoning and plan checklists are not running tools.
	th.Messages = append(th.Messages,
		model.Message{ID: 202, Role: "activity", Kind: "plan", Status: "inProgress", TurnID: "turn-2"},
		model.Message{ID: 203, Role: "activity", Kind: "reasoning", Status: "inProgress", TurnID: "turn-2"},
	)
	if HasActiveTurnTool(th) || LiveOperation(th) != "" {
		t.Fatalf("plan/reasoning treated as running tool: active=%v op=%q", HasActiveTurnTool(th), LiveOperation(th))
	}

	// A completed parent tool tracking an active sub-agent IS active work until a later
	// message marks that sub-agent completed.
	th.Messages = append(th.Messages,
		model.Message{ID: 204, Role: "tool", Kind: "claudeTool", Status: "completed", TurnID: "turn-2", Agents: []model.SubAgent{{ID: "sub-1", Status: "running"}}},
		model.Message{ID: 205, Role: "assistant", Status: "completed", Content: "Waiting for sub-agent", TurnID: "turn-2"},
	)
	if !HasActiveTurnTool(th) || LiveOperation(th) != "tool" {
		t.Fatalf("active sub-agent not recognized: active=%v op=%q", HasActiveTurnTool(th), LiveOperation(th))
	}
	th.Messages = append(th.Messages,
		model.Message{ID: 206, Role: "tool", Kind: "claudeTool", Status: "completed", TurnID: "turn-2", Agents: []model.SubAgent{{ID: "sub-1", Status: "completed"}}},
	)
	if HasActiveTurnTool(th) || LiveOperation(th) != "" {
		t.Fatalf("completed sub-agent stayed active: active=%v op=%q", HasActiveTurnTool(th), LiveOperation(th))
	}
}
