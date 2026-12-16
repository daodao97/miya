package presentation

import (
	"testing"

	"miya/internal/chat/model"
)

func TestMessageDraftKeepsUserTextAndRemovesAttachmentLabels(t *testing.T) {
	const original = "First line\n📎 keep this line\nLast line"
	m := model.Message{Role: "user", Attachments: []string{"notes.txt", "data.csv"}}
	m.Content, m.Images = AttachmentDisplay(original, m.Attachments)
	if got := MessageDraft(m); got != original {
		t.Fatalf("got draft %q, want %q", got, original)
	}
}

func TestReasoningStatusIsNotSummaryContent(t *testing.T) {
	for _, content := range []string{"", " \n", "Thinking…", " Thinking...\n", "思考中…", "思考中..."} {
		for _, explicit := range []bool{false, true} {
			m := model.Message{Role: "activity", Kind: "reasoning", Status: "completed", Content: content}
			if explicit {
				m.Presentation = &model.MessagePresentation{Content: content, Title: "Thought", Format: "markdown"}
			}
			if got := Message(m); got.Content != "" || got.Title == "" {
				t.Fatalf("status placeholder became a summary: content=%q explicit=%v got=%+v", content, explicit, got)
			}
		}
	}
	for _, content := range []string{"Thinking... about the next step.", "**Check the input**\nThen validate the result."} {
		if got := Message(model.Message{Kind: "reasoning", Content: content}); got.Content != content {
			t.Fatalf("real summary changed: %q", got.Content)
		}
	}
	if got := Message(model.Message{Role: "assistant", Content: "Thinking..."}); got.Content != "Thinking..." {
		t.Fatal("reasoning cleanup changed an assistant response")
	}
}
