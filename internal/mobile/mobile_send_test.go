package mobile

import (
	"encoding/json"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
	"miya/internal/uiruntime"
)

func TestNewSendOpensLiveConversationOverPhoneConnection(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	_, wait := runMainPump(t)
	m := NewMobileApp()
	m.Loaded, m.Link, m.Connected = true, "miya://test", true
	m.State = phoneproto.State{Projects: []model.ProjectSnapshot{{Name: "Project", Path: "/project", Current: true}}}
	clientSide, serverSide := net.Pipe()
	client, server := remote.NewPipeConn(clientSide), remote.NewPipeConn(serverSide)
	m.Conn = client
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		_, _ = m.read(m.Generation, client)
	}()
	t.Cleanup(func() { client.Close(); server.Close(); <-readDone })
	requests := make(chan remote.Request, 2)
	go func() {
		defer close(requests)
		for range 2 {
			var r remote.Request
			if server.Receive(&r) != nil {
				return
			}
			requests <- r
		}
	}()
	nextRequest := func() remote.Request {
		t.Helper()
		select {
		case r := <-requests:
			return r
		case <-time.After(time.Second):
			t.Fatal("phone did not send a request")
			return remote.Request{}
		}
	}
	const prompt = "First message from the phone"
	m.Draft = prompt
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	if err := tt.Click("Send"); err != nil {
		t.Fatal(err)
	}
	request := nextRequest()
	if request.Op != "send" || request.Thread != 0 || request.Text != prompt {
		t.Fatalf("unexpected new send: %+v", request)
	}
	if !wait(time.Second, func() bool { return m.sending != nil && m.sending.stage == tr("Waiting for desktop…") }) {
		t.Fatal("transport did not finish sending")
	}
	if err := server.Send(remote.Frame{Type: "sent", Thread: 42}); err != nil {
		t.Fatal(err)
	}
	if !wait(time.Second, func() bool { return m.Open == 42 && !m.Sending }) {
		t.Fatal("phone did not open the acknowledged conversation")
	}
	if r := nextRequest(); r.Op != "subscribe" || r.Thread != 42 {
		t.Fatalf("unexpected live subscription: %+v", r)
	}
	data, err := json.Marshal(phoneproto.ThreadDelta{
		Thread: model.Thread{ID: 42, Agent: request.Agent, ServerID: "created", Title: "New task", HistoryLoaded: true, Busy: true},
		Reset:  true, Order: []int{1, 2}, Changed: []model.Message{
			{ID: 1, Role: "user", Content: request.Text},
			{ID: 2, Role: "assistant", Content: "Live reply from the desktop"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Send(remote.Frame{Type: "thread", Thread: 42, Data: data}); err != nil {
		t.Fatal(err)
	}
	if !wait(time.Second, func() bool { return len(m.Viewer.Current().Messages) == 2 && len(m.Outbox) == 0 }) {
		t.Fatal("phone did not replace the pending message with live history")
	}
	tt.Advance(time.Second)
	if !tt.HasText("Live reply from the desktop") || tt.HasText("Sending…") || tt.HasText("Syncing conversation…") {
		t.Fatalf("conversation page did not render live history: %q", tt.Texts())
	}
}

func TestOfflineSendResumesOnceAfterDesktopState(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	m := NewMobileApp()
	m.Loaded, m.Link = true, "miya://test"
	m.Cancel, m.Wake = func() {}, make(chan struct{}, 1)
	project := model.ProjectSnapshot{Name: "Project", Path: "/project", Current: true}
	m.State = phoneproto.State{Projects: []model.ProjectSnapshot{project}}
	m.Router().Transition = ui.PageNone
	// A missing attachment lets the real send pipeline report the attempt
	// without sending a request over an external connection.
	m.Draft, m.Images = "Offline submission", []string{filepath.Join(t.TempDir(), "missing.png")}
	m.Send()
	p := m.sending
	if p == nil || !p.waitingForConnection || p.attempt != 0 || p.request.Project != project.Path {
		t.Fatal("offline send did not keep the original project and submission")
	}
	m.Draft = "Next draft"
	m.interruptPendingSend(true)
	m.ApplyPhoneState(m.State)
	if m.sending != p || p.attempt != 0 {
		t.Fatal("the send did not survive another offline attempt")
	}

	posts := make(chan func(), 2)
	old := uiruntime.RunOnMain
	uiruntime.RunOnMain = func(f func()) { posts <- f }
	defer func() { uiruntime.RunOnMain = old }()
	m.Conn, m.Connected = new(remote.Conn), true
	m.SendErr = tr("Not connected to desktop. Reconnecting…")
	m.clearDisconnectedSendError()
	m.ApplyPhoneState(m.State)
	m.ApplyPhoneState(m.State)
	if m.SendErr != "" || m.sending != p || p.waitingForConnection || p.attempt != 1 {
		t.Fatal("the fresh desktop state did not resume the submission exactly once")
	}
	select {
	case f := <-posts:
		f()
	case <-time.After(5 * time.Second):
		t.Fatal("resumed attachment upload did not return")
	}
	if m.Sending || len(m.Outbox) != 1 || !strings.Contains(p.failure, "Unable to read image") || m.Draft != "Next draft" {
		t.Fatal("a failed resumed upload lost the pending message or later draft")
	}
}

func TestSendButtonShowsMessageBeforeAsyncImageFailure(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	m := NewMobileApp()
	m.Loaded, m.Link, m.Connected = true, "miya://test", true
	m.State = phoneproto.State{Projects: []model.ProjectSnapshot{{Name: "Project", Path: "/project", Current: true}}}
	m.Router().Transition = ui.PageNone
	th := model.Thread{ID: 1, ServerID: "one", Agent: "codex", HistoryLoaded: true}
	m.OpenThread(th)
	m.ShowThread(th)
	// Reading the missing attachment fails before the transport is reached.
	m.Conn = new(remote.Conn)
	m.Draft, m.Images = "立即出现在对话里", []string{filepath.Join(t.TempDir(), "missing.png")}
	posts := make(chan func(), 1)
	old := uiruntime.RunOnMain
	uiruntime.RunOnMain = func(f func()) { posts <- f }
	defer func() { uiruntime.RunOnMain = old }()
	tt := ui.NewTester(m.ViewRoot, 390, 750)
	if err := tt.Click("Send"); err != nil {
		t.Fatal(err)
	}
	if len(m.Outbox) != 1 || m.Draft != "" || len(m.Images) != 0 || !tt.HasText("立即出现在对话里") || !tt.HasText("Uploading images…") {
		t.Fatalf("send button did not immediately commit the local message: %v", tt.Texts())
	}
	m.Draft = "下一条草稿"
	select {
	case f := <-posts:
		f()
	case <-time.After(5 * time.Second):
		t.Fatal("image failure did not return")
	}
	tt.Frame()
	if m.Sending || m.Draft != "下一条草稿" || !tt.HasText("立即出现在对话里") || !tt.HasText("Retry send") {
		t.Fatal("failed upload removed the message or next draft")
	}
	m.Conn = nil
	if err := tt.Click("Retry send"); err != nil {
		t.Fatal(err)
	}
	if m.Sending || len(m.Outbox) != 1 || !tt.HasText("Not connected to desktop") {
		t.Fatal("offline retry lost the pending message")
	}
	m.Draft = ""
	m.Refresh()
	tt.Frame()
	if err := tt.Click("Edit message"); err != nil {
		t.Fatal(err)
	}
	if len(m.Outbox) != 0 || m.Draft != "立即出现在对话里" || len(m.Images) != 1 {
		t.Fatal("editing a failed message lost text or its attachment")
	}
}

func TestDisconnectKeepsPendingMessageAndLateEchoConfirmsIt(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	m := NewMobileApp()
	m.Loaded, m.Link, m.Connected = true, "miya://test", true
	th := model.Thread{ID: 1, ServerID: "one", Agent: "codex", HistoryLoaded: true}
	m.Open = th.ID
	m.ShowThread(th)
	m.BeginSend(remote.Request{Op: "send", Thread: th.ID, ServerID: th.ServerID, Agent: th.Agent, Text: "断线期间保留"}, nil)
	m.Draft = "另一个草稿"
	m.DisconnectDesktop(false)
	if m.Sending || len(m.Outbox) != 1 || m.Outbox[0].failure == "" || m.Draft != "另一个草稿" {
		t.Fatal("disconnect discarded the pending message")
	}
	th.Messages = []model.Message{{ID: 7, Role: "user", Content: "断线期间保留"}}
	m.ReceiveThread(th.ID, phoneproto.ThreadDelta{Thread: th, Reset: true, Order: []int{7}, Changed: th.Messages})
	if len(m.Outbox) != 0 || m.Draft != "另一个草稿" {
		t.Fatal("late delivery was not reconciled after disconnect")
	}
}

func TestReconnectQueriesDeliveryWithoutResending(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		m := NewMobileApp()
		m.Link = "miya://test"
		m.State.SendReceipts = true
		m.Open = 7
		m.BeginSend(remote.Request{Op: "send", Thread: 7, RequestID: "request", Text: "do once"}, nil)
		p := m.sending
		m.Draft = "keep next draft"
		m.interruptPendingSend(true)
		a, b := net.Pipe()
		client, server := remote.NewPipeConn(a), remote.NewPipeConn(b)
		m.Conn = client
		m.resumePendingSend()
		m.resumePendingSend()
		_ = server.SetReadDeadline(time.Now().Add(time.Second))
		var req remote.Request
		if err := server.Receive(&req); err != nil || req.Op != "send-receipt" || req.RequestID != "request" || req.Text != "" {
			t.Fatalf("not a lookup: %v %+v", err, req)
		}
		m.receiveSendFrame(remote.Frame{Type: "sent", RequestID: "other", Thread: 77})
		if m.sending != p {
			t.Fatal("wrong ack consumed")
		}
		reply := remote.Frame{Type: "send-receipt", RequestID: "request"}
		if accepted {
			reply.Thread = 7
		}
		m.receiveSendFrame(reply)
		if m.Sending || p.acknowledged != accepted || (!accepted && p.failure == "") || m.Draft != "keep next draft" {
			t.Fatalf("accepted=%v pending=%+v", accepted, p)
		}
		client.Close()
		server.Close()
	}
}

func TestRejectedSendKeepsRetryAcrossSameTextUpdates(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	for _, order := range []string{"fail-first", "delta-first"} {
		for _, source := range []string{"history", "queue", "foreign-from"} {
			for _, text := range []string{"继续", "另一条文本"} {
				t.Run(order+"/"+source+"/"+text, func(t *testing.T) {
					m := NewMobileApp()
					m.Loaded, m.Link, m.Connected = true, "miya://test", true
					th := model.Thread{ID: 1, ServerID: "one", Agent: "codex", HistoryLoaded: true}
					m.Open = th.ID
					m.ShowThread(th)
					m.BeginSend(remote.Request{
						Op: "send", Thread: th.ID, ServerID: th.ServerID, Agent: th.Agent,
						RequestID: "p1", Text: "继续",
					}, nil)

					applyDelta := func() {
						delta := phoneproto.ThreadDelta{Thread: th, Reset: true}
						switch source {
						case "history":
							delta.Order = []int{99}
							delta.Changed = []model.Message{{ID: 99, Role: "user", Content: text}}
						case "queue":
							delta.Thread.Queue = []model.QueuedMessage{{ID: 99, SendRequest: model.SendRequest{Text: text}}}
						case "foreign-from":
							delta.Order = []int{99}
							delta.Changed = []model.Message{{
								ID: 99, Role: "user", Content: text,
								From: &model.MessageSource{Kind: model.SourceThread, Title: "Other session"},
							}}
						}
						m.ReceiveThread(th.ID, delta)
					}
					applyReject := func() {
						m.receiveSendFrame(remote.Frame{Type: "sent", RequestID: "p1", Error: "Desktop is not ready. Try again shortly."})
					}

					if order == "fail-first" {
						applyReject()
						applyDelta()
					} else {
						applyDelta()
						applyReject()
					}

					if len(m.Outbox) != 1 || m.Outbox[0].failure == "" || m.Outbox[0].echoed {
						t.Fatalf("rejected send lost its failure/retry entry: outbox=%+v", m.Outbox)
					}
				})
			}
		}
	}
}

func TestClientSendIDMatchesExactMessageAndIgnoresOtherSend(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	m := NewMobileApp()
	m.Loaded, m.Link, m.Connected = true, "miya://test", true
	th := model.Thread{ID: 1, ServerID: "one", Agent: "codex", HistoryLoaded: true}
	m.Open = th.ID
	m.ShowThread(th)
	m.BeginSend(remote.Request{
		Op: "send", Thread: th.ID, ServerID: th.ServerID, Agent: th.Agent,
		RequestID: "req-a", Text: "继续",
	}, nil)
	m.Sent(th.ID, "")

	// Another client send with identical text but a different ClientSendID must not confirm req-a.
	other := model.Message{ID: 10, Role: "user", Content: "继续", ClientSendID: "req-other"}
	m.ReceiveThread(th.ID, phoneproto.ThreadDelta{Thread: th, Reset: true, Order: []int{10}, Changed: []model.Message{other}})
	if len(m.Outbox) != 1 {
		t.Fatalf("message with different ClientSendID confirmed req-a: outbox=%+v", m.Outbox)
	}

	// Exact ClientSendID confirms req-a.
	mine := model.Message{ID: 11, Role: "user", Content: "继续", ClientSendID: "req-a"}
	m.ReceiveThread(th.ID, phoneproto.ThreadDelta{Thread: th, Reset: true, Order: []int{10, 11}, Changed: []model.Message{other, mine}})
	if len(m.Outbox) != 0 {
		t.Fatalf("exact ClientSendID did not confirm req-a: outbox=%+v", m.Outbox)
	}
}
