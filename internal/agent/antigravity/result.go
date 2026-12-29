package antigravity

import (
	"errors"
	"strings"
	"time"

	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	dg "miya/internal/delegation"
)

// A session/prompt reply and its final session/update can cross. Keep only
// the original ACP peer alive during a bounded drain. It cannot accept new
// input, start tools or resume an earlier prompt during this interval.
func (r *Run) collectingReply() bool {
	return r.finalChunks != nil && !r.streaming && r.pending == 0 && !r.stopping &&
		r.result.err == nil && r.result.reason == "end_turn"
}

const waitForReply = 1500 * time.Millisecond

func (r *Run) noteReply() {
	if !r.collectingReply() {
		return
	}
	delay := waitForReply
	if strings.HasPrefix(r.projection.openKey, "agent_message_chunk:") {
		delay = 350 * time.Millisecond
	}
	// The executor is the sole producer. Coalesce a burst into its most
	// recent state without making the executor wait for the worker.
	select {
	case <-r.finalChunks:
	default:
	}
	r.finalChunks <- delay
}

func (r *Run) drainReply() error {
	if r.finalChunks == nil || r.result.reason != "end_turn" || r.result.err != nil {
		return nil
	}
	// The worker only reads immutable fields and channels. The workspace
	// executor remains the sole owner of the projection and run flags.
	idle := time.NewTimer(waitForReply)
	defer idle.Stop()
	limit := time.NewTimer(4 * time.Second)
	defer limit.Stop()
	for {
		select {
		case <-r.ctx.Done():
			return r.ctx.Err()
		case <-limit.C:
			// A reply that is still streaming is not a final report.
			return errors.New(tr("Antigravity did not finish returning its reply. Check the execution chat before continuing."))
		case <-idle.C:
			return nil
		case delay := <-r.finalChunks:
			idle.Reset(delay)
		}
	}
}

// Some peers support stable message IDs for forking within a session.
// A late replay of a known item from session/resume is history, even if
// the peer emits it after the next prompt has already been written.
func (r *Run) rememberHistory(messages []model.Message) {
	if r.finalChunks == nil || r.projection.sessionID == "" {
		return
	}
	for _, m := range messages {
		if m.Role == "assistant" && m.TurnID != "" {
			id, ok := strings.CutPrefix(m.ItemID, chunkPrefix(r.sessionID, m.TurnID, m.Role))
			if ok && id != "" {
				if r.pastReplies == nil {
					r.pastReplies = make(map[string]bool)
				}
				r.pastReplies[id] = true
			}
		}
	}
}

// ACP has no turn/result id. Use the last open assistant block of this
// particular prompt. A plan preceding a tool, an earlier tell_task, and
// partial output from interrupted turns are never a fixed result.
func (r *Run) taskOutcome(t model.Thread, id string, state dg.State, status string, unanswered bool) (dg.State, dg.Result) {
	start := min(r.firstMessage, len(t.Messages))
	result := dg.Result{Artifacts: msgfmt.ChangedFiles(t.Messages[start:])}
	switch {
	case state == dg.Interrupted:
		result.Error = tr("Antigravity was interrupted. No final reply was saved.")
	case state == dg.Failed:
		result.Error = status
	case unanswered:
		state = dg.Failed
		result.Error = tr("Antigravity ended before confirmation. Open the execution chat to check the request.")
	default:
		p := &r.projection
		sameTurn := t.ExecutionID == id && t.TurnID == r.epoch && t.ServerID == r.sessionID
		if sameTurn && strings.HasPrefix(p.openKey, "agent_message_chunk:") && p.openIndex >= start && p.openIndex < len(t.Messages) {
			m := t.Messages[p.openIndex]
			if m.ExecutionID == id && m.TurnID == r.epoch && m.Role == "assistant" {
				result.Text = strings.TrimSpace(m.Content)
			}
		}
		if result.Text == "" {
			state = dg.Failed
			result.Error = tr("Antigravity ended without a final reply. Open the execution chat to check what happened.")
			for _, m := range t.Messages[start:] {
				if m.ExecutionID == id && m.TurnID == r.epoch && m.Role == "activity" && m.Kind == "tool" && m.Status == "failed" {
					result.Error = tr("A tool failed and Antigravity returned no final reply. Check the execution chat for details.")
					break
				}
			}
		}
	}
	return state, result
}
