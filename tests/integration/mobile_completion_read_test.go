package integration

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	phoneserver "miya/internal/phone/server"
)

func TestMobileCompletedTurnRestoresSendAndKeepsDraftFocused(t *testing.T) {
	for _, source := range []string{"conversation delta", "sidebar snapshot"} {
		t.Run(source, func(t *testing.T) {
			m := testMobileApp()
			thread := m.State.Projects[0].Threads[0]
			thread.Busy, thread.HistoryLoaded = true, true
			thread.Messages = []model.Message{{ID: 10, Role: "assistant", Content: "完成结果"}}
			m.State.Projects[0].Threads[0] = model.ListThread(thread)
			m.OpenThread(thread)
			sync := phoneserver.NewThreadSync(nil)
			delta, _ := sync.Update(thread)
			m.ReceiveThread(thread.ID, delta)

			tt := ui.NewTester(m.ViewRoot, 390, 750)
			tt.Frame()
			working := msgfmt.ThreadWorkingLabel(thread)
			if _, ok := tt.Find(working); !ok {
				t.Fatal("missing running status above the composer")
			}
			if _, ok := tt.Find("Stop"); !ok {
				t.Fatal("running turn did not offer Stop")
			}
			if err := pressMobileComposer(tt); err != nil {
				t.Fatal(err)
			}
			tt.Type("下一步")
			tt.Frame()
			if _, ok := tt.Find("Add to queue"); !ok {
				t.Fatal("running turn did not offer to queue the draft")
			}

			thread.Busy, thread.CompletedAtMs = false, 100
			if source == "conversation delta" {
				delta, _ = sync.Update(thread)
				if len(delta.Changed) != 0 {
					t.Fatal("expected a completion with unchanged messages")
				}
				m.ReceiveThread(thread.ID, delta)
			} else {
				state := m.State
				state.Projects = []model.ProjectSnapshot{{Path: "/a", Threads: []model.Thread{model.ListThread(thread)}}}
				m.ApplyPhoneState(state)
				if _, _, ok := m.CompletionReadRequest(); ok {
					t.Fatal("sidebar completion acknowledged contents before the live delta")
				}
			}
			tt.Frame()
			tt.Advance(time.Second)
			if _, running, _ := m.SidebarActivityThreads(); len(running) != 0 {
				t.Fatal("completed conversation still appears in the running list")
			}
			if button, ok := tt.AccessNamed("Send"); !ok || button.Disabled {
				t.Fatal("completed turn did not enable Send")
			}
			if _, ok := tt.Find(working); ok {
				t.Fatal("running status stayed above the composer after completion")
			}
			if _, ok := tt.Find("Steer now"); ok {
				t.Fatal("completed turn still offers steering")
			}
			if !tt.Focused("Message") || m.Draft != "下一步" {
				t.Fatal("completing the turn changed the draft or its focus")
			}
			if live := m.Viewer.Current(); live.Busy || len(live.Messages) != 1 || live.Messages[0].Content != thread.Messages[0].Content {
				t.Fatal("completion did not retain the live history and clear Busy")
			}

			thread.Busy, thread.TurnID, thread.CompletedAtMs = true, "next-turn", 0
			delta, _ = sync.Update(thread)
			m.ReceiveThread(thread.ID, delta)
			tt.Frame()
			if _, ok := tt.Find("Add to queue"); !ok || !tt.Focused("Message") {
				t.Fatal("a later running turn did not offer to queue the focused draft")
			}
		})
	}
}

func TestMobileCompletionReadWaitsForLiveContents(t *testing.T) {
	m := testMobileApp()
	m.PushDisabled = true
	thread := model.Thread{ID: 1, ServerID: "s1", CompletedAtMs: 100, HistoryLoaded: true,
		Messages: []model.Message{{ID: 10, Role: "assistant", Content: "完成结果"}}}
	m.Open = thread.ID
	m.ShowThread(thread)
	if _, _, ok := m.CompletionReadRequest(); ok {
		t.Fatal("cached messages and sidebar metadata acknowledged unseen contents")
	}
	sync := phoneserver.NewThreadSync(nil)
	delta, _ := sync.Update(thread)
	m.ReceiveThread(thread.ID, delta)
	r, read, ok := m.CompletionReadRequest()
	if !ok || r.Op != "read" || r.ServerID != thread.ServerID || r.Project != "/a" || r.ReadCompletedAtMs != 100 || r.ReadVersion != 0 {
		t.Fatalf("completed contents need a read independent of push registration: %+v, %v", r, ok)
	}
	m.CompletionRead = read
	if _, _, ok := m.CompletionReadRequest(); ok {
		t.Fatal("the same completed result was acknowledged twice")
	}
	thread.CompletedAtMs = 200
	delta, _ = sync.Update(thread)
	m.ReceiveThread(thread.ID, delta)
	if r, _, ok := m.CompletionReadRequest(); !ok || r.ReadCompletedAtMs != 200 {
		t.Fatal("a metadata-only completion delta with unchanged messages was not acknowledged")
	}
	m.Subscribe(0)
	if _, _, ok := m.CompletionReadRequest(); ok {
		t.Fatal("reconnecting or changing subscriptions reused an earlier received result")
	}
}

func TestMobileCompletionReadRejectsIncompleteResults(t *testing.T) {
	for _, state := range []string{"running", "loading", "history-missing", "messages-missing", "not-completed", "other-thread"} {
		t.Run(state, func(t *testing.T) {
			m := testMobileApp()
			thread := model.Thread{ID: 1, ServerID: "s1", CompletedAtMs: 100, HistoryLoaded: true,
				Messages: []model.Message{{ID: 10, Content: "result"}}}
			switch state {
			case "running":
				thread.Busy = true
			case "loading":
				thread.Loading = true
			case "history-missing":
				thread.HistoryLoaded = false
			case "messages-missing":
				thread.Messages = nil
			case "not-completed":
				thread.CompletedAtMs = 0
			case "other-thread":
				thread.ID = 2
			}
			m.Open = 1
			m.ShowThread(thread)
			m.CompletionReceived = appmodel.DesktopRead{Key: appmodel.DesktopUnreadKey(thread), Version: thread.CompletedAtMs}
			if _, _, ok := m.CompletionReadRequest(); ok {
				t.Fatal("acknowledged an unavailable completed result")
			}
		})
	}
}

// After a desktop restart the conversation's completion time is gone, but
// its unread mark is kept; viewing it on the phone must still clear it.
func TestMobileCompletionReadUsesDesktopUnreadVersion(t *testing.T) {
	m := testMobileApp()
	m.PushDisabled = true
	thread := model.Thread{ID: 1, ServerID: "s1", HistoryLoaded: true,
		Messages: []model.Message{{ID: 10, Role: "assistant", Content: "完成结果"}}}
	m.State.CompletionUnread = map[string]int64{appmodel.DesktopUnreadKey(thread): 200}
	m.Open = thread.ID
	delta, _ := phoneserver.NewThreadSync(nil).Update(thread)
	m.ReceiveThread(thread.ID, delta)
	r, _, ok := m.CompletionReadRequest()
	if !ok || r.ReadCompletedAtMs != 200 {
		t.Fatalf("unread conversation without a completion time was not acknowledged: %+v, %v", r, ok)
	}
	m.State.CompletionUnread = map[string]int64{}
	m.CompletionReceived = appmodel.DesktopRead{}
	m.ReceiveThread(thread.ID, delta)
	if _, _, ok := m.CompletionReadRequest(); ok {
		t.Fatal("a conversation without unread was acknowledged")
	}
}
