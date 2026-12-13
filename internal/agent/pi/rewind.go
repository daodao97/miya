package pi

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	pinative "miya/internal/agent/pi/native"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/memory"
)

// Only replace a failed tail. Earlier prompts and turns with visible work
// must not be replayed by the error card's retry action.
func (b Adapter) CanRewind(t model.Thread, m model.Message) bool {
	if m.Role != "user" || t.ServerID == "" || t.TaskPending || len(t.Messages) < 2 {
		return false
	}
	for i := len(t.Messages) - 2; i >= 0; i-- {
		if t.Messages[i].Role == "user" {
			return t.Messages[i].ID == m.ID && msgfmt.RetryableError(t, t.Messages[len(t.Messages)-1]) &&
				!msgfmt.FailedAfterOutput(t, i) && b.Ready()
		}
	}
	return false
}

// Pi retains failed prompts in its RPC process. Fork before the prompt,
// rather than trimming only Miya's copy and sending both versions to Pi.
func (b Adapter) Rewind(t model.Thread, m model.Message, text string) {
	c := b.host
	run, cwd := c.Run(t.ID), c.ThreadWorkspace(t.ID)
	profile := firstOf(t.ProfileID, c.Snapshot().ProfileID)
	last := t.Messages[len(t.Messages)-1].ID
	go func() {
		ctx, cancel := context.WithTimeout(c.Context(), 30*time.Second)
		defer cancel()
		var err error
		if run == nil {
			run, _, err = b.start(ctx, t.ID, cwd, t, t.LaunchModel, t.LaunchEffort, true)
		}
		var state pinative.State
		if err == nil {
			state, err = forkBeforeFailedPrompt(ctx, run, m, t.ServerID)
		}
		c.Dispatch(func() {
			cur := c.ThreadWithID(t.ID)
			if c.Run(t.ID) != run || !cur.Busy || cur.ServerID != t.ServerID {
				return
			}
			if cur.StopRequested || len(cur.Messages) == 0 || cur.Messages[len(cur.Messages)-1].ID != last {
				err = context.Canceled
			}
			if err != nil {
				// A timeout after fork can leave the live process on the
				// new branch. Resume the saved original on the next send.
				b.stopProcess(cur)
			}
			c.FinishRewind(t.ID, m.ID, text, err, func(th *model.Thread) {
				th.ServerID, th.Resumed, th.HistoryLoaded = state.SessionID, true, true
				pinative.SaveRecordFor(profile, *th, state.SessionFile)
			})
		})
	}()
}

func forkBeforeFailedPrompt(ctx context.Context, run *pinative.Client, m model.Message, session string) (pinative.State, error) {
	var zero pinative.State
	missing := errors.New(tr("Original message for retry not found"))
	reply, err := run.Call(ctx, map[string]any{"type": "get_fork_messages"})
	if err != nil {
		return zero, err
	}
	var list struct {
		Messages []struct{ EntryID, Text string }
	}
	if json.Unmarshal(reply.Data, &list) != nil || len(list.Messages) == 0 {
		return zero, missing
	}
	// Never search older entries for a matching string: prompts can repeat.
	last := list.Messages[len(list.Messages)-1]
	suffix, _, err := pinative.Input("", msgfmt.MessageAttachments(m))
	if err != nil {
		return zero, err
	}
	// File references follow the memory/collaboration suffix in Pi input.
	prompt := msgfmt.MessagePrompt(m)
	raw, ok := strings.CutSuffix(last.Text, suffix)
	if last.EntryID == "" || !ok || strings.TrimSpace(memory.StripLegacyContact(memory.StripContext(raw))) != prompt {
		return zero, missing
	}
	reply, err = run.Call(ctx, map[string]any{"type": "fork", "entryId": last.EntryID})
	if err != nil {
		return zero, err
	}
	var result struct{ Cancelled bool }
	if err := json.Unmarshal(reply.Data, &result); err != nil {
		return zero, err
	}
	if result.Cancelled {
		return zero, context.Canceled
	}
	state, err := run.State(ctx)
	if err == nil && (state.SessionID == "" || state.SessionID == session || state.SessionFile == "") {
		err = missing
	}
	return state, err
}
