package view

import (
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	"miya/internal/widgets"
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
		host := newSnapshotHost(longReplyThread())
		v := NewConversationView(host)
		if reveal {
			v.RevealLatestReply(1)
		}
		tt := ui.NewTester(func() {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { v.MessageList(host.ViewThread) })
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
	host := newSnapshotHost(model.Thread{ID: 1, HistoryLoaded: true, Messages: []model.Message{
		{ID: 1, Role: "user", Content: "fix"},
		{ID: 2, Role: "tool", Kind: "claudeTool", Content: "Edit\n" + string(edit), Status: "completed"},
		{ID: 3, Role: "tool", Kind: "claudeTool", Content: "Write\n" + string(write), Status: "completed"},
		{ID: 4, Role: "assistant", Kind: "agentMessage", Content: "Done.", Status: "completed"},
	}})
	v := NewConversationView(host)
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { v.MessageList(host.ViewThread) })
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

func TestBotIMReplyAlignsTurnFilesWithActivityAndFooter(t *testing.T) {
	edit, _ := json.Marshal(map[string]any{"file_path": "/p/project-inventory-2026-12-24.md", "old_string": "old line", "new_string": "new line 1\nnew line 2"})
	host := newSnapshotHost(model.Thread{ID: 1, HistoryLoaded: true, Messages: []model.Message{
		{ID: 1, Role: "user", Content: "整理项目档案"},
		{ID: 2, Role: "tool", Kind: "claudeTool", Content: "Edit\n" + string(edit), Status: "completed"},
		{ID: 3, Role: "assistant", Kind: "agentMessage", Content: "完整档案已保存到长期项目笔记。", Status: "completed"},
	}})
	for _, dark := range []bool{false, true} {
		v := NewConversationView(host)
		v.IMName = func() string { return "Miya" }
		v.IMAvatar = func(string) (string, bool) { return "", true }
		v.Copied[2] = true
		tt := ui.NewTesterWith(func() {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(widgets.Canvas)).Children(func() {
				v.MessageList(host.ViewThread)
			})
		}, 744, 420, ui.TesterOptions{Dark: dark})
		tt.SetScale(2)
		tt.Frame()
		act, okAct := tt.Find("Agent activity")
		diffRow, okDiff := tt.Find("project-inventory-2026-12-24.md")
		copyBtn, okCopy := tt.Find("Copy response")
		if !okAct || !okDiff || !okCopy {
			t.Fatalf("missing IM rows: act=%v diff=%v copy=%v texts=%v", okAct, okDiff, okCopy, tt.Texts())
		}
		if diffRow.X != act.X {
			t.Fatalf("bot IM diff row X=%v does not align with activity X=%v (copy X=%v)", diffRow.X, act.X, copyBtn.X)
		}
		if dir := os.Getenv("MIYA_SNAPSHOT"); dir != "" {
			name := "bot-im-diff-align-light.png"
			if dark {
				name = "bot-im-diff-align-dark.png"
			}
			f, err := os.Create(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			_ = png.Encode(f, tt.Image())
			_ = f.Close()
		}
		tt.Close()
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
	host := newSnapshotHost(thread)
	v := NewConversationView(host)
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { v.MessageList(host.ViewThread) })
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

func TestScrollingDownNearLatestResumesFollowingActivity(t *testing.T) {
	for _, tc := range []struct {
		name   string
		width  float32
		mobile bool
	}{
		{name: "desktop", width: 744},
		{name: "phone", width: 390, mobile: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			thread := longReplyThread()
			thread.Busy = true
			thread.TurnID = "live"
			host := newSnapshotHost(thread)
			v := NewConversationView(host)
			v.Mobile = tc.mobile
			if tc.mobile {
				v.BottomInset = 100
			}
			tt := ui.NewTester(func() {
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
					v.MessageList(host.ViewThread)
					v.Footer()
				})
			}, tc.width, 400)
			tt.Advance(time.Second)
			state := v.ListFor(thread.ID)
			scroll := func(dy float32) {
				x, y := tc.width/2, float32(170)
				if tc.mobile {
					x = 4 // Begin in the scroll view padding, away from selectable reply text.
					start := y - 12
					if dy < 0 {
						start = y + 12
					}
					tt.FingerDown(ui.Point{X: x, Y: y})
					tt.FingerMove(ui.Point{X: x, Y: start})
					tt.FingerMove(ui.Point{X: x, Y: start - dy})
					tt.Advance(300 * time.Millisecond)
					tt.FingerUp(ui.Point{X: x, Y: start - dy})
				} else {
					tt.Scroll(ui.Point{X: x, Y: y}, 0, dy)
				}
				tt.Advance(time.Second)
			}
			scroll(-32)
			if state.AtEnd() {
				t.Fatalf("a short upward scroll should leave the end: offset=%v max=%v", state.scroll.Y(), state.scroll.MaxY())
			}
			scroll(-96)
			scroll(48)
			if state.AtEnd() {
				t.Fatal("scrolling down while still far from the bottom should preserve the reading position")
			}
			scroll(48)
			host.thread.Messages = append(host.thread.Messages,
				model.Message{ID: 3, Role: "assistant", TurnID: "live", Kind: "agentMessage", Content: strings.Repeat("More output.\n\n", 20)},
				model.Message{ID: 4, Role: "tool", TurnID: "live", Kind: "commandExecution", Status: "inProgress", Item: &model.Activity{Command: "latest step"}},
			)
			host.bump()
			tt.Frame()
			tt.Advance(time.Second)
			r, ok := tt.Find("Running latest step")
			if !ok || r.H == 0 || r.Y < 0 || r.Y+r.H > 400-v.BottomInset || !state.AtEnd() {
				t.Fatalf("list did not follow the new activity: header %v, found %v, at end %v", r, ok, state.AtEnd())
			}
		})
	}
}

func TestPhoneLatestButtonHidesAtBottom(t *testing.T) {
	host := newSnapshotHost(longReplyThread())
	v := NewConversationView(host)
	v.Mobile = true
	inset := ui.NewSignal[float32](100)
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			v.MessageListWithOverlay(host.ViewThread, inset.Get)
			ui.Column().Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(0)).Children(func() {
				v.Footer()
				ui.Box().Style(style.Height(inset.Get))
			})
		})
	}, 390, 600)
	latest := tr("↓ Latest")
	buttonShown := func() bool {
		_, ok := tt.AccessNamed(latest)
		return ok
	}
	tt.Advance(time.Second)
	if buttonShown() {
		t.Fatal("the Latest button shows when opening at the bottom")
	}

	state := v.ListFor(host.thread.ID)
	// A fractional change in the overlay inset can leave the last row
	// effectively at the bottom while the list is holding its position.
	state.HoldPlace()
	inset.Set(100.5)
	tt.Advance(time.Second)
	if buttonShown() {
		t.Errorf("the Latest button shows at the bottom: offset=%v max=%v", state.scroll.Y(), state.scroll.MaxY())
	}

	// A small drag into the list's bottom padding leaves the entire
	// last message above the composer. There is nothing to jump to.
	tt.Scroll(ui.Point{X: 4, Y: 180}, 0, -10)
	tt.Advance(time.Second)
	if buttonShown() {
		t.Errorf("Latest stayed visible with only bottom padding offscreen: gap=%v", state.scroll.MaxY()-state.scroll.Y())
	}

	state.ScrollTo(0, style.Start)
	tt.Advance(time.Second)
	if !buttonShown() {
		t.Fatal("the Latest button is missing while reading older messages")
	}
	if err := tt.Click(latest); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if buttonShown() || !state.AtEnd() {
		t.Fatal("jumping to the latest message should return to the bottom and hide the button")
	}
}

func TestOneFileOpensToItsDiff(t *testing.T) {
	edit, _ := json.Marshal(map[string]any{"file_path": "/p/a.go", "old_string": "old", "new_string": "new"})
	host := newSnapshotHost(model.Thread{ID: 1, HistoryLoaded: true, Messages: []model.Message{
		{ID: 1, Role: "user", Content: "fix"},
		{ID: 2, Role: "tool", Kind: "claudeTool", Content: "Edit\n" + string(edit), Status: "completed"},
		{ID: 3, Role: "assistant", Kind: "agentMessage", Content: "Done.", Status: "completed"},
	}})
	v := NewConversationView(host)
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { v.MessageList(host.ViewThread) })
	}, 744, 600)
	if err := tt.Click("a.go"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("+new") || !tt.HasText("-old") {
		t.Fatalf("the one file's line did not open to its diff: %v", tt.Texts())
	}
}

// A wheel or trackpad can move a single wrapped paragraph under the pointer
// while the primary button stays down. The original anchor must survive.
func TestReplySelectionContinuesAfterWheel(t *testing.T) {
	var body strings.Builder
	for i := range 160 {
		fmt.Fprintf(&body, "Section %03d has a long line of text. ", i)
	}
	host := newSnapshotHost(model.Thread{ID: 1, HistoryLoaded: true, Messages: []model.Message{
		{ID: 1, Role: "assistant", Content: strings.TrimSpace(body.String()), Status: "completed"},
	}})
	v := NewConversationView(host)
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			v.MessageList(host.ViewThread)
		})
	}, 390, 500)
	tt.Frame()
	v.ListFor(1).ScrollTo(0, style.Start)
	tt.Advance(time.Second)
	r, ok := tt.Find(strings.TrimSpace(body.String()))
	if !ok || r.Y < 0 || r.Y > 100 {
		t.Fatalf("opening line is not visible: %v", r)
	}
	tt.Press(ui.Point{X: r.X + 1, Y: r.Y + 8}, 0)
	p := ui.Point{X: r.X + 80, Y: 210}
	tt.MoveTo(p)
	tt.Scroll(p, 0, 800)
	p.Y += 80
	tt.MoveTo(p)
	tt.Release(p)
	tt.Key(ui.Cmd, ui.KeyC)
	got := tt.Clipboard()
	if !strings.HasPrefix(got, "Section 000") || !strings.Contains(got, "Section 030") || !strings.HasPrefix(body.String(), got) {
		t.Fatalf("wheel broke selection: %q", got)
	}
}
