package antigravity

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"

	"miya/internal/agent/antigravity/native"
	"miya/internal/chat/model"
)

func TestSteerRejectedClassification(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "agy waiting for permission or question answer",
			err: &native.RPCError{
				Code:    -32603,
				Message: "Can't add this prompt to session 1a718088-07d8-4dd2-8fb9-53f2d78704c0: the running prompt is waiting for a permission or question answer; answer it or send session/cancel, then send this prompt again",
			},
			want: true,
		},
		{
			name: "agy cannot add prompt phrasing",
			err:  &native.RPCError{Code: -32603, Message: "Cannot add this prompt right now"},
			want: true,
		},
		{
			name: "invalid request",
			err:  &native.RPCError{Code: -32600, Message: "invalid request"},
			want: true,
		},
		{
			name: "method not found",
			err:  &native.RPCError{Code: -32601, Message: "not supported"},
			want: true,
		},
		{
			name: "invalid params",
			err:  &native.RPCError{Code: -32602, Message: "invalid params"},
			want: true,
		},
		{
			name: "session not found",
			err:  &native.RPCError{Code: -32002, Message: "session missing"},
			want: true,
		},
		{
			name: "unrelated internal error must not retry",
			err:  &native.RPCError{Code: -32603, Message: "upstream model stream crashed"},
			want: false,
		},
		{
			name: "transport EOF must not retry",
			err:  io.EOF,
			want: false,
		},
		{
			name: "generic error must not retry",
			err:  errors.New("boom"),
			want: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := steerRejected(tc.err); got != tc.want {
				t.Fatalf("steerRejected(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestSteerReturnsFalseWhileApprovalOrQuestionPending(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	written := make(chan struct{})
	close(written)
	host := &activityTestHost{
		thread: model.Thread{ID: 1, ServerID: "sess-1", Busy: true},
	}
	run := &Run{
		ctx:           ctx,
		cancel:        cancel,
		epoch:         "turn-1",
		sessionID:     "sess-1",
		streaming:     true,
		promptWritten: written,
		lastWrite:     written,
		pending:       1,
		approvals: map[string]pendingApproval{
			`"antigravity:q1"`: {
				localID:  json.RawMessage(`"antigravity:q1"`),
				nativeID: json.RawMessage(`"ask"`),
				form:     &questionForm{},
			},
		},
	}
	host.run = run
	adapter := New(host)
	if adapter.Steer(host.thread, model.SendRequest{ThreadID: 1, Text: "follow up", Steer: true}) {
		t.Fatal("Steer accepted a prompt while an elicitation was waiting")
	}
	if run.pending != 1 || len(host.thread.Messages) != 0 {
		t.Fatalf("Steer mutated run state while blocked: pending=%d messages=%+v", run.pending, host.thread.Messages)
	}
}
