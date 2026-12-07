package view

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
)

func railThread() model.Thread {
	t := model.Thread{ID: 1, HistoryLoaded: true}
	for i := 0; i < 3; i++ {
		var reply strings.Builder
		for p := 0; p < 30; p++ {
			fmt.Fprintf(&reply, "Answer %d, paragraph %d.\n\n", i, p)
		}
		t.Messages = append(t.Messages,
			model.Message{ID: 10*i + 1, Role: "user", Content: fmt.Sprintf("Question number %d", i)},
			model.Message{ID: 10*i + 2, Role: "assistant", Kind: "agentMessage", Content: reply.String(), Status: "completed"})
	}
	return t
}

func TestPromptRailGoesToAMessage(t *testing.T) {
	host := newSnapshotHost(railThread())
	v := NewConversationView(host)
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { v.MessageList(host.ViewThread) })
	}, 744, 400)
	tt.Frame()
	shown := func(s string) bool {
		r, ok := tt.Find(s)
		return ok && r.H > 0 && r.Y >= 0 && r.Y+r.H <= 400
	}
	if shown("Answer 0, paragraph 0.") {
		t.Fatal("the conversation did not open at its end")
	}
	// The rail's marks are named by their messages.
	if err := tt.Click("Question number 0"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !shown("Answer 0, paragraph 0.") {
		t.Fatalf("the first message's mark did not go to it: %v", tt.Texts())
	}
}

func TestPromptRailNeedsTwoMessagesAndADesktop(t *testing.T) {
	one := railThread()
	one.Messages = one.Messages[:2]
	for _, tc := range []struct {
		name   string
		thread model.Thread
		mobile bool
	}{{"one message", one, false}, {"phone", railThread(), true}} {
		host := newSnapshotHost(tc.thread)
		v := NewConversationView(host)
		v.Mobile = tc.mobile
		tt := ui.NewTester(func() {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { v.MessageList(host.ViewThread) })
		}, 744, 400)
		tt.Frame()
		if n := strings.Count(strings.Join(tt.Texts(), "\n"), "Question number"); n > len(tc.thread.Messages)/2 {
			t.Errorf("%s: a rail showed (%d question texts)", tc.name, n)
		}
	}
}

func TestRailSample(t *testing.T) {
	rows := make([]int, 100)
	for i := range rows {
		rows[i] = i * 2
	}
	got := railSample(rows, 5)
	if want := []int{0, 48, 98, 148, 198}; !slices.Equal(got, want) {
		t.Fatalf("railSample = %v, want %v", got, want)
	}
}
