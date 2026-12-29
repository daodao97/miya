package controller

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"miya/internal/agent"
	"miya/internal/chat/model"
	"miya/internal/mcp/workspace"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
	svcproto "miya/internal/service/protocol"
)

func TestPhonePairedAgentEndToEnd(t *testing.T) {
	var turns []svcproto.AgentTurn
	f := newPairedProject(t, pairedTestAgent{
		run: func(ctx context.Context, turn svcproto.AgentTurn, stream svcproto.AgentStream) error {
			turns = append(turns, turn)
			if len(turns) == 1 {
				args, _ := json.Marshal(map[string]string{"path": "hello.txt", "text": "from phone paired agent\n"})
				if _, err := stream.Tool(ctx, workspace.Write, args); err != nil {
					return err
				}
				return stream.Text("Wrote hello.txt from paired agent.")
			}
			return stream.Text("Follow-up handled on paired agent.")
		},
	})
	f.paired.catalog = func(ctx context.Context, link string) ([]svcproto.AgentOption, error) {
		return []svcproto.AgentOption{
			{
				Agent:       model.AgentCodex,
				ProfileID:   "office",
				ProfileName: "Studio",
				Model:       "gpt-5.4",
				Effort:      "high",
				Models: []agent.ModelOption{
					{Value: "gpt-5.4", Label: "GPT-5.4", Efforts: []string{"low", "high"}, DefaultEffort: "high"},
				},
			},
		}, nil
	}

	// Snapshot must expose PairedComputers without links.
	snap := f.PhoneSnapshot()
	if len(snap.PairedComputers) != 1 || snap.PairedComputers[0].ID != f.device.ID || snap.PairedComputers[0].Name != "Build Mac" {
		t.Fatalf("unexpected PairedComputers in PhoneSnapshot: %+v", snap.PairedComputers)
	}

	left, right := net.Pipe()
	serverConn := remote.NewPipeConn(left)
	phoneConn := remote.NewPipeConn(right)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		f.ServePhoneConnection(ctx, serverConn)
		close(done)
	}()
	// Pump controller dispatch while phone session runs.
	pumpStop := make(chan struct{})
	pumpDone := make(chan struct{})
	go func() {
		defer close(pumpDone)
		for {
			select {
			case fn := <-f.dispatch:
				fn()
			case <-pumpStop:
				return
			}
		}
	}()
	t.Cleanup(func() {
		cancel()
		_ = phoneConn.Close()
		_ = serverConn.Close()
		<-done
		close(pumpStop)
		<-pumpDone
	})

	// 1. Wait for hello and enable receive decompression just like the mobile client.
	var hello remote.Frame
	if err := phoneConn.Receive(&hello); err != nil || hello.Type != "hello" {
		t.Fatalf("expected hello frame: err=%v frame=%+v", err, hello)
	}
	phoneConn.DecompressReceives()

	frames := make(chan remote.Frame, 64)
	go func() {
		for {
			var frame remote.Frame
			if err := phoneConn.Receive(&frame); err != nil {
				close(frames)
				return
			}
			frames <- frame
		}
	}()

	waitFrame := func(match func(remote.Frame) bool) remote.Frame {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for {
			select {
			case fr, ok := <-frames:
				if !ok {
					t.Fatal("phone connection closed unexpectedly")
				}
				if match(fr) {
					return fr
				}
			case <-deadline:
				t.Fatal("timed out waiting for frame")
			}
		}
	}

	stateFrame := waitFrame(func(fr remote.Frame) bool { return fr.Type == "state" })
	var st phoneproto.State
	if err := json.Unmarshal(stateFrame.Data, &st); err != nil || len(st.PairedComputers) != 1 {
		t.Fatalf("initial state missing PairedComputers: err=%v st=%+v", err, st.PairedComputers)
	}

	// 2. Request paired computer catalog.
	if err := phoneConn.Send(remote.Request{Op: "paired-agents", RequestID: "cat-1", AgentDeviceID: f.device.ID}); err != nil {
		t.Fatal(err)
	}
	catFrame := waitFrame(func(fr remote.Frame) bool { return fr.Type == "paired-agents" && fr.RequestID == "cat-1" })
	if catFrame.Error != "" {
		t.Fatalf("paired-agents error: %s", catFrame.Error)
	}
	var cat phoneproto.PairedAgentCatalogReply
	if err := json.Unmarshal(catFrame.Data, &cat); err != nil || len(cat.Options) != 1 || cat.Options[0].ProfileID != "office" {
		t.Fatalf("unexpected catalog reply: err=%v cat=%+v", err, cat)
	}

	// 3. Send a new conversation message using the paired agent.
	if err := phoneConn.Send(remote.Request{
		Op:               "send",
		RequestID:        "send-1",
		Project:          f.Cwd,
		Agent:            model.AgentCodex,
		ProfileID:        "office",
		AgentDeviceID:    f.device.ID,
		AgentDeviceName:  "Build Mac",
		AgentProfileName: "Studio",
		Text:             "Write hello.txt",
		Options:          &remote.SendOptions{Model: "gpt-5.4", Effort: "high", Policy: "on-request"},
	}); err != nil {
		t.Fatal(err)
	}
	sent1 := waitFrame(func(fr remote.Frame) bool { return fr.Type == "sent" && fr.RequestID == "send-1" })
	if sent1.Error != "" || sent1.Thread == 0 {
		t.Fatalf("paired new send failed: %+v", sent1)
	}
	threadID := sent1.Thread

	// Subscribe to the new thread.
	if err := phoneConn.Send(remote.Request{Op: "subscribe", Thread: threadID}); err != nil {
		t.Fatal(err)
	}

	// 4. Wait for the write approval to reach the phone, then approve it.
	var approvalID json.RawMessage
	waitFrame(func(fr remote.Frame) bool {
		if fr.Type != "state" {
			return false
		}
		var s phoneproto.State
		if json.Unmarshal(fr.Data, &s) != nil {
			return false
		}
		for _, a := range s.Approvals {
			if strings.Contains(a.Command, "hello.txt") || strings.Contains(a.Reason, "hello.txt") {
				approvalID = a.ID
				return true
			}
		}
		return false
	})
	if err := phoneConn.Send(remote.Request{Op: "respond", Approval: approvalID, Allow: true}); err != nil {
		t.Fatal(err)
	}
	respFrame := waitFrame(func(fr remote.Frame) bool { return fr.Type == "responded" })
	if respFrame.Error != "" {
		t.Fatalf("approval response failed: %s", respFrame.Error)
	}

	// 5. Wait for the turn to complete and verify file + streamed reply.
	var serverID string
	waitFrame(func(fr remote.Frame) bool {
		if fr.Type != "thread" || fr.Thread != threadID {
			return false
		}
		var d phoneproto.ThreadDelta
		if json.Unmarshal(fr.Data, &d) != nil {
			return false
		}
		serverID = d.Thread.ServerID
		if d.Thread.Busy {
			return false
		}
		for _, m := range d.Changed {
			if m.Role == "assistant" && strings.Contains(m.Content, "Wrote hello.txt") {
				return true
			}
		}
		return false
	})
	data, err := os.ReadFile(filepath.Join(f.Cwd, "hello.txt"))
	if err != nil || string(data) != "from phone paired agent\n" {
		t.Fatalf("paired agent did not write file: err=%v content=%q", err, string(data))
	}

	// 6. Send a follow-up message in the same paired conversation from phone.
	if err := phoneConn.Send(remote.Request{
		Op:        "send",
		RequestID: "send-2",
		Thread:    threadID,
		ServerID:  serverID,
		Text:      "Second turn from phone",
		Options:   &remote.SendOptions{Model: "gpt-5.4", Effort: "low", Policy: "on-request"},
	}); err != nil {
		t.Fatal(err)
	}
	sent2 := waitFrame(func(fr remote.Frame) bool { return fr.Type == "sent" && fr.RequestID == "send-2" })
	if sent2.Error != "" || sent2.Thread != threadID {
		t.Fatalf("paired follow-up send failed: %+v", sent2)
	}
	waitFrame(func(fr remote.Frame) bool {
		if fr.Type != "thread" || fr.Thread != threadID {
			return false
		}
		var d phoneproto.ThreadDelta
		if json.Unmarshal(fr.Data, &d) != nil || d.Thread.Busy {
			return false
		}
		for _, m := range d.Changed {
			if m.Role == "assistant" && strings.Contains(m.Content, "Follow-up handled") {
				return true
			}
		}
		return false
	})
	if len(turns) != 2 || turns[0].Model != "gpt-5.4" || turns[0].Effort != "high" || turns[1].Effort != "low" {
		t.Fatalf("unexpected paired turns: %+v", turns)
	}

	// 7. Image uploads to a paired agent must be rejected cleanly.
	if err := phoneConn.Send(remote.Request{
		Op:        "send",
		RequestID: "send-img",
		Thread:    threadID,
		ServerID:  serverID,
		Text:      "With image",
		Images:    []remote.Image{{Name: "photo.png", Data: []byte("fake")}},
	}); err != nil {
		t.Fatal(err)
	}
	sentImg := waitFrame(func(fr remote.Frame) bool { return fr.Type == "sent" && fr.RequestID == "send-img" })
	if sentImg.Error == "" {
		t.Fatal("expected image attachment to paired agent to be rejected")
	}

	// 8. Verify readOnlyHistory loads persisted paired history when thread is unloaded.
	msgs, status := readOnlyHistory(ctx, phoneThread{
		Thread: model.Thread{
			ID:          threadID,
			ServerID:    serverID,
			Agent:       model.AgentCodex,
			AgentDevice: model.AgentDevice{ID: f.device.ID, Name: "Build Mac", ProfileID: "office"},
		},
		Found: true,
		cwd:   f.Cwd,
	})
	if status != "" || len(msgs) < 2 {
		t.Fatalf("readOnlyHistory failed for paired thread: status=%q len=%d", status, len(msgs))
	}
}
