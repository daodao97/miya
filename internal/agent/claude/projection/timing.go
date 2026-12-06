package projection

import (
	"encoding/json"
	"maps"

	"miya/internal/chat/model"
)

func CompleteClaudeTiming(t *model.Thread) {
	for i := len(t.Messages) - 1; i >= 0; i-- {
		m := &t.Messages[i]
		if m.Role == "user" {
			break
		}
		// Claude Code resumes a response when background work reports back,
		// with no new request. Each segment restarts the thread's clock; keep
		// the earlier segments' start so the response reports its whole time.
		if t.StartedAtMs > 0 && (m.StartedAtMs == 0 || t.StartedAtMs < m.StartedAtMs) {
			m.StartedAtMs = t.StartedAtMs
		}
		m.CompletedAtMs = t.CompletedAtMs
	}
}

// Keep a turn's output separate from context/input tokens and the totals of
// earlier turns. Only the reported count travels to windows and phones.

func RecordClaudeOutput(t *model.Thread, messageID string, raw json.RawMessage) {
	if !t.Busy || messageID == "" {
		return
	}
	var usage struct {
		InputTokens              *int `json:"input_tokens"`
		CacheCreationInputTokens *int `json:"cache_creation_input_tokens"`
		CacheReadInputTokens     *int `json:"cache_read_input_tokens"`
		OutputTokens             *int `json:"output_tokens"`
	}
	if json.Unmarshal(raw, &usage) != nil {
		return
	}
	contextTokens := 0
	if usage.InputTokens != nil && *usage.InputTokens > 0 {
		contextTokens += *usage.InputTokens
	}
	if usage.CacheCreationInputTokens != nil && *usage.CacheCreationInputTokens > 0 {
		contextTokens += *usage.CacheCreationInputTokens
	}
	if usage.CacheReadInputTokens != nil && *usage.CacheReadInputTokens > 0 {
		contextTokens += *usage.CacheReadInputTokens
	}
	if contextTokens > 0 {
		t.Tokens = contextTokens
	}
	if usage.OutputTokens == nil || *usage.OutputTokens < 0 {
		return
	}
	// Claude reports cumulative usage for each message, sometimes more than
	// once. Reconcile by message ID rather than adding duplicate reports.
	if prev, ok := t.ClaudeOutputTokens[messageID]; ok && *usage.OutputTokens <= prev && t.TurnOutputTokens != nil {
		return
	}
	counts := maps.Clone(t.ClaudeOutputTokens)
	if counts == nil {
		counts = make(map[string]int)
	}
	counts[messageID] = max(counts[messageID], *usage.OutputTokens)
	t.ClaudeOutputTokens = counts
	total := 0
	for _, count := range counts {
		total += count
	}
	t.TurnOutputTokens = new(total)
}
