package presentation

import (
	"testing"

	"miya/internal/chat/model"
)

func TestMessageSourceOf(t *testing.T) {
	noted := &model.MessageSource{Kind: model.SourceThread, Ref: "miya://thread/x"}
	for _, tc := range []struct {
		name string
		m    model.Message
		want *model.MessageSource
	}{
		{"typed", model.Message{Role: "user", Content: "fix the build"}, nil},
		{"noted", model.Message{Role: "user", Content: "please review", From: noted}, noted},
		{"reply", model.Message{Role: "assistant", Content: RetryContinuePrompt}, nil},
		{"retry", model.Message{Role: "user", Content: RetryContinuePrompt}, &model.MessageSource{Kind: model.SourceRetry}},
		{"check", model.Message{Role: "user", Content: "Check failed (round 1/3). Output from `go test` follows."}, &model.MessageSource{Kind: model.SourceAutomation}},
		{"run", model.Message{Role: "user", Content: "Fix new issues.\n\n---\nThis is Miya automation \"Daily \"triage\"\". Before finishing, call"}, &model.MessageSource{Kind: model.SourceAutomation, Title: `Daily "triage"`}},
		{"quoting a run", model.Message{Role: "user", Content: `What does This is Miya automation "x". mean?`}, nil},
	} {
		got := MessageSourceOf(tc.m)
		if (got == nil) != (tc.want == nil) || got != nil && *got != *tc.want {
			t.Errorf("%s: MessageSourceOf = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}
