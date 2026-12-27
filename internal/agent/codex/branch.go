package codex

import (
	"context"
	"errors"
	"maps"
	"slices"

	native "miya/internal/agent/codex/native"
	"miya/internal/chat/model"
)

type threadClient interface {
	Call(context.Context, string, any, any) error
}

// A steer shares a turn with the prompt before it. Codex cannot cut between
// those two messages, so only fork at a known boundary between whole turns.
func branchTurns(messages []model.Message, edit *model.EditBranch) []string {
	if edit.SessionID == "" || edit.PromptIndex <= 0 || edit.Message.TurnID == "" {
		return nil
	}
	var turns []string
	prompts := 0
	for _, m := range messages {
		if m.Role != "user" {
			continue
		}
		if m.TurnID == "" || m.TurnID == edit.Message.TurnID {
			return nil
		}
		prompts++
		if len(turns) == 0 || turns[len(turns)-1] != m.TurnID {
			turns = append(turns, m.TurnID)
		}
	}
	if prompts != edit.PromptIndex {
		return nil
	}
	return turns
}

func startThread(ctx context.Context, client threadClient, params map[string]any, messages []model.Message, req *model.SendRequest) (native.ThreadResponse, error) {
	edit := req.EditBranch
	if edit != nil {
		if want := branchTurns(messages, edit); len(want) > 0 {
			fork := maps.Clone(params)
			fork["threadId"], fork["beforeTurnId"] = edit.SessionID, edit.Message.TurnID
			fork["deferGoalContinuation"] = true
			var r native.ThreadResponse
			err := client.Call(ctx, "thread/fork", fork, &r)
			// Older servers may ignore beforeTurnId and return the entire
			// source. Never send to an unverified fork or revert the source.
			if err == nil && r.Thread.ID != "" && r.Thread.ID != edit.SessionID &&
				slices.EqualFunc(want, r.Thread.Turns, func(id string, turn native.Turn) bool {
					return turn.ID == id && turn.Status != "inProgress"
				}) {
				return r, nil
			}
		}
		req.UseBranchHistory()
	}
	var r native.ThreadResponse
	err := client.Call(ctx, "thread/start", params, &r)
	if err == nil && edit != nil && (r.Thread.ID == "" || r.Thread.ID == edit.SessionID || len(r.Thread.Turns) != 0) {
		return native.ThreadResponse{}, errors.New(tr("Invalid session identity"))
	}
	return r, err
}
