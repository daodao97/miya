package presentation

import (
	"encoding/json"
	"testing"

	"miya/internal/chat/model"
	dg "miya/internal/delegation"
)

func TestDelegationCallUnwrapsMiyaManageTellTask(t *testing.T) {
	codexTell := model.Message{
		Role:   "tool",
		Kind:   "mcpToolCall",
		Status: "inProgress",
		Item: &model.Activity{
			Server:    "miya",
			Tool:      "miya_manage",
			Arguments: json.RawMessage(`{"action":"tell_task","args":{"request_id":"req-codex-1","task_id":"task-123","title":"Refine fix","task":"Add regression tests"}}`),
		},
	}
	if !IsDelegationCall(codexTell) {
		t.Fatal("expected Codex miya_manage(tell_task) to be recognized as delegation call")
	}
	reqID, card, ok := DelegationCall(codexTell)
	if !ok || reqID != "req-codex-1" || card.Title != "Refine fix" || card.Request != "Add regression tests" || card.State != string(dg.Starting) {
		t.Fatalf("unexpected Codex unwrapped delegation card: ok=%v reqID=%q card=%+v", ok, reqID, card)
	}

	claudeTell := model.Message{
		Role:    "tool",
		Kind:    "claudeTool",
		Status:  "completed",
		Content: "mcp__miya__miya_manage\n" + `{"action":"tell_task","args":{"request_id":"req-claude-2","task_id":"task-456","task":"Check edge cases\nmore detail"}}`,
	}
	if !IsDelegationCall(claudeTell) {
		t.Fatal("expected Claude miya_manage(tell_task) to be recognized as delegation call")
	}
	reqID, card, ok = DelegationCall(claudeTell)
	if !ok || reqID != "req-claude-2" || card.Title != "Check edge cases" || card.Request != "Check edge cases\nmore detail" {
		t.Fatalf("unexpected Claude unwrapped delegation card: ok=%v reqID=%q card=%+v", ok, reqID, card)
	}

	// Non-tell_task actions under miya_manage must stay regular activity rows.
	nonDelegation := model.Message{
		Role:   "tool",
		Kind:   "mcpToolCall",
		Status: "completed",
		Item: &model.Activity{
			Server:    "miya",
			Tool:      "miya_manage",
			Arguments: json.RawMessage(`{"action":"cancel_task","args":{"request_id":"req-3","task_id":"task-123"}}`),
		},
	}
	if IsDelegationCall(nonDelegation) {
		t.Fatal("miya_manage(cancel_task) must not be treated as a delegation call")
	}
	if _, _, ok := DelegationCall(nonDelegation); ok {
		t.Fatal("DelegationCall must return false for miya_manage(cancel_task)")
	}
}
