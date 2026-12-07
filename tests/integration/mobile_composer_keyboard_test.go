//go:build !windows

package integration

import (
	"fmt"
	"path/filepath"
	"testing"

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
