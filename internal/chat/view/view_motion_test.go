package view

import (
	"fmt"
	"image/color"
	"slices"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	"miya/internal/widgets"
)

// TestToolFoldFadesIn checks that a tool call's details come in with the
// fold's motion rather than at once, and settle where they belong.
func TestToolFoldFadesIn(t *testing.T) {
	m := model.Message{ID: 1, Role: "tool", Kind: "commandExecution", Status: "completed", Content: "fold output line", Item: &model.Activity{Command: "first"}}
	v := NewConversationView(newSnapshotHost(model.Thread{ID: 1}))
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGB(255, 255, 255))).Children(func() { v.MessageView(m, false) })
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

// A live checklist can move within the reply, but the card should only
// fade in when opened. Text is still in the tree during an unintended fade,
// so sample the painted background in the gap beside the first step.
func TestLivePlanStaysVisible(t *testing.T) {
	t.Run("desktop", func(t *testing.T) { testLivePlanStaysVisible(t, false, 744) })
	t.Run("phone", func(t *testing.T) { testLivePlanStaysVisible(t, true, 390) })
}

func testLivePlanStaysVisible(t *testing.T, mobile bool, width float32) {
	t.Helper()
	plan := model.Message{ID: 2, Role: "activity", Kind: "plan", TurnID: "live", Plan: []model.PlanStep{
		{Step: "Inspect code", Status: "completed"},
		{Step: "Fix test", Status: "inProgress"},
		{Step: "Run checks", Status: "pending"},
	}}
	host := newSnapshotHost(model.Thread{ID: 1, Busy: true, TurnID: "live", HistoryLoaded: true, Messages: []model.Message{
		{ID: 1, Role: "user", TurnID: "live", Content: "Fix the build"},
		plan,
		{ID: 3, Role: "tool", Kind: "commandExecution", TurnID: "live", Item: &model.Activity{Command: "ls"}, Status: "completed"},
		{ID: 4, Role: "tool", Kind: "commandExecution", TurnID: "live", Item: &model.Activity{Command: "go test"}, Status: "inProgress"},
	}})
	v := NewConversationView(host)
	v.Mobile = mobile
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(widgets.Canvas)).Children(func() { v.MessageList(host.ViewThread) })
	}, width, 650)
	tt.Advance(time.Second)
	background := func() color.RGBA {
		t.Helper()
		r, ok := tt.Find("Inspect code")
		if !ok {
			t.Fatalf("plan missing: %v", tt.Texts())
		}
		return tt.Image().RGBAAt(int(r.X)-4, int(r.Y+r.H/2))
	}
	settled := background()
	check := func(change string) {
		t.Helper()
		host.bump()
		for range 5 {
			tt.Frame()
			if got := background(); got != settled {
				t.Fatalf("card flashed on %s: got %v, want %v", change, got, settled)
			}
		}
	}
	host.thread.Messages[3].Content = "new output"
	check("tool output")
	plan.ID = 5
	host.thread.Messages = append(host.thread.Messages, plan)
	check("repeated plan")
	plan.ID = 6
	plan.Plan = slices.Clone(plan.Plan)
	plan.Plan[1].Status, plan.Plan[2].Status = "completed", "inProgress"
	host.thread.Messages = append(host.thread.Messages, plan)
	check("progress")
	if !tt.HasText("Plan · 2 / 3 completed") {
		t.Fatalf("stale progress: %v", tt.Texts())
	}
	if err := tt.Click("2 activities"); err != nil {
		t.Fatal(err)
	}
	check("expanding activities")
	host.thread.Messages = append(host.thread.Messages, model.Message{ID: 7, Role: "assistant", TurnID: "live", Content: "Next step", Status: "inProgress"})
	check("moving the plan after a reply")

	if err := tt.Click("Plan · 2 / 3 completed"); err != nil || tt.HasText("Inspect code") {
		t.Fatalf("plan did not collapse: %v, %v", err, tt.Texts())
	}
	plan.ID = 8
	plan.Plan = slices.Clone(plan.Plan)
	plan.Plan[2].Status = "completed"
	host.thread.Messages = append(host.thread.Messages, plan)
	host.bump()
	tt.Frame()
	if tt.HasText("Inspect code") || !tt.HasText("Plan · 3 / 3 completed") {
		t.Fatalf("collapsed plan lost its state or progress: %v", tt.Texts())
	}
	if err := tt.Click("Plan · 3 / 3 completed"); err != nil {
		t.Fatal(err)
	}
	if background() == settled {
		t.Fatal("opening the plan skipped its fade")
	}
	tt.Advance(time.Second)
	if background() != settled {
		t.Fatal("opened plan did not settle")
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
	host := newSnapshotHost(a)
	v := NewConversationView(host)
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { v.MessageList(host.ViewThread) })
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
	host.set(b)
	tt.Frame()
	check("Ran tool 2")
	// The first conversation goes on while the second shows.
	a.Messages = append(a.Messages, model.Message{ID: 500, Role: "user", Content: "A later question"})
	host.set(a)
	tt.Frame()
	check("A later question")
}

// TestMessageRowsGlide checks that, away from the end, the rows below a
// message that goes glide up into its place rather than jump there.
func TestMessageRowsGlide(t *testing.T) {
	host := newSnapshotHost(motionThread(1, 6))
	v := NewConversationView(host)
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { v.MessageList(host.ViewThread) })
	}, 744, 400)
	v.ListFor(1).ScrollTo(0, s.Start)
	tt.Advance(time.Second)
	before, ok := tt.Find("Question 1.1")
	if !ok {
		t.Fatalf("the second question is not shown: %v", tt.Texts())
	}
	// The first question goes.
	host.thread.Messages = host.thread.Messages[1:]
	host.bump()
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
	host := newSnapshotHost(motionThread(1, 3))
	v := NewConversationView(host)
	v.Mobile = true
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { v.MessageList(host.ViewThread) })
	}, 390, 600)
	tt.Advance(time.Second)
	before, ok := tt.Find("Ran tool 1")
	if !ok {
		t.Fatalf("the last message is not shown: %v", tt.Texts())
	}
	pt := ui.Point{X: before.X + before.W/2, Y: before.Y + before.H/2}
	tt.FingerDown(pt)
	tt.FingerUp(pt)
	tt.Advance(time.Second)
	if !tt.HasText("output") {
		t.Fatalf("the fold did not open: %v", tt.Texts())
	}
	if after, _ := tt.Find("Ran tool 1"); after.Y != before.Y {
		t.Errorf("the fold's line moved from %v to %v as it opened", before.Y, after.Y)
	}
}

// TestTurnFooterActionsStayVisible checks that the copy and handoff action
// icons above the composer do not unmount and cross-fade (flicker) on thread
// updates that leave the latest completed response unchanged, such as typing
// a draft in the composer.
func TestTurnFooterActionsStayVisible(t *testing.T) {
	t.Run("desktop", func(t *testing.T) { testTurnFooterActionsStayVisible(t, false, 744) })
	t.Run("phone", func(t *testing.T) { testTurnFooterActionsStayVisible(t, true, 390) })
}

func testTurnFooterActionsStayVisible(t *testing.T, mobile bool, width float32) {
	t.Helper()
	now := time.Now().UnixMilli()
	host := newSnapshotHost(model.Thread{
		ID: 1, HistoryLoaded: true,
		Messages: []model.Message{
			{ID: 1, Role: "user", Content: "Hi"},
			{ID: 2, Role: "assistant", Kind: "agentMessage", Content: "Final reply text", Status: "completed", StartedAtMs: now - 5000, CompletedAtMs: now},
		},
	})
	v := NewConversationView(host)
	v.Mobile = mobile
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(widgets.Canvas)).Children(func() { v.MessageList(host.ViewThread) })
	}, width, 400)
	tt.Advance(time.Second)

	snapshotRect := func(label string) []color.RGBA {
		t.Helper()
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("%q missing: %v", label, tt.Texts())
		}
		img := tt.Image()
		x0, y0 := int(r.X), int(r.Y)
		x1, y1 := int(r.X+r.W), int(r.Y+r.H)
		pixels := make([]color.RGBA, 0, (x1-x0)*(y1-y0))
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				pixels = append(pixels, img.RGBAAt(x, y))
			}
		}
		return pixels
	}

	copySettled := snapshotRect("Copy response")
	handoffSettled := snapshotRect("Hand off to a new conversation")

	for _, draft := range []string{"h", "he", "hel", "hell", "hello"} {
		host.thread.Draft = draft
		host.bump()
		for range 3 {
			tt.Frame()
			if got := snapshotRect("Copy response"); !slices.Equal(got, copySettled) {
				t.Fatalf("Copy response icon flickered on draft %q", draft)
			}
			if got := snapshotRect("Hand off to a new conversation"); !slices.Equal(got, handoffSettled) {
				t.Fatalf("Hand off icon flickered on draft %q", draft)
			}
		}
	}

	if err := tt.Click("Copy response"); err != nil {
		t.Fatal(err)
	}
	if got := tt.Clipboard(); got != "Final reply text" {
		t.Fatalf("clipboard = %q, want %q", got, "Final reply text")
	}
}
