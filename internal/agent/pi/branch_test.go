package pi

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	pinative "miya/internal/agent/pi/native"
	"miya/internal/chat/model"
)

type branchRPC struct {
	calls     []string
	fail      string
	cancelled bool
	next      pinative.State
}

func (r *branchRPC) Call(_ context.Context, cmd map[string]any) (pinative.Event, error) {
	op := cmd["type"].(string)
	r.calls = append(r.calls, op)
	if r.fail == op {
		return pinative.Event{}, errors.New("RPC failed")
	}
	if op == "get_fork_messages" {
		return pinative.Event{Data: json.RawMessage(`{"messages":[
			{"entryId":"first","text":"same"},
			{"entryId":"second","text":"same\n\n<miya-turn-note>\nnote\n</miya-turn-note>\n\nAttached files:\n- /tmp/report.txt"},
			{"entryId":"last","text":"same"}]}`)}, nil
	}
	if op == "fork" && cmd["entryId"] != "second" {
		return pinative.Event{}, errors.New("wrong fork point")
	}
	result, _ := json.Marshal(map[string]bool{"cancelled": r.cancelled})
	return pinative.Event{Data: result}, nil
}

func (r *branchRPC) State(context.Context) (pinative.State, error) { return r.next, nil }

func TestEditBranchRejectsImplicitResume(t *testing.T) {
	for _, initial := range []pinative.State{
		{SessionID: "source", SessionFile: "source.jsonl"},
		{SessionID: "other", SessionFile: "other.jsonl", MessageCount: 1},
	} {
		req := model.SendRequest{EditBranch: &model.EditBranch{SessionID: "source", HistoryNote: "history"}}
		rpc := branchRPC{next: pinative.State{SessionID: "fresh", SessionFile: "fresh.jsonl"}}
		got, err := startEditBranch(t.Context(), &rpc, &req, initial, "")
		if err != nil || got != rpc.next || !slices.Equal(rpc.calls, []string{"new_session"}) || req.TurnNote != "history" {
			t.Fatalf("initial %+v, calls %v, state %+v, err %v", initial, rpc.calls, got, err)
		}
	}
}

func TestEditBranchUsesFreshSessionOnlyForMissingAnchor(t *testing.T) {
	source := pinative.State{SessionID: "old", SessionFile: "old.jsonl"}
	next := pinative.State{SessionID: "new", SessionFile: "new.jsonl"}
	fork := []string{"get_fork_messages", "fork"}
	fresh := []string{"get_fork_messages", "new_session"}
	for _, tc := range []struct {
		name  string
		count int
		text  string
		rpc   branchRPC
		want  []string
		ok    bool
	}{
		{"attached", 3, "same", branchRPC{next: next}, fork, true},
		{"changed", 3, "other", branchRPC{next: next}, fresh, true},
		{"ambiguous", 2, "same", branchRPC{next: next}, fresh, true},
		{"list-error", 3, "same", branchRPC{fail: "get_fork_messages"}, fork[:1], false},
		{"fork-error", 3, "same", branchRPC{fail: "fork"}, fork, false},
		{"cancelled", 3, "same", branchRPC{cancelled: true}, fork, false},
		{"cancelled-fresh", 2, "same", branchRPC{cancelled: true}, fresh, false},
		{"same-id", 3, "same", branchRPC{next: source}, fork, false},
		{"same-file", 2, "same", branchRPC{next: pinative.State{SessionID: "new", SessionFile: "old.jsonl"}}, fresh, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := model.SendRequest{Text: "edited", TurnNote: "current", EditBranch: &model.EditBranch{
				Message:     model.Message{Role: "user", Content: tc.text + "\n📎 report.txt", Attachments: []string{"/tmp/report.txt"}},
				PromptIndex: 1, PromptCount: tc.count, SessionID: "old", HistoryNote: "history",
			}}
			state, err := startEditBranch(t.Context(), &tc.rpc, &req, source, source.SessionFile)
			if !slices.Equal(tc.rpc.calls, tc.want) || (err == nil) != tc.ok {
				t.Fatalf("calls %v, state %+v, err %v", tc.rpc.calls, state, err)
			}
			if !tc.ok {
				return
			}
			note := "current"
			if slices.Equal(tc.want, fresh) {
				note = "history\n\ncurrent"
			}
			if state != next || req.TurnNote != note || req.Text != "edited" {
				t.Fatalf("session %+v, prompt %q, note %q", state, req.Text, req.TurnNote)
			}
		})
	}
}
