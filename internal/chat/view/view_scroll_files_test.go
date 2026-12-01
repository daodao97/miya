package view

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
)

func longReplyThread() model.Thread {
	var b strings.Builder
	b.WriteString("Reply starts here.\n\n")
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&b, "Paragraph %d of the long reply.\n\n", i)
	}
	b.WriteString("Reply ends here.")
	return model.Thread{ID: 1, HistoryLoaded: true, Messages: []model.Message{
		{ID: 1, Role: "user", Content: "Explain it all"},
		{ID: 2, Role: "assistant", Kind: "agentMessage", Content: b.String(), Status: "completed"},
	}}
}

// TestUnreadReplyOpensAtItsStart checks that a conversation asked to reveal
// its latest reply shows the reply's start, while one opened as usual
// shows its end.
func TestUnreadReplyOpensAtItsStart(t *testing.T) {
	for _, reveal := range []bool{false, true} {
		host := &snapshotHost{thread: longReplyThread()}
		v := NewConversationView(host)
		if reveal {
			v.RevealLatestReply(1)
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Fill().Children(func() { v.MessageList(c, host.thread) })
		}, 744, 400)
		tt.Frame()
		// The reply is one row: what shows is where its lines are.
		shown := func(s string) bool {
			r, ok := tt.Find(s)
			return ok && r.H > 0 && r.Y >= 0 && r.Y+r.H <= 400
		}
		if shown("Reply starts here.") != reveal || shown("Reply ends here.") == reveal {
			t.Fatalf("reveal=%v: start shown %v, end shown %v", reveal, shown("Reply starts here."), shown("Reply ends here."))
		}
	}
}

func TestReplyListsItsFiles(t *testing.T) {
	edit, _ := json.Marshal(map[string]any{"file_path": "/p/internal/a.go", "old_string": "a", "new_string": "b\nc"})
	write, _ := json.Marshal(map[string]any{"file_path": "/p/README.md", "content": "hi"})
	host := &snapshotHost{thread: model.Thread{ID: 1, HistoryLoaded: true, Messages: []model.Message{
		{ID: 1, Role: "user", Content: "fix"},
		{ID: 2, Role: "tool", Kind: "claudeTool", Content: "Edit\n" + string(edit), Status: "completed"},
		{ID: 3, Role: "tool", Kind: "claudeTool", Content: "Write\n" + string(write), Status: "completed"},
		{ID: 4, Role: "assistant", Kind: "agentMessage", Content: "Done.", Status: "completed"},
	}}}
	v := NewConversationView(host)
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() { v.MessageList(c, host.thread) })
	}, 744, 600)
	header := fmt.Sprintf(tr("%d files changed"), 2)
	if !tt.HasText(header) || !tt.HasText("+3") || !tt.HasText("−1") {
		t.Fatalf("no files line: %v", tt.Texts())
	}
	if tt.HasText("a.go") {
		t.Fatal("files show before the line opens")
	}
	if err := tt.Click(header); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("a.go") || !tt.HasText("README.md") {
		t.Fatalf("opened files line: %v", tt.Texts())
	}
	if err := tt.Click("a.go"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("+c") {
		t.Fatalf("file diff did not open: %v", tt.Texts())
	}
}

// TestOpeningAFoldKeepsTheLineClicked checks that opening the activity of
// the last reply, while the list follows its end, opens it downward under
// the pointer rather than pushing the line clicked up: the button clicked
// takes the focus, and a list with the focus in it stops following.
func TestOpeningAFoldKeepsTheLineClicked(t *testing.T) {
	thread := longReplyThread()
	var steps []model.Message
	for i := 0; i < 12; i++ {
		steps = append(steps, model.Message{ID: 10 + i, Role: "tool", Kind: "commandExecution", Status: "completed", Item: &model.Activity{Command: fmt.Sprintf("step-%d", i)}})
	}
	thread.Messages = append(thread.Messages, model.Message{ID: 9, Role: "user", Content: "again"})
	thread.Messages = append(thread.Messages, steps...)
	thread.Messages = append(thread.Messages, model.Message{ID: 30, Role: "assistant", Kind: "agentMessage", Content: "Short answer.", Status: "completed"})
	host := &snapshotHost{thread: thread}
	v := NewConversationView(host)
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() { v.MessageList(c, host.thread) })
	}, 744, 400)
	tt.Frame()
	var header string
	for _, s := range tt.Texts() {
		if strings.Contains(s, "12") && strings.Contains(strings.ToLower(s), "command") {
			header = s
		}
	}
	before, ok := tt.Find(header)
	if !ok || before.H == 0 {
		t.Fatalf("no activity line among %q", tt.Texts())
	}
	if err := tt.Click(header); err != nil {
		t.Fatal(err)
	}
	after, _ := tt.Find(header)
	if after.Y != before.Y {
		t.Fatalf("the line clicked moved from %v to %v", before.Y, after.Y)
	}
}

func TestOneFileOpensToItsDiff(t *testing.T) {
	edit, _ := json.Marshal(map[string]any{"file_path": "/p/a.go", "old_string": "old", "new_string": "new"})
	host := &snapshotHost{thread: model.Thread{ID: 1, HistoryLoaded: true, Messages: []model.Message{
		{ID: 1, Role: "user", Content: "fix"},
		{ID: 2, Role: "tool", Kind: "claudeTool", Content: "Edit\n" + string(edit), Status: "completed"},
		{ID: 3, Role: "assistant", Kind: "agentMessage", Content: "Done.", Status: "completed"},
	}}}
	v := NewConversationView(host)
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() { v.MessageList(c, host.thread) })
	}, 744, 600)
	if err := tt.Click("a.go"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("+new") || !tt.HasText("-old") {
		t.Fatalf("the one file's line did not open to its diff: %v", tt.Texts())
	}
}
