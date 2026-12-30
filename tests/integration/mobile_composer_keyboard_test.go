//go:build !windows

package integration

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	"miya/internal/remote"
	"miya/internal/uiruntime"
)

// The keyboard rising must not give the composer another identity, even for
// a frame: the focus would go, the keyboard close, and come back, in a loop
// that flickers on a phone. In a conversation, what the bar shows above the
// composer comes and goes as the keyboard moves the messages.
func TestComposerKeepsFocusAsKeyboardRises(t *testing.T) {
	for _, n := range []int{-1, 0, 2, 30} {
		name := "home"
		if n >= 0 {
			name = fmt.Sprintf("thread-with-%d-messages", n)
		}
		t.Run(name, func(t *testing.T) {
			m := testMobileApp()
			if n >= 0 {
				th := m.State.Projects[0].Threads[0]
				for i := range n {
					th.Messages = append(th.Messages, model.Message{ID: i + 1, Content: fmt.Sprintf("message %d with some text to wrap around the bubble", i)})
				}
				m.State.Projects[0].Threads[0] = th
				m.OpenThread(th)
				m.ShowThread(th)
				m.Viewer.SetThreads([]model.Thread{th})
				m.Viewer.SetActive(th.ID)
			}
			tt := ui.NewTester(m.ViewRoot, 390, 844)
			setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
			tt.Frame()
			header, ok := tt.Find("More")
			if !ok || header.Y < 59 {
				t.Fatalf("header intersects status bar: %v", header)
			}
			b, ok := tt.Find("Message")
			if !ok {
				t.Fatal("no composer")
			}
			tap := ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
			tt.FingerDown(tap)
			tt.FingerUp(tap)
			tt.Frame()
			tt.Type("保留草稿")
			for _, bottom := range []float32{34, 150, 374, 404, 34, 374} {
				setSafeInsets(tt, safeInsets{Top: 59, Bottom: bottom})
				tt.Frame()
				caret, active := tt.TextCaret()
				if !active || !tt.Focused("Message") || m.Draft != "保留草稿" {
					t.Fatalf("inset %v lost the composer focus or draft: focus=%v, caret=%v, draft=%q", bottom, tt.Focused("Message"), active, m.Draft)
				}
				limit := 844 - bottom
				if caret.Y+caret.H > limit {
					t.Fatalf("inset %v covers caret: %v", bottom, caret)
				}
				for _, label := range []string{"Message", "Send"} {
					bounds, ok := tt.Find(label)
					if !ok || bounds.Y < header.Y || bounds.Y+bounds.H > limit+0.5 {
						t.Fatalf("inset %v covers %q: %v", bottom, label, bounds)
					}
				}
			}
		})
	}
}

func TestMobileListPanDismissesKeyboard(t *testing.T) {
	for _, tc := range []struct {
		name string
		rows int
	}{{"home-activity", -1}, {"empty", 0}, {"short", 1}, {"scrollable", 30}} {
		t.Run(tc.name, func(t *testing.T) {
			m := mobileHomeFixture()
			if tc.rows >= 0 {
				th := m.State.Projects[0].Threads[0]
				th.HistoryLoaded = true
				for i := range tc.rows {
					th.Messages = append(th.Messages, model.Message{ID: i + 1, Role: "user", Content: fmt.Sprintf("消息 %d", i)})
				}
				m.OpenThread(th)
				m.ShowThread(th)
			}
			tt := ui.NewTester(m.ViewRoot, 390, 844)
			defer tt.Close()
			setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
			if err := pressMobileComposer(tt); err != nil {
				t.Fatal(err)
			}
			tt.Type("保留")
			tt.Compose("草稿", 2)
			setSafeInsets(tt, safeInsets{Top: 59, Bottom: 374})
			tt.Advance(time.Second)
			open := m.Open
			at := ui.Point{X: 180, Y: 220}
			direction := float32(1)
			if tc.rows < 0 {
				row, ok := tt.Find("更新部署配置")
				if !ok {
					t.Fatal("missing home activity")
				}
				at, direction = row.Center(), -1
			}
			tt.FingerDown(at)
			tt.FingerMove(ui.Point{X: at.X, Y: at.Y + 2*direction})
			if !tt.Focused("Message") {
				t.Fatal("a slight finger drift dismissed the keyboard")
			}
			tt.FingerMove(ui.Point{X: at.X, Y: at.Y + 20*direction})
			if _, active := tt.TextCaret(); active || tt.Focused("Message") {
				t.Fatal("the keyboard stayed up when the pan began")
			}
			end := ui.Point{X: at.X, Y: at.Y + 130*direction}
			tt.FingerMove(end)
			if tc.rows > 1 && m.View.ListFor(open).AtEnd() {
				t.Fatal("dismissing the keyboard consumed the scroll")
			}
			tt.FingerUp(end)
			setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
			tt.Advance(time.Second)
			if m.Draft != "保留草稿" || m.Open != open || m.Menu || tt.Focused("Message") {
				t.Fatal("the pan changed the draft, navigated or reopened the keyboard")
			}
			if err := pressMobileComposer(tt); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestMobileDrawerSwipeDismissesKeyboard(t *testing.T) {
	m := testMobileApp()
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	defer tt.Close()
	setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
	if err := pressMobileComposer(tt); err != nil {
		t.Fatal(err)
	}
	tt.Type("保留草稿")
	swipe := func(from, to float32, input string) {
		t.Helper()
		setSafeInsets(tt, safeInsets{Top: 59, Bottom: 374})
		tt.FingerDown(ui.Point{X: from, Y: 250})
		if !tt.Focused(input) {
			t.Fatalf("%q lost focus before the swipe", input)
		}
		tt.FingerMove(ui.Point{X: (from + to) / 2, Y: 250})
		if _, active := tt.TextCaret(); !m.DrawerDragging || active || tt.Focused(input) {
			t.Fatalf("swiping the drawer did not dismiss %q during the drag", input)
		}
		setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
		end := ui.Point{X: to, Y: 250}
		tt.FingerMove(end)
		tt.FingerUp(end)
		tt.Advance(time.Second)
	}
	swipe(8, 260, "Message")
	if err := tt.Click(mobileDrawerSearchLabel); err != nil {
		t.Fatal(err)
	}
	tt.Type("thread")
	setSafeInsets(tt, safeInsets{Top: 59, Bottom: 374})
	tt.Advance(time.Second)
	row, ok := tt.AccessNamed("thread-one")
	if !ok || !tt.Focused(mobileDrawerSearchLabel) {
		t.Fatal("expected a search result with the keyboard up")
	}
	at := row.Bounds.Center()
	tt.FingerDown(at)
	at.Y -= 24
	tt.FingerMove(at)
	if _, active := tt.TextCaret(); active {
		t.Fatal("panning on a search result kept the keyboard up")
	}
	tt.FingerUp(at)
	if !m.Menu || m.Open != 0 || m.DrawerQuery != "thread" {
		t.Fatal("panning on a result changed the search or selected a conversation")
	}
	if err := tt.Click(mobileDrawerSearchLabel); err != nil {
		t.Fatal(err)
	}
	swipe(370, 110, mobileDrawerSearchLabel)
	if m.Menu || m.DrawerVisible || m.Draft != "保留草稿" || m.DrawerQuery != "thread" {
		t.Fatal("swiping the drawer lost the draft or search query, or failed to close")
	}
	if err := pressMobileComposer(tt); err != nil {
		t.Fatal(err)
	}
	swipe(8, 260, "Message")
	if _, active := tt.TextCaret(); active || !m.Menu || !tt.HasText("thread-one") {
		t.Fatal("reopening the drawer should restore the results with the keyboard down")
	}
}

// A tap on Send with the keyboard up sends at once, the button not moving
// from under the finger, and puts the keyboard away once the message went; a
// send that fails keeps the keyboard, to try again.
func TestComposerSendPutsKeyboardAway(t *testing.T) {
	for _, connected := range []bool{true, false} {
		m := testMobileApp()
		th := m.State.Projects[0].Threads[0]
		th.Messages = []model.Message{{ID: 1, Content: "hello"}}
		m.State.Projects[0].Threads[0] = th
		m.OpenThread(th)
		m.ShowThread(th)
		m.Viewer.SetThreads([]model.Thread{th})
		m.Viewer.SetActive(th.ID)
		m.Draft = "hi"
		if connected {
			// As TestSendButtonShowsMessageBeforeAsyncImageFailure: the send
			// goes, and its missing image fails before the transport, whose
			// answer is held back.
			m.Conn = &remote.Conn{}
			m.Images = []string{filepath.Join(t.TempDir(), "missing.png")}
			old := uiruntime.RunOnMain
			uiruntime.RunOnMain = func(func()) {}
			t.Cleanup(func() { uiruntime.RunOnMain = old })
		}
		tt := ui.NewTester(m.ViewRoot, 390, 844)
		setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
		b, _ := tt.Find("Message")
		tt.FingerDown(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
		tt.FingerUp(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
		setSafeInsets(tt, safeInsets{Top: 59, Bottom: 374})
		send, ok := tt.Find("Send")
		if !ok {
			t.Fatal("no Send button")
		}
		x, y := send.X+send.W/2, send.Y+send.H/2
		tt.FingerDown(ui.Point{X: x, Y: y})
		if _, active := tt.TextCaret(); !active || !tt.Focused("Message") {
			t.Fatalf("connected=%v: pressing Send took the focus", connected)
		}
		tt.FingerUp(ui.Point{X: x, Y: y})
		tt.Frame()
		_, active := tt.TextCaret()
		if connected {
			if m.SendErr != "" || m.Draft != "" {
				t.Fatalf("the tap on Send sent nothing: err %q, draft %q", m.SendErr, m.Draft)
			}
			if active || tt.Focused("Message") {
				t.Fatal("the keyboard stayed after the message went")
			}
		} else {
			if m.SendErr == "" {
				t.Fatal("sending without a connection reported nothing")
			}
			if !active || !tt.Focused("Message") {
				t.Fatal("a send that failed put the keyboard away")
			}
		}
	}
}

func TestMobileSendActivatesAfterTyping(t *testing.T) {
	m := testMobileApp()
	m.Connected = false
	m.Cancel = func() {}
	m.Wake = make(chan struct{}, 1)
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	if err := pressMobileComposer(tt); err != nil {
		t.Fatal(err)
	}
	setSafeInsets(tt, safeInsets{Top: 59, Bottom: 374})
	wantDisabled := func(disabled bool) {
		t.Helper()
		button, ok := tt.AccessNamed("Send")
		if !ok || button.Disabled != disabled || !tt.Focused("Message") {
			t.Fatalf("Send state or editor focus for draft %q: button=%+v", m.Draft, button)
		}
	}
	wantDisabled(true)
	tt.Type("  ")
	wantDisabled(true)
	tt.Type("发送测试")
	wantDisabled(false)
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(0, ui.KeyBackspace)
	wantDisabled(true)
	tt.Type("重试发送")
	wantDisabled(false)
	if err := tt.Click("Send"); err != nil {
		t.Fatal(err)
	}
	if len(m.Outbox) != 1 || m.Draft != "" {
		t.Fatalf("send did not queue the new draft: draft=%q, pending=%d", m.Draft, len(m.Outbox))
	}
}
