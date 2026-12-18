package codex

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"

	codex "miya/internal/agent/codex/native"
	codexprojection "miya/internal/agent/codex/projection"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/textutil"
)

var retryDelayPattern = regexp.MustCompile(`(?i)\b(?:in|after|wait(?:ing)?(?:\s+for)?)\s+(\d+(?:\.\d+)?)\s*(ms|milliseconds?|s|sec|secs|seconds?|m|min|mins|minutes?)\b`)

func parseRetryDelay(text string) time.Duration {
	m := retryDelayPattern.FindStringSubmatch(text)
	if len(m) < 3 {
		return 0
	}
	val, err := strconv.ParseFloat(m[1], 64)
	if err != nil || val <= 0 {
		return 0
	}
	unit := strings.ToLower(m[2])
	switch {
	case strings.HasPrefix(unit, "ms"), strings.HasPrefix(unit, "millisecond"):
		return time.Duration(val * float64(time.Millisecond))
	case strings.HasPrefix(unit, "m"):
		return time.Duration(val * float64(time.Minute))
	default:
		return time.Duration(val * float64(time.Second))
	}
}

func clearReconnect(t *model.Thread) {
	t.ReconnectSinceMs = 0
	t.ReconnectNextAtMs = 0
}

func (b Adapter) Handle(f codex.Frame) {
	c := b.host
	if len(f.ID) > 0 {
		b.HandleRequest(f)
		return
	}
	if f.Method == "account/updated" || f.Method == "account/rateLimits/updated" {
		c.AccountUpdated(f)
		return
	}
	var e codex.Event
	if json.Unmarshal(f.Params, &e) != nil {
		return
	}
	if f.Method == "serverRequest/resolved" {
		c.RemoveRequest(e.RequestID)
		return
	}

	target := c.FindThread(e.ThreadID)
	if target.ID == 0 {
		return
	}
	if e.Item.Type == "commandExecution" || e.Item.Type == "dynamicToolCall" || e.Item.Type == "mcpToolCall" || f.Method == "turn/started" || f.Method == "item/commandExecution/outputDelta" || f.Method == "item/commandExecution/terminalInteraction" || f.Method == "turn/completed" {
		c.NoteRuntime(target)
	}
	if f.Method == "item/completed" && e.Item.Type == "agentMessage" && e.Item.Delivery == "async" && len(e.Item.Questions) > 0 {
		b.askAsync(target, e)
	}
	completedMemory := false
	c.Update(target.ID, func(t *model.Thread) {
		// Only fresh model output proves an upstream reconnection succeeded.
		// Commands may still produce output while the model stream retries.
		if t.Busy && strings.HasPrefix(t.Status, "Retrying: ") && (e.TurnID == "" || e.TurnID == t.TurnID) {
			switch f.Method {
			case "item/agentMessage/delta", "item/plan/delta", "item/reasoning/summaryTextDelta", "item/reasoning/summaryPartAdded":
				t.Status = "Working…"
				clearReconnect(t)
			case "item/started", "item/completed":
				switch e.Item.Type {
				case "agentMessage", "reasoning", "plan":
					t.Status = "Working…"
					clearReconnect(t)
				}
			}
		}
		switch f.Method {
		case "thread/goal/updated":
			t.GoalRevision++
			codexprojection.ApplyGoal(t, e.Goal)
		case "thread/goal/cleared":
			t.GoalRevision++
			codexprojection.ApplyGoal(t, nil)
		case "thread/closed":
			b.expireAsync(e.ThreadID, "")
			model.ResetConnectionSession(t)
			t.Status = ""
			clearReconnect(t)
		case "thread/name/updated", "thread/updated":
			if strings.TrimSpace(e.Name) != "" {
				t.Title = strings.TrimSpace(e.Name)
			}
		case "turn/started":
			b.expireAsync(e.ThreadID, e.Turn.ID)
			if t.TurnID != e.Turn.ID {
				msgfmt.ResetTurnOutput(t)
			}
			now := time.Now().UnixMilli()
			if !t.Busy || t.LastActivityAt == 0 {
				t.LastActivityAt = now
			}
			t.TurnID = e.Turn.ID
			t.Busy = true
			t.Status = "Working…"
			clearReconnect(t)
			t.StartedAtMs = now
			if start, _ := codexprojection.CodexTurnTimes(e.Turn); start > 0 {
				t.StartedAtMs = start
			}
			t.CompletedAtMs = 0
		case "item/agentMessage/delta", "item/plan/delta", "item/reasoning/summaryTextDelta", "item/reasoning/summaryPartAdded", "item/commandExecution/outputDelta", "item/fileChange/outputDelta":
			role, kind := "assistant", "agentMessage"
			switch f.Method {
			case "item/plan/delta":
				role, kind = "activity", "plan"
			case "item/reasoning/summaryTextDelta", "item/reasoning/summaryPartAdded":
				role, kind = "activity", "reasoning"
			case "item/commandExecution/outputDelta":
				role, kind = "tool", "commandExecution"
			case "item/fileChange/outputDelta":
				role, kind = "tool", "fileChange"
			}
			if f.Method == "item/reasoning/summaryPartAdded" {
				e.Delta = "\n"
			}

			for i := len(t.Messages) - 1; i >= 0; i-- {
				if t.Messages[i].ItemID == e.ItemID && t.Messages[i].TurnID == e.TurnID {
					if kind == "reasoning" {
						t.Messages[i].Content = msgfmt.ReasoningContent(t.Messages[i].Content)
					}
					t.Messages[i].Content += e.Delta
					if role == "tool" {
						t.Messages[i].Content = textutil.Bounded(t.Messages[i].Content)
					}
					return
				}
			}
			now := time.Now().UnixMilli()
			t.Messages = append(t.Messages, model.Message{ID: c.NextID(), Role: role, Kind: kind, Status: "inProgress", Content: e.Delta, ItemID: e.ItemID, TurnID: e.TurnID, SentAtMs: now, StartedAtMs: now})
		case "item/started", "item/completed":
			if f.Method == "item/completed" && strings.EqualFold(e.Item.Type, "contextCompaction") {
				t.MemoryEpoch++
			}
			if e.Item.Type == "userMessage" {
				for i := len(t.Messages) - 1; i >= 0; i-- {
					// The server sends started and completed as separate events.
					// Reconcile both with the optimistic composer message; otherwise
					// every normal send is rendered twice as a user bubble.
					if t.Messages[i].ItemID == "pending-user" || t.Messages[i].ItemID == e.Item.ID {
						t.Messages[i].ItemID = e.Item.ID
						t.Messages[i].TurnID = e.TurnID
						return
					}
				}
			}
			m, ok := codexprojection.ItemMessage(e.Item)
			if !ok {
				return
			}
			if m.Status == "" {
				if f.Method == "item/completed" {
					m.Status = "completed"
				} else {
					m.Status = "inProgress"
				}
			}
			m.ItemID = e.Item.ID
			m.TurnID = e.TurnID
			now := time.Now().UnixMilli()
			if m.SentAtMs == 0 {
				m.SentAtMs = now
			}
			if m.StartedAtMs == 0 {
				m.StartedAtMs = now
			}
			for i := len(t.Messages) - 1; i >= 0; i-- {
				if t.Messages[i].ItemID == m.ItemID && t.Messages[i].TurnID == m.TurnID {
					if f.Method == "item/completed" || t.Messages[i].Content == "" {
						// Completion may omit a summary that already arrived in deltas.
						if strings.EqualFold(m.Kind, "reasoning") && strings.TrimSpace(m.Content) == "" {
							m.Content = msgfmt.ReasoningContent(t.Messages[i].Content)
						}
						m.ID = t.Messages[i].ID
						t.Messages[i] = m
					}
					return
				}
			}
			m.ID = c.NextID()
			t.Messages = append(t.Messages, m)
		case "turn/plan/updated":
			content := e.Explanation
			for _, step := range e.Plan {
				content += "\n" + step.Status + " · " + step.Step
			}
			c.Upsert(t, model.Message{Role: "activity", Kind: "plan", Plan: codexprojection.Plan(e.Plan), Content: strings.TrimSpace(content), ItemID: "turn-plan", TurnID: e.TurnID})
		case "turn/diff/updated":
			stats := model.CountDiffLines(e.Diff)
			c.Upsert(t, model.Message{Role: "tool", Kind: "diff", Content: textutil.Bounded(e.Diff), DiffStats: &stats, ItemID: "turn-diff", TurnID: e.TurnID})
		case "thread/tokenUsage/updated":
			if e.TokenUsage != nil {
				if e.TurnID == "" || e.TurnID == t.TurnID {
					codexprojection.RecordCodexOutput(t, e.TokenUsage)
				}
				t.Usage = e.TokenUsage
				t.Tokens = e.TokenUsage.Last.TotalTokens
			}
		case "turn/completed":
			if t.TurnID != "" && t.TurnID != e.Turn.ID {
				return
			}
			completedMemory = e.Turn.Status == "completed" && !t.StopRequested && e.Turn.Error == nil
			t.CompletedAtMs = time.Now().UnixMilli()
			start, end := codexprojection.CodexTurnTimes(e.Turn)
			if start > 0 {
				t.StartedAtMs = start
			}
			if end > 0 {
				t.CompletedAtMs = end
			}
			t.LastActivityAt = max(t.LastActivityAt, t.CompletedAtMs)
			for i := range t.Messages {
				m := &t.Messages[i]
				if m.TurnID == e.Turn.ID && m.Status == "inProgress" {
					m.Status = e.Turn.Status
				}
				if m.TurnID == e.Turn.ID {
					if t.StartedAtMs > 0 {
						m.StartedAtMs = t.StartedAtMs
					}
					m.CompletedAtMs = t.CompletedAtMs
				}
			}
			t.Busy = false
			t.TurnID = ""
			clearReconnect(t)
			// Completion must preserve a user's queue pause. A new send or an
			// explicit ResumeQueue clears it; otherwise the update drains queued
			// messages immediately after an interrupted turn.
			t.Status = ""
			if e.Turn.Status == "interrupted" {
				t.Status = model.StatusStopped
			}
			if e.Turn.Status == "failed" {
				t.Status = "Turn failed"
				// A terminal error can precede completion, whose payload may
				// omit it. Keep that specific error rather than losing its detail.
				for _, m := range t.Messages {
					if m.ItemID == "turn-error" && m.TurnID == e.Turn.ID {
						t.Status = m.Content
						break
					}
				}
			}
			if e.Turn.Error != nil {
				text := e.Turn.Error.Text()
				t.Status = text
				c.Upsert(t, model.Message{Role: "error", Kind: "error", Content: text, TurnID: e.Turn.ID, ItemID: "turn-error", Status: "failed"})
			} else if e.Turn.Status == "failed" {
				c.Upsert(t, model.Message{Role: "error", Kind: "error", Content: t.Status, TurnID: e.Turn.ID, ItemID: "turn-error", Status: "failed"})
			}
			b.clearApprovals(e.ThreadID, e.Turn.ID, completedMemory)
		case "error":
			if e.TurnID != "" && t.TurnID != "" && e.TurnID != t.TurnID {
				return
			}
			if e.Error != nil {
				text := e.Error.Text()
				t.Status = text
				if e.WillRetry {
					now := time.Now().UnixMilli()
					t.Status = "Retrying: " + text
					t.ReconnectSinceMs = now
					if delay := parseRetryDelay(text); delay > 0 {
						t.ReconnectNextAtMs = now + delay.Milliseconds()
					} else {
						t.ReconnectNextAtMs = 0
					}
				} else {
					clearReconnect(t)
					turnID := e.TurnID
					if turnID == "" {
						turnID = t.TurnID
					}
					c.Upsert(t, model.Message{Role: "error", Kind: "error", Content: text, TurnID: turnID, ItemID: "turn-error", Status: "failed"})
				}
			}
		}
	})
	if completedMemory {
		c.Memories().CompletedTurn(target.ID, e.Turn.ID)
	}
	c.ManagedCodexOutput(target, f.Method, e)
}

func (b Adapter) clearApprovals(thread, turn string, keepAsync bool) {
	c := b.host
	out := []codex.Approval{}
	for _, a := range c.Approvals() {
		if a.ThreadID != thread || a.TurnID != turn || (a.Async && keepAsync) {
			out = append(out, a)
		}
	}
	c.SetApprovals(out)
}
