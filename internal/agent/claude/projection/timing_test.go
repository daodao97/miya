package projection

import (
	"encoding/json"
	"testing"

	"miya/internal/chat/model"
)

func TestRecordClaudeOutputTracksContextAndOutputTokens(t *testing.T) {
	th := &model.Thread{Busy: true}
	raw := json.RawMessage(`{"input_tokens":1200,"cache_creation_input_tokens":18000,"cache_read_input_tokens":190000,"output_tokens":450}`)
	RecordClaudeOutput(th, "msg-1", raw)
	if th.Tokens != 209200 {
		t.Fatalf("Tokens = %d, want 209200", th.Tokens)
	}
	if th.TurnOutputTokens == nil || *th.TurnOutputTokens != 450 {
		t.Fatalf("TurnOutputTokens = %v, want 450", th.TurnOutputTokens)
	}
}
