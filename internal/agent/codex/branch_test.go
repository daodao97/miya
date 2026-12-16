package codex

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"

	native "miya/internal/agent/codex/native"
	"miya/internal/chat/model"
)

type branchRPC struct {
	t           *testing.T
	calls       []string
	fork, fresh native.Thread
	forkErr     error
}

func (c *branchRPC) Call(_ context.Context, method string, params, result any) error {
	c.calls = append(c.calls, method)
	want := map[string]any{"cwd": "/repo", "sandbox": "read-only"}
	r := result.(*native.ThreadResponse)
	switch method {
	case "thread/fork":
		want["threadId"], want["beforeTurnId"] = "source", "selected"
		want["deferGoalContinuation"] = true
		r.Thread = c.fork
	case "thread/start":
		r.Thread = c.fresh
	default:
		c.t.Fatalf("unexpected method: %s", method)
	}
	if !maps.Equal(params.(map[string]any), want) {
		c.t.Fatalf("%s params = %v, want %v", method, params, want)
	}
	if method == "thread/fork" {
		return c.forkErr
	}
	return nil
}

func TestStartThreadFromBranch(t *testing.T) {
	history := []model.Message{
		{Role: "user", TurnID: "one"}, {Role: "assistant", TurnID: "one"},
		{Role: "user", TurnID: "two"}, {Role: "user", TurnID: "two"},
	}
	one, two := native.Turn{ID: "one"}, native.Turn{ID: "two"}
	valid := native.Thread{ID: "branch", Turns: []native.Turn{one, two}}
	fresh := native.Thread{ID: "fresh"}
	fallback := []string{"thread/fork", "thread/start"}
	start := []string{"thread/start"}
	for _, tc := range []struct {
		name        string
		index       int
		target      string
		fork, fresh native.Thread
		forkErr     error
		calls       []string
		wantID      string
	}{
		{"exact", 3, "selected", valid, fresh, nil, []string{"thread/fork"}, "branch"},
		{"unsupported", 3, "selected", valid, fresh, errors.New("unsupported"), fallback, "fresh"},
		{"full history", 3, "selected", native.Thread{ID: "other", Turns: []native.Turn{one, two, {ID: "selected"}}}, fresh, nil, fallback, "fresh"},
		{"wrong order", 3, "selected", native.Thread{ID: "other", Turns: []native.Turn{two, one}}, fresh, nil, fallback, "fresh"},
		{"missing turns", 3, "selected", native.Thread{ID: "other"}, fresh, nil, fallback, "fresh"},
		{"same ID", 3, "selected", native.Thread{ID: "source", Turns: valid.Turns}, fresh, nil, fallback, "fresh"},
		{"in progress", 3, "selected", native.Thread{ID: "other", Turns: []native.Turn{one, {ID: "two", Status: "inProgress"}}}, fresh, nil, fallback, "fresh"},
		{"mixed history", 0, "selected", valid, fresh, nil, start, "fresh"},
		{"missing turn ID", 3, "", valid, fresh, nil, start, "fresh"},
		{"steer", 3, "two", valid, fresh, nil, start, "fresh"},
		{"invalid session", 0, "selected", valid, native.Thread{ID: "source"}, nil, start, ""},
		{"not fresh", 0, "selected", valid, valid, nil, start, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &branchRPC{t: t, fork: tc.fork, fresh: tc.fresh, forkErr: tc.forkErr}
			req := model.SendRequest{Text: "edited", TurnNote: "local", EditBranch: &model.EditBranch{
				SessionID: "source", Message: model.Message{Role: "user", TurnID: tc.target},
				PromptIndex: tc.index, HistoryNote: "prefix",
			}}
			r, err := startThread(t.Context(), c, map[string]any{"cwd": "/repo", "sandbox": "read-only"}, history, &req)
			if !slices.Equal(tc.calls, c.calls) || r.Thread.ID != tc.wantID || (err != nil) != (tc.wantID == "") {
				t.Fatalf("calls %v, session %q, err %v", c.calls, r.Thread.ID, err)
			}
			want := "local"
			if tc.wantID == "fresh" {
				want = "prefix\n\nlocal"
			}
			if err == nil && (req.Text != "edited" || req.TurnNote != want) {
				t.Fatalf("text %q, note %q", req.Text, req.TurnNote)
			}
		})
	}
}

func TestStartThreadWithoutPriorMessages(t *testing.T) {
	for _, edit := range []*model.EditBranch{nil, {SessionID: "source", Message: model.Message{TurnID: "first"}}} {
		c := &branchRPC{t: t, fresh: native.Thread{ID: "fresh"}}
		req := model.SendRequest{EditBranch: edit, Text: "first", TurnNote: "local"}
		r, err := startThread(t.Context(), c, map[string]any{"cwd": "/repo", "sandbox": "read-only"}, nil, &req)
		if err != nil || r.Thread.ID != "fresh" || !slices.Equal(c.calls, []string{"thread/start"}) || req.TurnNote != "local" {
			t.Fatalf("calls %v, session %q, note %q, err %v", c.calls, r.Thread.ID, req.TurnNote, err)
		}
	}
}
