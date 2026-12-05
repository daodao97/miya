//go:build !windows

package integration

import (
	"testing"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	"miya/internal/controller"
	"miya/internal/remote"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
)

func TestPhoneCompletionReadUpdatesDesktopWithoutPush(t *testing.T) {
	t.Setenv("MIYA_DIR", t.TempDir())
	f := newServiceFixture(t)
	thread := model.Thread{ID: 7, ServerID: "session", Agent: appmodel.AgentClaude, CompletedAtMs: 200, HistoryLoaded: true}
	key := appmodel.DesktopUnreadKey(thread)
	f.serv.Do(func() {
		f.C.Push = nil
		f.C.LoadDesktopUnread()
		f.C.ProjectCache["/background"] = []model.Thread{thread}
		f.C.DesktopUnread[key] = 200
	})
	desktop, err := svcclient.Dial(f.sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { desktop.Close() })
	conn := connectTestPhone(t, f.C)
	desktopUnread := make(chan int64, 8)
	desktop.SetEvents(func(event svcproto.Envelope) {
		if event.State != nil {
			select {
			case desktopUnread <- event.State.DesktopUnread[key]:
			case <-conn.ctx.Done():
			}
		}
	})
	if err := desktop.Call("subscribe", 0, nil); err != nil {
		t.Fatal(err)
	}
	waitDesktopUnread := func(want int64) {
		t.Helper()
		for {
			select {
			case got := <-desktopUnread:
				if got == want {
					return
				}
			case <-conn.ctx.Done():
				t.Fatalf("desktop did not receive unread version %d", want)
			}
		}
	}
	waitDesktopUnread(200)

	request := remote.Request{Op: "read", Thread: 999, ServerID: thread.ServerID, Agent: appmodel.AgentClaude, Project: "/background"}
	for _, version := range []int64{0, 100, 300, 200} {
		request.ReadCompletedAtMs = version
		conn.requests <- request
		for {
			select {
			case frame := <-conn.frames:
				if frame.Type != "read" {
					continue
				}
			case <-conn.ctx.Done():
				t.Fatal("phone read was not acknowledged")
			}
			break
		}
		f.serv.Do(func() {
			if got := f.C.DesktopThreadUnread(thread); got != (version != 200) {
				t.Errorf("version %d: desktop unread = %v", version, got)
			}
		})
	}
	waitDesktopUnread(0)
	restored := &controller.Controller{}
	restored.LoadDesktopUnread()
	if restored.DesktopThreadUnread(thread) {
		t.Fatal("the phone's read did not persist across desktop restarts")
	}
}

func TestPhoneCompletionReadUsesStableIdentity(t *testing.T) {
	app, _ := testApp(t)
	c := app.C.(*controller.Controller)
	c.LoadDesktopUnread()
	thread := model.Thread{ID: 1, ServerID: "new-session", CompletedAtMs: 200}
	c.SetThreads([]model.Thread{thread})
	c.DesktopUnread[appmodel.DesktopUnreadKey(thread)] = 200
	for _, r := range []remote.Request{
		{Thread: 1, ServerID: "old-session", ReadCompletedAtMs: 200},
		{Thread: 1, ServerID: thread.ServerID, Agent: appmodel.AgentClaude, ReadCompletedAtMs: 200},
		{Thread: 1, ServerID: thread.ServerID, Project: "/wrong", ReadCompletedAtMs: 200},
	} {
		c.MarkPhoneCompletionRead(r)
		if !c.DesktopThreadUnread(thread) {
			t.Fatal("an acknowledgement for another conversation cleared unread")
		}
	}
}

// The desktop's unread mark survives restarts that drop the conversation's
// completion time; the phone's acknowledgement of that mark clears it.
func TestPhoneCompletionReadWithoutThreadCompletionTime(t *testing.T) {
	app, _ := testApp(t)
	c := app.C.(*controller.Controller)
	c.LoadDesktopUnread()
	thread := model.Thread{ID: 1, ServerID: "session"}
	c.SetThreads([]model.Thread{thread})
	c.DesktopUnread[appmodel.DesktopUnreadKey(thread)] = 200
	c.MarkPhoneCompletionRead(remote.Request{Thread: 1, ServerID: thread.ServerID, ReadCompletedAtMs: 100})
	if !c.DesktopThreadUnread(thread) {
		t.Fatal("an older acknowledgement cleared a newer completion")
	}
	c.MarkPhoneCompletionRead(remote.Request{Thread: 1, ServerID: thread.ServerID, ReadCompletedAtMs: 200})
	if c.DesktopThreadUnread(thread) {
		t.Fatal("the phone's acknowledgement did not clear unread")
	}
}
