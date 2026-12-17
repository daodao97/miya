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
			run, _, err = b.start(ctx, cwd, t, t.LaunchModel, t.LaunchEffort, nil)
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
				pinative.HideSessionFor(profile, t.ServerID)
				th.ServerID, th.Resumed, th.HistoryLoaded = state.SessionID, true, true
				pinative.SaveRecordFor(profile, *th, state.SessionFile)
			})
		})
	}()
}

type forkClient interface {
	Call(context.Context, map[string]any) (pinative.Event, error)
	State(context.Context) (pinative.State, error)
}

func forkBeforeFailedPrompt(ctx context.Context, run forkClient, m model.Message, session string) (pinative.State, error) {
	entry, err := forkEntry(ctx, run, m, nil)
	if err != nil {
		return pinative.State{}, err
	}
	if entry == "" {
		return pinative.State{}, errors.New(tr("Original message for retry not found"))
	}
	return switchSession(ctx, run, session, entry)
}

// The original session is opened only in a separate, unregistered process.
// If its history no longer matches, switch to a fresh session before sending.
func startEditBranch(ctx context.Context, run forkClient, req *model.SendRequest, state pinative.State, sourceFile string) (pinative.State, error) {
	edit := req.EditBranch
	var entry string
	var err error
	// A custom --continue or --session can resume a conversation even
	// when Miya passed no session file. Never add an edit to that history.
	if sourceFile != "" || state.MessageCount != 0 || state.SessionID == edit.SessionID {
		if sourceFile != "" && state.SessionID == edit.SessionID {
			entry, err = forkEntry(ctx, run, edit.Message, edit)
			if err != nil {
				return pinative.State{}, err
			}
		}
		state, err = switchSession(ctx, run, state.SessionID, entry)
		if err != nil {
			return pinative.State{}, err
		}
	}
	if state.SessionID == "" || state.SessionID == edit.SessionID || state.SessionFile == "" || state.SessionFile == sourceFile ||
		state.IsStreaming || (entry == "" && state.MessageCount != 0) {
		return pinative.State{}, errors.New(tr("Invalid session identity"))
	}
	if entry == "" {
		req.UseBranchHistory()
	}
	return state, nil
}

// Pi lists all branches, omitting image-only messages. Use the ordinal only
// when counts agree and the prompt matches. A retry always targets the tail.
func forkEntry(ctx context.Context, run forkClient, m model.Message, edit *model.EditBranch) (string, error) {
	reply, err := run.Call(ctx, map[string]any{"type": "get_fork_messages"})
	if err != nil {
		return "", err
	}
	var list struct {
		Messages []struct{ EntryID, Text string }
	}
	if err := json.Unmarshal(reply.Data, &list); err != nil {
		return "", err
	}
	index := len(list.Messages) - 1
	if edit != nil {
		if edit.PromptCount != len(list.Messages) {
			return "", nil
		}
		index = edit.PromptIndex
	}
	if index < 0 || index >= len(list.Messages) {
		return "", nil
	}
	entry := list.Messages[index]
	suffix, _, err := pinative.Input("", msgfmt.MessageAttachments(m))
	if err != nil {
		return "", err
	}
	// File references follow the memory/collaboration suffix in Pi input.
	prompt := msgfmt.MessagePrompt(m)
	raw, ok := strings.CutSuffix(entry.Text, suffix)
	if !ok || strings.TrimSpace(memory.StripLegacyContact(memory.StripContext(raw))) != prompt {
		return "", nil
	}
	return entry.EntryID, nil
}

func switchSession(ctx context.Context, run forkClient, session, entry string) (pinative.State, error) {
	var zero pinative.State
	cmd := map[string]any{"type": "new_session"}
	if entry != "" {
		cmd = map[string]any{"type": "fork", "entryId": entry}
	}
	reply, err := run.Call(ctx, cmd)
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
		err = errors.New(tr("Invalid session identity"))
	}
	return state, err
}
