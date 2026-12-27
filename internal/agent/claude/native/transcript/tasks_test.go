package transcript

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
)

func TestParseSyncsClaudeTaskCreateAndUpdateIntoTurnPlans(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	lines := []string{
		`{"type":"user","uuid":"u1","parentUuid":null,"sessionId":"s1","timestamp":"2026-12-13T12:00:00Z","message":{"role":"user","content":"Implement feature"}}`,
		`{"type":"assistant","uuid":"a1","parentUuid":"u1","sessionId":"s1","timestamp":"2026-12-13T12:00:01Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"tc1","name":"TaskCreate","input":{"subject":"Add parser","description":"Parse wire frames"}},{"type":"tool_use","id":"tc2","name":"TaskCreate","input":{"subject":"Add tests","description":"Verify edge cases"}}]}}`,
		`{"type":"user","uuid":"u2","parentUuid":"a1","sessionId":"s1","timestamp":"2026-12-13T12:00:02Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tc1","content":"Task #1 created successfully: Add parser"},{"type":"tool_result","tool_use_id":"tc2","content":"Task #2 created successfully: Add tests"}]}}`,
		`{"type":"assistant","uuid":"a2","parentUuid":"u2","sessionId":"s1","timestamp":"2026-12-13T12:00:03Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"tu1","name":"TaskUpdate","input":{"taskId":"1","status":"completed"}},{"type":"tool_use","id":"tu2","name":"TaskUpdate","input":{"taskId":"2","status":"in_progress"}},{"type":"text","text":"Parser done, writing tests."}]}}`,
		`{"type":"user","uuid":"u3","parentUuid":"a2","sessionId":"s1","timestamp":"2026-12-13T12:00:04Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu1","content":"Updated task #1 status"},{"type":"tool_result","tool_use_id":"tu2","content":"Updated task #2 status"}]}}`,
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	msgs, err := Parse(path)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	groups := msgfmt.GroupMessages(msgs)
	if len(groups) != 2 {
		t.Fatalf("groups len = %d, want 2", len(groups))
	}
	plan, body := msgfmt.ExtractTurnPlan(groups[1].Messages)
	if len(plan.Steps) != 2 ||
		plan.Steps[0] != (model.PresentedPlanStep{Step: "Add parser", Status: "completed"}) ||
		plan.Steps[1] != (model.PresentedPlanStep{Step: "Add tests", Status: "inProgress"}) {
		t.Fatalf("parsed transcript plan = %+v", plan)
	}
	if len(body) != 1 || body[0].Role != "assistant" {
		t.Fatalf("parsed transcript body = %+v", body)
	}
}
