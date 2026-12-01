package view

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
)

func TestMessageFromAnotherConversationFolds(t *testing.T) {
	ref := model.ThreadRef{Source: "0123456789abcdef0123456789abcdef", Backend: "codex", SessionID: "s1"}
	m := model.Message{ID: 1, Role: "user", Content: "Please review the patch in detail", From: &model.MessageSource{Kind: model.SourceThread, Title: "Backend work", Ref: ref.URL()}}
	v := NewConversationView(&snapshotHost{thread: model.Thread{ID: 1}})
	var opened []string
	v.Md.OnLink = func(link string) { opened = append(opened, link) }
	g := msgfmt.MessageGroup{ID: 1, User: true, Messages: []model.Message{m}}
	tt := ui.NewTester(func(c *ui.Context) { v.GroupView(c, g) }, 744, 400)
	label := fmt.Sprintf(tr("From %s"), "Backend work")
	if !tt.HasText(label) || tt.HasText(m.Content) {
		t.Fatalf("not folded to its sender: %v", tt.Texts())
	}
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText(m.Content) {
		t.Fatalf("did not open to the message: %v", tt.Texts())
	}
	if err := tt.Click(tr("Go to the conversation")); err != nil {
		t.Fatal(err)
	}
	if len(opened) != 1 || opened[0] != ref.URL() {
		t.Fatalf("opened %q", opened)
	}
}

func TestRetryMessageFoldsWithoutANote(t *testing.T) {
	m := model.Message{ID: 1, Role: "user", Content: msgfmt.RetryContinuePrompt}
	v := NewConversationView(&snapshotHost{thread: model.Thread{ID: 1}})
	g := msgfmt.MessageGroup{ID: 1, User: true, Messages: []model.Message{m}}
	tt := ui.NewTester(func(c *ui.Context) { v.GroupView(c, g) }, 744, 400)
	if !tt.HasText(tr("Continued after an error")) || tt.HasText(m.Content) {
		t.Fatalf("retry message not folded: %v", tt.Texts())
	}
	if _, ok := tt.Find(tr("Go to the conversation")); ok {
		t.Fatal("a retry offered a conversation to go to")
	}
}
