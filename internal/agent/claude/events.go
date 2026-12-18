package claude

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	claude "miya/internal/agent/claude/native"
	"miya/internal/agent/claude/native/transcript"
	claudeprojection "miya/internal/agent/claude/projection"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/chat/subagent"
	dg "miya/internal/delegation"
	"miya/internal/interaction"
	"miya/internal/textutil"
)

func (b Adapter) Handle(id int, f claude.Frame) {
	c := b.host
	if f.ParentToolUseID == "" && (f.Type == "assistant" || f.Type == "stream_event" || f.Type == "control_request") {
		c.ManagedStarted(id)
	}
	if f.Type == "assistant" || f.Type == "user" || f.Type == "system" || f.Type == "result" {
		c.NoteRuntime(c.ThreadWithID(id))
	}
	if f.Type == "system" && f.Subtype == "init" {
		c.NoteModel(f.Model)
		if f.Model != "" {
			c.Update(id, func(t *model.Thread) { t.LaunchModel = f.Model })
		}
	}
	if f.Type == "control_cancel_request" {
		rid, _ := json.Marshal(fmt.Sprintf("claude:%d:%s", id, f.RequestID))
		c.RemoveRequest(rid)
		return
	}

	if f.Type == "control_request" {
		rid, _ := json.Marshal(fmt.Sprintf("claude:%d:%s", id, f.RequestID))
		if f.Request.Subtype != "can_use_tool" {
			if run := c.Run(id); run != nil {
				go run.Reply(f.RequestID, map[string]any{"behavior": "deny", "message": "Unsupported request"})
			}
			return
		}
		// Phones route request cards by the session ID, including requests
		// from conversations in background projects.
		a := interaction.Request{ID: rid, ThreadID: c.ThreadWithID(id).ServerID, ItemID: f.Request.ToolUseID, Method: "claude/permission", Command: f.Request.ToolName, Reason: string(f.Request.Input), Payload: f.Request.Input}
		if f.Request.ToolName == "AskUserQuestion" {
			var input struct {
				Questions []struct {
					Question, Header string
					MultiSelect      bool
					Options          []interaction.Option
				}
			}
			_ = json.Unmarshal(f.Request.Input, &input)
			a.Method = "item/tool/requestUserInput"
			for _, q := range input.Questions {
				question := interaction.Question{ID: q.Question, Header: q.Header, Question: q.Question, Options: q.Options, MultiSelect: q.MultiSelect}
				a.Questions = append(a.Questions, question)
			}
		}
		c.SetApprovals(append(append([]interaction.Request(nil), c.Approvals()...), a))
		return
	}
	// Set only by a successful top-level result. The thread's Status is display
	// text that stays "running" until the process exits for ordinary turns, so
	// it cannot decide whether this turn completed.
	memoryTurnDone := false
	c.Update(id, func(t *model.Thread) {
		defer func() { transcript.ApplyAgentTasks(t, f.AgentTasks) }()
		now := time.Now().UnixMilli()
		t.LastOutputAtMs = now
		if f.BackgroundTasks != nil {
			t.BackgroundTasks = nil
			for _, task := range f.BackgroundTasks {
				if task.Status == "running" || task.Status == "pending" {
					t.BackgroundTasks = append(t.BackgroundTasks, model.BackgroundTask{ID: task.ID, Description: textutil.FirstNonEmpty(task.Description, task.Command, task.ID)})
				}
			}
		}
		if f.SchedulesKnown {
			claude.ApplySchedules(t, f.Schedules)
		}
		if f.Type == "command_lifecycle" && f.CommandState == "started" {
			if !t.Busy {
				msgfmt.ResetTurnOutput(t)
				t.StartedAtMs = now
			}
			t.Busy, t.StopRequested = true, false
			t.CompletedAtMs = 0
			t.Status = "Claude Code is running…"
		}
		if f.SessionID != "" {
			t.ServerID = f.SessionID
			t.Resumed = true
		}
		if f.Type == "system" && strings.HasPrefix(f.Subtype, "task_") {
			transcript.TaskFrame(t, f)
			return
		}
		if f.ParentToolUseID == "" && f.Type == "system" {
			if f.Subtype == "status" && claude.FrameStatusString(f.Status) == "compacting" {
				t.Status = "Compacting conversation…"
				return
			}
			if f.Subtype == "compact_boundary" {
				t.Tokens = 0
				if t.Status == "Compacting conversation…" {
					t.Status = "Claude Code is running…"
				}
				return
			}
		}
		// A sub-agent's own frames are steps of its Task call, not messages
		// of the conversation.
		if f.ParentToolUseID != "" {
			if f.Type == "assistant" {
				transcript.SubAgentStep(t, f.ParentToolUseID, f.Message.Content)
			}
			return
		}
		switch f.Type {
		case "stream_event":
			var e struct {
				Type         string
				Index        int
				Message      claude.Message
				ContentBlock claude.Block `json:"content_block"`
				Delta        struct{ Type, Text, Thinking string }
				Usage        json.RawMessage
			}
			if json.Unmarshal(f.Event, &e) != nil {
				return
			}
			switch e.Type {
			case "message_start":
				t.ClaudeMessageID = e.Message.ID
				claudeprojection.RecordClaudeOutput(t, e.Message.ID, e.Message.Usage)
			case "message_delta":
				claudeprojection.RecordClaudeOutput(t, t.ClaudeMessageID, e.Usage)
			case "content_block_start":
				if e.ContentBlock.Type == "thinking" {
					thinkingKey := fmt.Sprintf("%s:thinking:%d", t.ClaudeMessageID, e.Index)
					c.Upsert(t, model.Message{Role: "activity", Kind: "reasoning", ItemID: thinkingKey, Content: e.ContentBlock.Thinking, Status: "inProgress", SentAtMs: now, StartedAtMs: now})
				}
			case "content_block_delta":
				if e.Delta.Type == "thinking_delta" && e.Delta.Thinking != "" {
					thinkingKey := fmt.Sprintf("%s:thinking:%d", t.ClaudeMessageID, e.Index)
					for i := len(t.Messages) - 1; i >= 0; i-- {
						if t.Messages[i].ItemID == thinkingKey {
							t.Messages[i].Content += e.Delta.Thinking
							return
						}
					}
					c.Upsert(t, model.Message{Role: "activity", Kind: "reasoning", ItemID: thinkingKey, Content: e.Delta.Thinking, Status: "inProgress", SentAtMs: now, StartedAtMs: now})
				} else if e.Delta.Type == "text_delta" {
					key := fmt.Sprintf("%s:%d", t.ClaudeMessageID, e.Index)
					for i := len(t.Messages) - 1; i >= 0; i-- {
						if t.Messages[i].ItemID == key {
							t.Messages[i].Content += e.Delta.Text
							return
						}
					}
					t.Messages = append(t.Messages, model.Message{ID: c.NextID(), Role: "assistant", Kind: "agentMessage", ItemID: key, Content: e.Delta.Text, SentAtMs: now, StartedAtMs: now})
				}
			case "content_block_stop":
				thinkingKey := fmt.Sprintf("%s:thinking:%d", t.ClaudeMessageID, e.Index)
				for i := len(t.Messages) - 1; i >= 0; i-- {
					if t.Messages[i].ItemID == thinkingKey {
						t.Messages[i].Status = "completed"
						t.Messages[i].CompletedAtMs = now
						break
					}
				}
			}
		case "assistant":
			claudeprojection.RecordClaudeOutput(t, f.Message.ID, f.Message.Usage)
			for i, b := range f.Message.Content {
				if b.Type == "thinking" && b.Thinking != "" {
					key := claude.ThinkingKey(t, f.Message.ID, i, b.Thinking)
					c.Upsert(t, model.Message{Role: "activity", Kind: "reasoning", Status: "completed", ItemID: key, Content: b.Thinking, SentAtMs: now, StartedAtMs: now, CompletedAtMs: now})
				}
				if b.Type == "text" {
					key := claude.TextKey(t, f.Message.ID, i, b.Text)
					status := ""
					if f.Error != "" {
						status = "failed"
					}
					c.Upsert(t, model.Message{Role: "assistant", Kind: "agentMessage", Status: status, ItemID: key, Content: b.Text, SentAtMs: now, StartedAtMs: now})
				}
				if b.Type == "tool_use" {
					m := model.Message{Role: "tool", Kind: "claudeTool", ItemID: b.ID, Content: b.Name + "\n" + string(b.Input), Status: "inProgress", Agents: transcript.SubAgents(b.ID, b.Name, b.Input, "inProgress")}
					subagent.Keep(t, &m)
					c.Upsert(t, m)
					if msgfmt.IsClaudeTaskPlanTool(b.Name) {
						msgfmt.SyncClaudeTaskPlans(t.Messages)
					}
				}
			}
		case "user":
			for _, b := range f.Message.Content {
				if b.Type == "tool_result" {
					for i := len(t.Messages) - 1; i >= 0; i-- {
						if t.Messages[i].ItemID == b.ToolUseID {
							t.Messages[i].Status = "completed"
							if b.IsError {
								t.Messages[i].Status = "failed"
							}
							output := transcript.VisibleText(transcript.Blocks(b.Content))
							if shown := transcript.ToolOutput(t.Messages[i], output); shown != "" {
								t.Messages[i].Content += "\n" + textutil.Bounded(shown)
							}
							transcript.FinishSubAgents(&t.Messages[i], output, f.ToolUseResult)
							if msgfmt.IsClaudeTaskPlanMessage(t.Messages[i]) {
								msgfmt.SyncClaudeTaskPlans(t.Messages)
							}
							break
						}
					}
				}
			}
		case "result":
			t.TaskStopping = false
			// Interrupting Claude Code can itself produce an error result (for
			// example an ede_diagnostic with stop_reason=tool_use).
			// finishClaude will finalize it as a requested stop.
			if t.StopRequested {
				return
			}
			hadOutput := claude.TurnHasOutput(t.Messages)
			emptyResult := !f.IsError && !f.KeepingAlive && !hadOutput && strings.TrimSpace(f.Result) == ""
			if f.IsError || emptyResult {
				claude.StopTasks(t, "failed")
			}
			if f.KeepingAlive {
				t.Busy = f.WaitingForAgents
				if f.WaitingForAgents {
					t.CompletedAtMs = 0
					t.Status = "Waiting for subagents to finish…"
				} else {
					t.CompletedAtMs = now
					t.LastActivityAt = max(t.LastActivityAt, t.CompletedAtMs)
					t.Status = ""
				}
			}
			if f.IsError || emptyResult {
				message := strings.Join(f.Errors, "\n")
				if message == "" {
					message = f.Result
				}
				if message == "" {
					message = "Claude Code run failed"
				}
				if emptyResult {
					message = "Claude Code finished the turn without returning a response."
				}
				message = claude.ErrorMessage(message, hadOutput, c.Snapshot().Command != "")
				t.Status = message
				t.Messages = append(t.Messages, model.Message{ID: c.NextID(), Role: "error", Content: message, StartedAtMs: now})
			} else if !hadOutput && strings.TrimSpace(f.Result) != "" {
				// Some CLI transports only provide the final result text.
				t.Messages = append(t.Messages, model.Message{ID: c.NextID(), Role: "assistant", Kind: "agentMessage", Content: f.Result, SentAtMs: now, StartedAtMs: now})
			}
			if f.KeepingAlive && !f.WaitingForAgents {
				claudeprojection.CompleteClaudeTiming(t)
				pid := t.ProfileID
				if pid == "" {
					pid = c.Snapshot().ProfileID
				}
				claude.SaveHistoryFor(pid, *t)
			}
			memoryTurnDone = !f.IsError && !emptyResult && !f.WaitingForAgents
		}
	})
	if memoryTurnDone {
		c.Memories().CompletedTurn(id, f.UUID)
		b.nameAfterTurn(id)
	}
	if f.Type == "result" && f.ParentToolUseID == "" && !f.WaitingForAgents {
		state := dg.Completed
		if c.ThreadWithID(id).StopRequested {
			state = dg.Interrupted
		} else if f.IsError {
			state = dg.Failed
		}
		c.ManagedResult(id, state, f.UUID)
	}
}
