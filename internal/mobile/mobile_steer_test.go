package mobile

import (
	"encoding/json"
	"net"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	"miya/internal/interaction"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
)

func TestSteerAppearsAfterOpeningBusyThreadInAnotherProjectAndAgent(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	_, wait := runMainPump(t)
	m := NewMobileApp()
	m.Loaded, m.Link, m.Connected = true, "miya://test", true
	th := model.Thread{ID: 10, ServerID: "s10", Agent: "codex", Title: "Working codex", Busy: true}
	m.State = phoneproto.State{
		Agent:        "antigravity",
		SendReceipts: true,
		TurnControls: true,
		Projects: []model.ProjectSnapshot{
			{Name: "miya", Path: "/miya", Current: true},
			{Name: "ruslink", Path: "/ruslink", Threads: []model.Thread{th}},
		},
		Agents: []phoneproto.AgentOptions{
			{Agent: "antigravity", Current: remote.SendOptions{Model: "gemini-4-neon", Effort: "high", Policy: "on-request"}},
			{Agent: "codex", Current: remote.SendOptions{Model: "gpt-5.4", Effort: "high", Policy: "on-request"}},
		},
	}
	clientSide, serverSide := net.Pipe()
	client, server := remote.NewPipeConn(clientSide), remote.NewPipeConn(serverSide)
	m.Conn = client
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		_, _ = m.read(m.Generation, client)
	}()
	t.Cleanup(func() { client.Close(); server.Close(); <-readDone })
	requests := make(chan remote.Request, 8)
	go func() {
		defer close(requests)
		for {
			var r remote.Request
			if server.Receive(&r) != nil {
				return
			}
			requests <- r
		}
	}()

	tt := ui.NewTester(m.ViewRoot, 390, 844)
	defer tt.Close()
	tt.Frame()

	if err := tt.Click("Working codex"); err != nil {
		t.Fatalf("click running card: %v", err)
	}
	tt.Advance(time.Second)

	// Trigger state updates that previously caused the hidden Home composer
	// to remount behind /thread and steal m.InlineInput.
	m.State.Approvals = []interaction.Request{{
		ID: json.RawMessage(`"a1"`), ThreadID: "s10", Method: "item/commandExecution/requestApproval", Category: interaction.Approval, Command: "go test",
	}}
	m.Viewer.setApprovals(m.State.Approvals)
	m.Refresh()
	tt.Advance(100 * time.Millisecond)
	m.State.Approvals = nil
	m.Viewer.setApprovals(nil)
	m.Refresh()
	tt.Advance(200 * time.Millisecond)

	edRect, ok := tt.Find(tr("Message"))
	if !ok {
		t.Fatalf("missing editor on /thread: %q", tt.Texts())
	}
	tt.ClickAt(edRect.Center())
	tt.Frame()
	tt.Type("引导一下")
	tt.Advance(300 * time.Millisecond)
	if m.Draft != "引导一下" {
		t.Fatalf("typing on /thread did not update Draft: got %q (InlineInput.Owner=%q)", m.Draft, m.InlineInput.Owner)
	}
	steerRect, ok := tt.Find(tr("Steer now"))
	if !ok {
		t.Fatalf("missing Steer now button after typing in busy thread: texts=%q", tt.Texts())
	}
	tt.ClickAt(steerRect.Center())
	tt.Frame()

	var sent remote.Request
	deadline := time.After(2 * time.Second)
	for {
		select {
		case r := <-requests:
			if r.Op == "send" {
				sent = r
				goto checked
			}
		case <-deadline:
			t.Fatalf("timed out waiting for steer send request (SendErr=%q)", m.SendErr)
		}
	}
checked:
	if !sent.Steer || sent.Text != "引导一下" || sent.ServerID != "s10" || sent.Agent != "codex" {
		t.Fatalf("unexpected steer request: %+v", sent)
	}
	if !wait(time.Second, func() bool { return m.sending != nil }) {
		t.Fatal("pending send not tracked")
	}
	m.Sent(10, "")
	tt.Advance(200 * time.Millisecond)

	// Returning to Home reclaims m.InlineInput cleanly so typing on Home works.
	m.Home()
	tt.Advance(time.Second)
	homeEd, ok := tt.Find(tr("Message"))
	if !ok {
		t.Fatalf("missing editor after returning Home: %q", tt.Texts())
	}
	tt.ClickAt(homeEd.Center())
	tt.Frame()
	tt.Type("新对话消息")
	tt.Advance(200 * time.Millisecond)
	if m.Draft != "新对话消息" {
		t.Fatalf("typing on Home after returning from /thread did not update Draft: got %q (InlineInput.Owner=%q)", m.Draft, m.InlineInput.Owner)
	}
}
