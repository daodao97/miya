package view

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
)

// TestToolFoldFadesIn checks that a tool call's details come in with the
// fold's motion rather than at once, and settle where they belong.
func TestToolFoldFadesIn(t *testing.T) {
	m := model.Message{ID: 1, Role: "tool", Kind: "commandExecution", Status: "completed", Content: "fold output line", Item: &model.Activity{Command: "first"}}
	v := NewConversationView(&snapshotHost{thread: model.Thread{ID: 1}})
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Background(ui.RGB(255, 255, 255)).Children(func() { v.MessageView(c, m, false) })
	}, 600, 400)
	if err := tt.Click("Ran first"); err != nil {
		t.Fatal(err)
	}
	r, ok := tt.Find("fold output line")
	if !ok {
		t.Fatalf("the details did not open: %v", tt.Texts())
	}
	// The code block's padding, left of its text.
	x, y := int(r.X)-4, int(r.Y+r.H/2)
	opening := tt.Image().RGBAAt(x, y)
	tt.Advance(time.Second)
	settled := tt.Image().RGBAAt(x, y)
	if opening == settled {
		t.Errorf("the details showed at once (%v), want them fading in", opening)
	}
	tt.Advance(time.Second)
	if again := tt.Image().RGBAAt(x, y); again != settled {
		t.Errorf("the details still change once settled: %v, then %v", settled, again)
	}
}

// motionThread is a conversation of n questions and long answers, ending
// with a tool call whose details open.
func motionThread(id, n int) model.Thread {
	t := model.Thread{ID: id, HistoryLoaded: true}
	for i := 0; i < n; i++ {
		var reply strings.Builder
		for p := 0; p < 8; p++ {
			fmt.Fprintf(&reply, "Answer %d.%d, paragraph %d.\n\n", id, i, p)
		}
		t.Messages = append(t.Messages,
			model.Message{ID: 100*id + 10*i + 1, Role: "user", Content: fmt.Sprintf("Question %d.%d", id, i)},
			model.Message{ID: 100*id + 10*i + 2, Role: "assistant", Kind: "agentMessage", Content: reply.String(), Status: "completed"})
	}
	t.Messages = append(t.Messages, model.Message{ID: 100*id + 99, Role: "tool", Kind: "commandExecution", Status: "completed",
		Content: strings.Repeat("output\n", 30), Item: &model.Activity{Command: fmt.Sprintf("tool %d", id)}})
	return t
}

// TestOpeningAConversationMovesNoRow checks that the rows of a
// conversation opening, or shown again after another, show at their
// places at once, even with messages come since it last showed: the
// list's FollowAnimation and MoveAnimation move rows only as they change
// in a list that shows.
func TestOpeningAConversationMovesNoRow(t *testing.T) {
	a, b := motionThread(1, 3), motionThread(2, 3)
	host := &snapshotHost{thread: a}
	v := NewConversationView(host)
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() { v.MessageList(c, host.thread) })
	}, 744, 400)
	check := func(text string) {
		t.Helper()
		at, ok := tt.Find(text)
		if !ok {
			t.Fatalf("%q is not shown: %v", text, tt.Texts())
		}
		tt.Advance(time.Second)
		if settled, _ := tt.Find(text); settled.Y != at.Y {
			t.Errorf("%q moved from %v to %v after the conversation showed", text, at.Y, settled.Y)
		}
	}
	check("Ran tool 1")
	host.thread = b
	tt.Frame()
	check("Ran tool 2")
	// The first conversation goes on while the second shows.
	a.Messages = append(a.Messages, model.Message{ID: 500, Role: "user", Content: "A later question"})
	host.thread = a
	tt.Frame()
	check("A later question")
}

// TestMessageRowsGlide checks that, away from the end, the rows below a
// message that goes glide up into its place rather than jump there.
func TestMessageRowsGlide(t *testing.T) {
	host := &snapshotHost{thread: motionThread(1, 6)}
	v := NewConversationView(host)
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() { v.MessageList(c, host.thread) })
	}, 744, 400)
	v.ListFor(1).ScrollTo(0, ui.Start)
	tt.Advance(time.Second)
	before, ok := tt.Find("Question 1.1")
	if !ok {
		t.Fatalf("the second question is not shown: %v", tt.Texts())
	}
	// The first question goes.
	host.thread.Messages = host.thread.Messages[1:]
	tt.Frame()
	tt.Advance(40 * time.Millisecond)
	moving, _ := tt.Find("Question 1.1")
	tt.Advance(time.Second)
	after, _ := tt.Find("Question 1.1")
	if after.Y >= before.Y {
		t.Fatalf("the rows did not move up: from %v to %v", before.Y, after.Y)
	}
	if moving.Y <= after.Y || moving.Y >= before.Y {
		t.Errorf("40 ms after a row went, the next is at %v, want on its way from %v to %v", moving.Y, before.Y, after.Y)
	}
}

// TestOpeningTheLastFoldHoldsTheList checks that opening a fold in the
// last message of a phone's conversation shown at its end keeps the line
// touched under the finger, rather than following the end as the message
// grows: the fold holds the list's place (holdPlace), as does the focus
// the header takes.
func TestOpeningTheLastFoldHoldsTheList(t *testing.T) {
	host := &snapshotHost{thread: motionThread(1, 3)}
	v := NewConversationView(host)
	v.Mobile = true
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() { v.MessageList(c, host.thread) })
	}, 390, 600)
	tt.Advance(time.Second)
	before, ok := tt.Find("Ran tool 1")
	if !ok {
		t.Fatalf("the last message is not shown: %v", tt.Texts())
	}
	tt.FingerDown(before.X+before.W/2, before.Y+before.H/2)
	tt.FingerUp(before.X+before.W/2, before.Y+before.H/2)
	tt.Advance(time.Second)
	if !tt.HasText("output") {
		t.Fatalf("the fold did not open: %v", tt.Texts())
	}
	if after, _ := tt.Find("Ran tool 1"); after.Y != before.Y {
		t.Errorf("the fold's line moved from %v to %v as it opened", before.Y, after.Y)
	}
}
